#!/usr/bin/env bash
set -euo pipefail

# ---------------------------------------------------------------------------
# dev_stack.sh — Run PostgreSQL and Redis without Docker.
#
# Both servers are embedded: PostgreSQL from pgserver, Redis from redislite,
# fetched on demand by uv into the user cache. No Docker, no system-wide
# Postgres/Redis install. Data lives in backend/tmp/devstack and survives
# stop/start; the connection strings land in backend/tmp/devstack/dev.env,
# which is what the API and the suite read.
#
# Usage:
#   scripts/dev_stack.sh up       Start and wait until ready, then print the DSNs
#   scripts/dev_stack.sh down     Stop PostgreSQL and Redis
#   scripts/dev_stack.sh status   Report whether the stack is running
#   scripts/dev_stack.sh env      Print `export DATABASE_URL=... REDIS_URL=...`
#   scripts/dev_stack.sh logs     Tail the stack log
#
# Run the API against it with:
#   eval "$(scripts/dev_stack.sh env)" && cd backend && go run ./cmd/server
# ---------------------------------------------------------------------------

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
STATE="$ROOT/backend/tmp/devstack"
ENV_FILE="$STATE/dev.env"
PID_FILE="$STATE/supervisor.pid"
LOG_FILE="$STATE/devstack.log"
READY_TIMEOUT="${DEV_STACK_READY_TIMEOUT:-180}"

RED='\033[0;31m'
CYAN='\033[0;36m'
NC='\033[0m'

info() { echo -e "${CYAN}[devstack]${NC} $*"; }
die()  { echo -e "${RED}[devstack]${NC} $*" >&2; exit 1; }

pid() { cat "$PID_FILE" 2>/dev/null || true; }

running() {
    local p
    p="$(pid)"
    [ -n "$p" ] && kill -0 "$p" 2>/dev/null
}

require_uv() {
    command -v uv >/dev/null 2>&1 || die \
        "uv is required (it fetches the embedded Postgres/Redis). Install: curl -LsSf https://astral.sh/uv/install.sh | sh"
}

stack() {
    # DEV_STACK_PY lets the stub harness in scripts/tests run this without uv.
    if [ -n "${DEV_STACK_PY:-}" ]; then
        exec "$DEV_STACK_PY" "$@"
    fi
    exec uv run --quiet --with pgserver --with redislite python3 "$ROOT/scripts/dev_stack.py" "$@"
}

print_env() {
    [ -f "$ENV_FILE" ] || die "stack is not ready ($ENV_FILE missing)"
    # Values contain '&' and '?', so they must stay quoted when eval'd.
    sed 's/^/export /; s/=/="/; s/$/"/' "$ENV_FILE"
}

cmd_up() {
    require_uv
    if running; then
        info "already running (pid $(pid))"
        print_env
        return 0
    fi

    mkdir -p "$STATE"
    rm -f "$ENV_FILE"
    info "starting stack (first run downloads Postgres/Redis once, be patient)"
    nohup uv run --quiet --with pgserver --with redislite \
        python3 "$ROOT/scripts/dev_stack.py" serve >>"$LOG_FILE" 2>&1 &

    local waited=0
    while [ ! -f "$ENV_FILE" ]; do
        sleep 1
        waited=$((waited + 1))
        if ! running; then
            echo "----- $LOG_FILE -----" >&2
            tail -n 40 "$LOG_FILE" >&2 || true
            die "stack exited before becoming ready"
        fi
        if [ "$waited" -ge "$READY_TIMEOUT" ]; then
            die "stack did not become ready in ${READY_TIMEOUT}s (see $LOG_FILE)"
        fi
    done

    info "ready"
    print_env
}

cmd_down() {
    if ! running; then
        info "not running"
        rm -f "$PID_FILE"
        return 0
    fi

    local p
    p="$(pid)"
    info "stopping (pid $p)"
    kill -TERM "$p" 2>/dev/null || true

    local waited=0
    while running; do
        sleep 1
        waited=$((waited + 1))
        [ "$waited" -ge 30 ] && die "stack did not stop in 30s"
    done
    info "stopped"
}

case "${1:-}" in
    up)      cmd_up ;;
    down)    cmd_down ;;
    status)
        if running; then
            info "running (pid $(pid))"
            print_env
        else
            info "stopped"
            exit 1
        fi
        ;;
    env)     print_env ;;
    logs)    tail -f "$LOG_FILE" ;;
    serve)   stack serve ;;
    *)       sed -n '4,22p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'; exit 2 ;;
esac
