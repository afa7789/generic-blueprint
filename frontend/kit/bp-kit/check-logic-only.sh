#!/bin/sh
# Logic-only gate for @afa/bp-kit (FEAT-163): the published surface must contain
# only frontend logic — services, composables, stores, utils — and must not import
# the visual shell (views, components, assets, styles, router or the app `@` alias).
#
# Verified by command, not by review:
#   sh frontend/kit/bp-kit/check-logic-only.sh
#
# Exit status: 0 when the published surface is logic-only, 1 listing every violation.
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
cd "$root"

if [ ! -d dist ]; then
	echo "FAIL: dist/ missing — run 'npm run build' first" >&2
	exit 1
fi

# 1. The published dist tree holds the four logic layers and nothing else.
expected='composables services stores utils'
layers=$(ls dist | sort | tr '\n' ' ' | sed 's/ $//')
if [ "$layers" != "$expected" ]; then
	echo "FAIL: dist/ contains non-logic layer(s): want '$expected', got '$layers'" >&2
	exit 1
fi

# 2. No module of the published surface imports the visual shell. Only import
#    specifiers are inspected, so the word "views" inside a comment or a route
#    label is not mistaken for an import.
shell='/views/|/components/|/assets/|/styles/|/router/|\.vue$|^@/'
# vue-router is a peer dependency usable for types only: a runtime import would
# mean the kit ships routing instead of leaving it to the shell.
runtime='/vue-router$'

violations=0
for file in $(find dist -type f \( -name '*.js' -o -name '*.d.ts' \) | sort) index.js index.d.ts; do
	pattern=$shell
	case "$file" in
	*.js) pattern="$shell|$runtime" ;;
	esac

	for specifier in $(grep -oE "(from|import)[[:space:]]*[\"'][^\"']+[\"']" "$file" 2>/dev/null |
		sed -E "s/.*[\"']([^\"']+)[\"']/\1/" | sort -u); do
		if printf '%s\n' "$specifier" | grep -Eq "$pattern"; then
			echo "VIOLATION: $file imports $specifier" >&2
			violations=$((violations + 1))
		fi
	done
done

if [ "$violations" -ne 0 ]; then
	echo "FAIL: $violations shell import(s) in the published surface" >&2
	exit 1
fi

echo "OK: published surface is logic-only (services, composables, stores, utils)"
