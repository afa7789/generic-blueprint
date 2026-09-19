#!/usr/bin/env bash

# test-deploy-flow.sh — exercises the deploy path without a VPS or a real
# service manager:
#   * deploy.sh dry-run must describe the real commands, and every
#     misconfiguration must abort before touching anything;
#   * deploy-native.sh must publish an immutable release, swap `current`
#     atomically, keep the previous release for rollback, refuse an incomplete
#     artifact and roll back automatically when the health check fails;
#   * rollback.sh must put the previous release back in service.

set -uo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

# ---------------------------------------------------------------------------
# Section 1 — deploy.sh (local build + hand-off to the host promoter)
# ---------------------------------------------------------------------------
sandbox

cat > "$SANDBOX/deploy.env" <<'EOF'
VPS_HOST=203.0.113.10
VPS_USER=deploy
VPS_PATH=/opt/blueprint
DOMAIN=example.com
EOF
export BLUEPRINT_DEPLOY_ENV="$SANDBOX/deploy.env"

# Any real command leaking through in dry-run would be visible here.
stub ssh <<'EOF'
#!/usr/bin/env bash
echo "ssh $*" >> "$LEAKED"
exit 1
EOF
stub rsync <<'EOF'
#!/usr/bin/env bash
echo "rsync $*" >> "$LEAKED"
exit 1
EOF
export LEAKED="$SANDBOX/leaked.txt"

echo "== dry run =="
PATH="$(stub_path)" bash "$ROOT/scripts/deploy.sh" --all --dry-run > "$SANDBOX/dry.log" 2>&1
status=$?
dry="$(cat "$SANDBOX/dry.log")"

check "dry run exits 0" test "$status" -eq 0
check "dry run never reaches the VPS" test ! -s "$LEAKED"
check_output "dry run builds the API" "go build" "$dry"
check_output "dry run builds the frontend" "bun run build" "$dry"
check_output "dry run uploads the artifact" "releases/incoming/" "$dry"
check_output "dry run promotes on the host" "deploy-native.sh" "$dry"
check_output "dry run reports completion" "Deploy finished." "$dry"

echo
echo "== missing target =="
PATH="$(stub_path)" bash "$ROOT/scripts/deploy.sh" > "$SANDBOX/notarget.log" 2>&1
status=$?
check "missing target exits non-zero" test "$status" -ne 0
check_output "missing target explains the flags" "Specify at least one of" "$(cat "$SANDBOX/notarget.log")"

echo
echo "== unknown flag =="
PATH="$(stub_path)" bash "$ROOT/scripts/deploy.sh" --nope > "$SANDBOX/badflag.log" 2>&1
status=$?
check "unknown flag exits non-zero" test "$status" -ne 0
check_output "unknown flag is reported" "Unknown flag: --nope" "$(cat "$SANDBOX/badflag.log")"

echo
echo "== missing config =="
BLUEPRINT_DEPLOY_ENV="$SANDBOX/absent.env" PATH="$(stub_path)" \
    bash "$ROOT/scripts/deploy.sh" --backend > "$SANDBOX/noconf.log" 2>&1
status=$?
check "missing config exits non-zero" test "$status" -ne 0
check_output "missing config points at the example" ".deploy.env.example" "$(cat "$SANDBOX/noconf.log")"

# ---------------------------------------------------------------------------
# Section 2 — the immutable release flow (deploy-native.sh / rollback.sh)
# ---------------------------------------------------------------------------

# The host-side scripts are driven through a sandbox "VPS": a temp app dir, a
# stubbed systemctl that only records calls, and a stubbed health endpoint that
# reports a release as unhealthy exactly when its id is listed in $BROKEN.
release_env() {
    sandbox
    export BLUEPRINT_APP_DIR="$SANDBOX/app"
    export BLUEPRINT_HEALTH_RETRIES=2
    export BLUEPRINT_HEALTH_INTERVAL=0
    export BLUEPRINT_KEEP_RELEASES=5
    export BLUEPRINT_NGINX_SITE="$SANDBOX/nginx/blueprint.conf"
    export SYSTEMCTL_LOG="$SANDBOX/systemctl.log"
    export BROKEN="$SANDBOX/broken.txt"
    export APP="$BLUEPRINT_APP_DIR"
    mkdir -p "$(dirname "$BLUEPRINT_NGINX_SITE")"
    : > "$SYSTEMCTL_LOG"
    : > "$BROKEN"

    stub systemctl <<'EOF'
#!/usr/bin/env bash
echo "systemctl $*" >> "$SYSTEMCTL_LOG"
exit 0
EOF
    stub curl <<'EOF'
#!/usr/bin/env bash
# Health probe: the release currently serving is healthy unless it is listed
# in $BROKEN, which is how a bad release is simulated.
id="$(basename "$(readlink "$BLUEPRINT_APP_DIR/current" 2>/dev/null)" 2>/dev/null)"
if [[ -n "$id" ]] && grep -qx "$id" "$BROKEN" 2>/dev/null; then
    exit 22
fi
exit 0
EOF
    stub chown <<'EOF'
#!/usr/bin/env bash
exit 0
EOF
    stub nginx <<'EOF'
#!/usr/bin/env bash
exit 0
EOF
}

# make_artifact <id> [--no-api] [--nginx <content>]
make_artifact() {
    local id="$1"; shift
    local dir="$APP/releases/incoming/$id"
    mkdir -p "$dir/bin" "$dir/frontend"
    printf '#!/bin/sh\necho %s-api\n' "$id" > "$dir/bin/blueprint-api"
    printf '#!/bin/sh\necho %s-health\n' "$id" > "$dir/bin/blueprint-health"
    printf '#!/bin/sh\necho %s-worker\n' "$id" > "$dir/bin/blueprint-worker"
    chmod +x "$dir/bin/blueprint-api" "$dir/bin/blueprint-health" "$dir/bin/blueprint-worker"
    printf '<html>%s</html>\n' "$id" > "$dir/frontend/index.html"
    while [[ $# -gt 0 ]]; do
        case "$1" in
            --no-api) rm -f "$dir/bin/blueprint-api" ;;
            --nginx)  shift; mkdir -p "$dir/nginx"; printf '%s\n' "$1" > "$dir/nginx/blueprint.conf" ;;
        esac
        shift
    done
}

deploy() { PATH="$(stub_path)" bash "$ROOT/scripts/deploy-native.sh" "$1"; }
rollback() { PATH="$(stub_path)" bash "$ROOT/scripts/rollback.sh" "$@"; }

echo
echo "== first release =="
release_env
make_artifact sha-aaa
deploy sha-aaa > "$SANDBOX/first.log" 2>&1
status=$?

check "first deploy exits 0" test "$status" -eq 0
check "first deploy creates the release dir" test -d "$APP/releases/sha-aaa/bin"
check "first deploy points current at it" \
    test "$(basename "$(readlink "$APP/current")")" = "sha-aaa"
check "activation is a symlink into releases/" \
    test "$(dirname "$(readlink "$APP/current")")" = "$APP/releases"
check "the swap leaves no temp link behind" test ! -e "$APP/current.next"
check "first deploy leaves no previous release" test ! -e "$APP/previous"
check "first deploy empties the incoming dir" test ! -d "$APP/releases/incoming/sha-aaa"
check "first deploy restarted the services" \
    grep -q "systemctl restart blueprint-api blueprint-health blueprint-worker" "$SYSTEMCTL_LOG"
check_output "first deploy announces the release" "Release activated: sha-aaa" "$(cat "$SANDBOX/first.log")"

echo
echo "== second release keeps the previous one for rollback =="
: > "$SYSTEMCTL_LOG"
make_artifact sha-bbb
deploy sha-bbb > "$SANDBOX/second.log" 2>&1
status=$?

check "second deploy exits 0" test "$status" -eq 0
check "second deploy swaps current" \
    test "$(basename "$(readlink "$APP/current")")" = "sha-bbb"
check "previous points at the old release" \
    test "$(basename "$(readlink "$APP/previous")")" = "sha-aaa"
check "old release is still on disk" test -x "$APP/releases/sha-aaa/bin/blueprint-api"

echo
echo "== incomplete artifact never reaches current =="
: > "$SYSTEMCTL_LOG"
make_artifact sha-broken --no-api
deploy sha-broken > "$SANDBOX/incomplete.log" 2>&1
status=$?

check "incomplete artifact exits non-zero" test "$status" -ne 0
check "incomplete artifact fails the gate before switching" \
    test "$(basename "$(readlink "$APP/current")")" = "sha-bbb"
check "incomplete artifact is not published" test ! -d "$APP/releases/sha-broken"
check "incomplete artifact never restarts services" test ! -s "$SYSTEMCTL_LOG"
check_output "gate names the missing binary" "Missing binary: blueprint-api" "$(cat "$SANDBOX/incomplete.log")"

echo
echo "== failed health check rolls back automatically =="
: > "$SYSTEMCTL_LOG"
make_artifact sha-ccc
echo "sha-ccc" > "$BROKEN"
deploy sha-ccc > "$SANDBOX/rollback.log" 2>&1
status=$?
rolled="$(cat "$SANDBOX/rollback.log")"

check "failed health check exits non-zero" test "$status" -ne 0
check "the bad release was activated first" test -d "$APP/releases/sha-ccc"
check "current is back on the previous release" \
    test "$(basename "$(readlink "$APP/current")")" = "sha-bbb"
check "rollback restarted the services again" \
    test "$(grep -c 'systemctl restart blueprint-api blueprint-health blueprint-worker' "$SYSTEMCTL_LOG")" -eq 2
check_output "rollback is reported" "rolling back to sha-bbb" "$rolled"
check_output "rollback confirms the old release serves" "Rollback complete" "$rolled"

echo
echo "== rollback reverts the proxy config too =="
release_env
printf 'proxy-v0\n' > "$BLUEPRINT_NGINX_SITE"
make_artifact sha-one --nginx proxy-v1
deploy sha-one > /dev/null 2>&1
check "release proxy config is installed" \
    test "$(cat "$BLUEPRINT_NGINX_SITE")" = "proxy-v1"

make_artifact sha-two --nginx proxy-v2
echo "sha-two" > "$BROKEN"
deploy sha-two > "$SANDBOX/proxy-rollback.log" 2>&1
status=$?

check "proxy rollback exits non-zero" test "$status" -ne 0
check "rollback restores the release config that was live" \
    test "$(cat "$BLUEPRINT_NGINX_SITE")" = "proxy-v1"
check "current points at the release that shipped it" \
    test "$(basename "$(readlink "$APP/current")")" = "sha-one"

echo
echo "== re-activating a release id is idempotent =="
release_env
make_artifact sha-once
deploy sha-once > /dev/null 2>&1
# The release dir is immutable: a sentinel written after activation must
# survive a re-run of the same id.
touch "$APP/releases/sha-once/sentinel"
deploy sha-once > "$SANDBOX/idempotent.log" 2>&1
status=$?

check "re-deploying the same id exits 0" test "$status" -eq 0
check "re-deploying reuses the released dir" test -f "$APP/releases/sha-once/sentinel"
check "re-deploying keeps one release dir" \
    test "$(ls -1 "$APP/releases" | grep -c '^sha-once')" -eq 1
check_output "re-deploying reports the reuse" "already staged, reusing it" "$(cat "$SANDBOX/idempotent.log")"

echo
echo "== old releases are pruned, live and rollback targets are kept =="
release_env
export BLUEPRINT_KEEP_RELEASES=2
failures=0
for id in sha-1 sha-2 sha-3 sha-4 sha-5; do
    make_artifact "$id"
    deploy "$id" > "$SANDBOX/$id.log" 2>&1 || failures=$((failures + 1))
done

check "five deploys all succeed" test "$failures" -eq 0
check "the live release survives pruning" test -d "$APP/releases/sha-5"
check "the rollback target survives pruning" test -d "$APP/releases/sha-4"
check "the upload inbox is never pruned" test -d "$APP/releases/incoming"
check "no staging dir is left behind" \
    test -z "$(ls -1 "$APP/releases" | grep '^\.staging-' || true)"
check "pruning keeps only the configured window" \
    test "$(ls -1d "$APP/releases"/sha-* | wc -l | tr -d ' ')" -eq 4
check_output "pruning is reported" "Pruning old release: sha-1" "$(cat "$SANDBOX/sha-5.log")"

echo
echo "== rollback.sh =="
release_env
make_artifact sha-old
deploy sha-old > /dev/null 2>&1
make_artifact sha-new
deploy sha-new > /dev/null 2>&1
: > "$SYSTEMCTL_LOG"

rollback > "$SANDBOX/rollback-sh.log" 2>&1
status=$?
out="$(cat "$SANDBOX/rollback-sh.log")"

check "rollback exits 0" test "$status" -eq 0
check "rollback restores the previous release" \
    test "$(basename "$(readlink "$APP/current")")" = "sha-old"
check "rollback restarts the services" \
    grep -q "systemctl restart blueprint-api blueprint-health blueprint-worker" "$SYSTEMCTL_LOG"
check_output "rollback reports the release serving" "Rollback complete: sha-old is serving traffic" "$out"

echo
echo "== rollback.sh without a previous release =="
release_env
rollback > "$SANDBOX/rollback-none.log" 2>&1
status=$?
check "rollback without previous exits non-zero" test "$status" -ne 0
check_output "rollback without previous explains itself" \
    "No previous release recorded" "$(cat "$SANDBOX/rollback-none.log")"

echo
echo "== rollback.sh refuses to re-activate the live release =="
release_env
make_artifact sha-only
deploy sha-only > /dev/null 2>&1
rollback sha-only > "$SANDBOX/rollback-same.log" 2>&1
status=$?
check "rollback to the live release exits non-zero" test "$status" -ne 0
check_output "rollback to the live release explains itself" \
    "already serving traffic" "$(cat "$SANDBOX/rollback-same.log")"

summary
