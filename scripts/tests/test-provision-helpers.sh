#!/usr/bin/env bash

# test-provision-helpers.sh — setup-vps.sh only runs as root on a Linux host, so
# the pure helpers it owns are exercised here by extracting them from the real
# file (never a copy) and running them in this shell.
#
# url_secret matters: setup-vps.sh re-reads an existing .env.production to avoid
# rotating secrets, and a wrong parse would silently ALTER the database user's
# password to garbage.
#
# write_env_file matters the same way for boot: the generated file is the only
# place a provisioned host gets its variables from, and a key the binaries
# refuse to boot without must not be missing from it.

set -uo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

# PROVISION may point at another revision of the script (the pre-fix file from
# git, say) to show the env-file assertions below fail on it and pass on this one.
PROVISION="${PROVISION:-$ROOT/scripts/setup-vps.sh}"

sandbox

# extract_function <name> — the function body as written in the shipped script.
extract_function() {
    local name="$1" body
    body="$(sed -n "/^${name}() {/,/^}/p" "$PROVISION")"
    [ -n "$body" ] || { echo "function $name not found in $PROVISION" >&2; return 1; }
    printf '%s\n' "$body"
}

info() { :; }
warn() { echo "warn: $*" >&2; }

extract_function url_secret > "$SANDBOX/url_secret.sh"
extract_function optional_section > "$SANDBOX/optional_section.sh"
check "url_secret is defined in setup-vps.sh" test -s "$SANDBOX/url_secret.sh"
check "optional_section is defined in setup-vps.sh" test -s "$SANDBOX/optional_section.sh"
# shellcheck source=/dev/null
source "$SANDBOX/url_secret.sh"
# shellcheck source=/dev/null
source "$SANDBOX/optional_section.sh"

echo "== url_secret =="
check "parses the postgres URL setup-vps.sh writes" \
    test "$(url_secret 'postgres://blueprint:s3cr3t+/=@localhost:5432/blueprint?sslmode=disable')" = 's3cr3t+/='
check "parses the redis URL setup-vps.sh writes" \
    test "$(url_secret 'redis://:r3dis@localhost:6379')" = 'r3dis'
check "parses a hand-edited token-only redis URL" \
    test "$(url_secret 'redis://tok3n@localhost:6379')" = 'tok3n'
check "returns empty for a URL without credentials" \
    test -z "$(url_secret 'redis://localhost:6379')"
check "returns empty for an empty URL" \
    test -z "$(url_secret '')"
check "keeps the password when it contains an @" \
    test "$(url_secret 'postgres://u:p@ss@host:5432/db')" = 'p@ss'

echo
echo "== optional_section =="
check "a failing optional service does not abort" optional_section "Fake" false
check "a working optional service reports success" optional_section "Fake" true
check_output "a failing optional service is reported as skipped" \
    "continuing without it" "$(optional_section "Fake" false 2>&1)"

echo
echo "== generated environment file =="
extract_function boot_required_env > "$SANDBOX/boot_required_env.sh"
extract_function deployment_env > "$SANDBOX/deployment_env.sh"
extract_function write_env_file > "$SANDBOX/write_env_file.sh"
extract_function top_up_env_file > "$SANDBOX/top_up_env_file.sh"
check "boot_required_env is defined in setup-vps.sh" test -s "$SANDBOX/boot_required_env.sh"
check "write_env_file is defined in setup-vps.sh" test -s "$SANDBOX/write_env_file.sh"
for helper in boot_required_env deployment_env write_env_file top_up_env_file; do
    # shellcheck source=/dev/null
    source "$SANDBOX/$helper.sh"
done

ENV_FILE="$SANDBOX/.env.production"
# Consumed by the sourced write_env_file/boot_required_env, which shellcheck
# cannot follow.
# shellcheck disable=SC2034
DB_PASSWORD='db-p4ss' REDIS_PASSWORD='r3dis-p4ss' JWT_SECRET='jwt-secret-for-the-provision-test'
write_env_file > "$ENV_FILE"
check "generates a non-empty env file" test -s "$ENV_FILE"

# The worker's boot path takes these from the environment: cmd/worker/main.go
# fails on a blank EMAIL_FROM (pkg/notify.NewMailSender refuses an empty sender)
# and cannot reach Redis or Postgres without REDIS_URL/DATABASE_URL. Each key is
# confirmed against the Go source (config.Load's envString call) before the
# generated file is checked for it, so a rename in the code is caught here too.
for key in DATABASE_URL REDIS_URL EMAIL_FROM; do
    check "config.Load reads $key" \
        grep -q "envString(\"$key\"" "$ROOT/backend/pkg/config/config.go"
    check "the generated env file carries $key" \
        grep -q "^${key}=" "$ENV_FILE"
done
check_output "EMAIL_FROM is written with a sender value" \
    "EMAIL_FROM=noreply@" "$(cat "$ENV_FILE")"

# A host provisioned before a required key existed must be completed on re-run,
# without rewriting the secrets the file already carries (no rotation).
LEGACY="$SANDBOX/.env.legacy"
printf 'DATABASE_URL=postgres://blueprint:keepme@localhost:5432/blueprint?sslmode=disable\nJWT_SECRET=keep-this-secret\n' > "$LEGACY"
ENV_FILE="$LEGACY"
top_up_env_file
check "top_up keeps the value an existing file already has" \
    grep -q "^DATABASE_URL=postgres://blueprint:keepme@" "$LEGACY"
check "top_up adds the EMAIL_FROM the file predates" \
    grep -q "^EMAIL_FROM=" "$LEGACY"

# A blank EMAIL_FROM is the same crash loop as a missing one; it must be filled.
BLANK="$SANDBOX/.env.blank"
printf 'DATABASE_URL=postgres://blueprint:x@localhost:5432/blueprint?sslmode=disable\nREDIS_URL=redis://:x@localhost:6379\nJWT_SECRET=x\nFRONTEND_URL=https://example.com\nEMAIL_FROM=\n' > "$BLANK"
ENV_FILE="$BLANK"
top_up_env_file
check "top_up fills a blank EMAIL_FROM" grep -q "^EMAIL_FROM=noreply@" "$BLANK"
check "top_up leaves a single EMAIL_FROM line" \
    test "$(grep -c '^EMAIL_FROM=' "$BLANK")" = 1

# An already-complete file must come out byte-identical, so a re-run cannot
# disturb a running deployment.
COMPLETE="$SANDBOX/.env.complete"
write_env_file > "$COMPLETE"
before="$(md5sum "$COMPLETE")"
ENV_FILE="$COMPLETE"
top_up_env_file
check "top_up leaves an already-complete file unchanged" \
    test "$(md5sum "$COMPLETE")" = "$before"

summary
