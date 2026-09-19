#!/usr/bin/env bash
set -euo pipefail

# ---------------------------------------------------------------------------
# run.sh — Run every scripts/tests/test-*.sh harness and aggregate the result.
# Usage: scripts/tests/run.sh [test name ...]
# ---------------------------------------------------------------------------

TESTS_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

if [ "$#" -gt 0 ]; then
    TESTS=("$@")
else
    TESTS=()
    while IFS= read -r file; do
        TESTS+=("$(basename "$file")")
    done < <(ls "$TESTS_DIR"/test-*.sh)
fi

FAILED=()
for name in "${TESTS[@]}"; do
    echo "=============================================================="
    echo "running $name"
    echo "=============================================================="
    if ! bash "$TESTS_DIR/$name"; then
        FAILED+=("$name")
    fi
    echo
done

if [ "${#FAILED[@]}" -gt 0 ]; then
    echo "failed: ${FAILED[*]}" >&2
    exit 1
fi

echo "all script harnesses passed"
