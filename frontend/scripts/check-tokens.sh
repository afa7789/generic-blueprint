#!/usr/bin/env bash
#
# Design-system lint (FEAT-081).
#
# Fails when a component source contains
#   - a hex literal           -> use a semantic token from src/styles/tokens.css
#   - a retired token         -> use its semantic replacement
#
# Raw values are only allowed in the token layer itself (src/styles/tokens.css),
# which is excluded from the scan.
#
# Contract and token map: src/styles/DESIGN.md
#
# Usage:
#   bash frontend/scripts/check-tokens.sh [path ...]
#
# With no path, scans <frontend>/src.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
FRONTEND_DIR="$(dirname "$SCRIPT_DIR")"

# The single source of truth for raw values.
TOKEN_SOURCES_RE='/styles/tokens\.css$'
# Tests and fixtures may legitimately contain raw values in assertions.
SKIP_RE='/(__tests__|node_modules|dist)/'

# Tokens retired in favour of the semantic layer (src/styles/tokens.css).
# The boundary keeps replacements such as --shadow-md, --color-text or
# --font-sans legal.
RETIRED_RE='--(bg|text|text-h|border|code-bg|accent|accent-bg|accent-border|social-bg|shadow|sans|heading|mono)($|[[:space:],:;)])'

# Hex literals of 3, 4, 6 or 8 digits, in value position.
# The left boundary rejects anything glued to the #: character references such
# as &#39; or &#9776; (the & introducer), and identifiers such as foo#f00. The
# trailing boundary keeps id selectors and anchors such as #app or #next-steps
# out of the result.
HEX_RE='(^|[^&[:alnum:]_#-])(#[0-9a-fA-F]{8}|#[0-9a-fA-F]{6}|#[0-9a-fA-F]{4}|#[0-9a-fA-F]{3})([^0-9a-fA-F]|$)'

usage() {
  sed -n '3,17p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
}

case "${1:-}" in
  -h | --help)
    usage
    exit 0
    ;;
esac

if [ "$#" -gt 0 ]; then
  ROOTS=("$@")
else
  # Relative paths keep the report readable.
  cd "$FRONTEND_DIR"
  ROOTS=("src")
fi

FILES=()
for root in "${ROOTS[@]}"; do
  if [ ! -e "$root" ]; then
    echo "check-tokens: no such path: $root" >&2
    exit 2
  fi
  while IFS= read -r file; do
    [[ "$file" =~ $TOKEN_SOURCES_RE ]] && continue
    [[ "$file" =~ $SKIP_RE ]] && continue
    FILES+=("$file")
  done < <(find "$root" -type f \( -name '*.vue' -o -name '*.css' -o -name '*.ts' -o -name '*.tsx' -o -name '*.html' \) | sort)
done

if [ "${#FILES[@]}" -eq 0 ]; then
  echo "check-tokens: no component sources found"
  exit 0
fi

hex_hits="$(grep -HnE -e "$HEX_RE" "${FILES[@]}" || true)"
retired_hits="$(grep -HnE -e "$RETIRED_RE" "${FILES[@]}" || true)"

report() {
  local label="$1" hits="$2"
  [ -z "$hits" ] && return 0
  while IFS= read -r line; do
    printf '%s: %s\n' "$label" "$line"
  done <<<"$hits"
}

hex_count=0
[ -n "$hex_hits" ] && hex_count="$(grep -c . <<<"$hex_hits")"
retired_count=0
[ -n "$retired_hits" ] && retired_count="$(grep -c . <<<"$retired_hits")"
total=$((hex_count + retired_count))

if [ "$total" -eq 0 ]; then
  printf 'check-tokens: ok (%d files scanned, no hex literal, no retired token)\n' "${#FILES[@]}"
  exit 0
fi

all_hits="$hex_hits"
if [ -n "$retired_hits" ]; then
  all_hits="${all_hits}${all_hits:+
}${retired_hits}"
fi
violating_files="$(cut -d: -f1 <<<"$all_hits" | sort -u | grep -c .)"

{
  report "hex-literal" "$hex_hits"
  report "retired-token" "$retired_hits"
  echo
  printf 'check-tokens: FAIL - %d violation(s) in %d file(s) (%d hex literal, %d retired token)\n' \
    "$total" "$violating_files" "$hex_count" "$retired_count"
  echo "Use semantic tokens from src/styles/tokens.css; the token map is in src/styles/DESIGN.md."
} >&2

exit 1
