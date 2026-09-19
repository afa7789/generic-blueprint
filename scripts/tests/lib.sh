#!/usr/bin/env bash

# Shared harness for the operation-script tests.
#
# Every test runs the real script inside a throwaway sandbox with a stubbed
# PATH, so nothing touches a real database, a real server or the host files.
# Source it, then use `sandbox`, `stub`, `check`, `check_exists`,
# `check_output` and `summary`.

set -uo pipefail

TESTS_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "$TESTS_DIR/../.." && pwd)"

CHECKS=0
FAILURES=0
SANDBOX=""

# sandbox creates an empty working directory for one test case.
sandbox() {
    SANDBOX="$(mktemp -d)"
    mkdir -p "$SANDBOX/bin"
    trap 'rm -rf "$SANDBOX"' EXIT
}

# stub <name> installs an executable command in front of PATH. The body is
# read from stdin, so stubs can record their invocation and fail on demand.
stub() {
    cat > "$SANDBOX/bin/$1"
    chmod +x "$SANDBOX/bin/$1"
}

# stub_path exposes the sandbox to a command under test.
stub_path() {
    echo "$SANDBOX/bin:$PATH"
}

# bash3_shim defines the bash 4 builtins the scripts rely on when the test
# runs under macOS' bash 3.2. Production runs bash 5 on the VPS, so this is
# only ever active locally; on Linux/CI the real builtins are exercised.
bash3_shim() {
    if [ "${BASH_VERSINFO[0]}" -ge 4 ]; then
        return
    fi
    cat > "$SANDBOX/bash3_shim.sh" <<'EOF'
mapfile() {
    local target="" arg
    for arg in "$@"; do
        case "$arg" in
            -*) ;;
            *) target="$arg" ;;
        esac
    done
    eval "$target=()"
    while IFS= read -r line; do
        eval "$target+=(\"\$line\")"
    done
}
EOF
    export BASH_ENV="$SANDBOX/bash3_shim.sh"
}

check() {
    local description="$1"
    shift
    CHECKS=$((CHECKS + 1))
    if "$@" >/dev/null 2>&1; then
        printf 'ok   %s\n' "$description"
    else
        printf 'FAIL %s\n' "$description" >&2
        FAILURES=$((FAILURES + 1))
    fi
}

# check_output <description> <expected substring> <actual text>
check_output() {
    local description="$1" expected="$2" actual="$3"
    CHECKS=$((CHECKS + 1))
    if [[ "$actual" == *"$expected"* ]]; then
        printf 'ok   %s\n' "$description"
    else
        printf 'FAIL %s\n      expected to contain: %s\n      actual: %s\n' \
            "$description" "$expected" "$actual" >&2
        FAILURES=$((FAILURES + 1))
    fi
}

summary() {
    printf '\n%d checks, %d failures\n' "$CHECKS" "$FAILURES"
    [ "$FAILURES" -eq 0 ]
}
