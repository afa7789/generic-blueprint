#!/bin/sh
# Kit boundary gate — mandatory rule (FEAT-160): no module under backend/kit/**
# may import backend/internal/**.
#
# Verified by command, not by review:
#   sh backend/kit/check-boundary.sh
#
# Exit status: 0 when the boundary is clean, 1 listing every forbidden import.
#
# The four eligibility gate rules (see backend/kit/README.md) are:
#   1. reinterpreted/reinvented in >= 2 forks
#   2. drift > 0 (survived byte-identical in no fork)
#   3. zero import of backend/internal/**          <- mechanized by this script
#   4. explicit struct configuration, no package-level global variable

set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
cd "$root"

forbidden='(^|/)internal/'
modules=0
violations=0

for gomod in backend/kit/*/go.mod; do
	[ -f "$gomod" ] || continue
	modules=$((modules + 1))
	dir=${gomod%/go.mod}

	# go list resolves the real import graph; comments and string literals are
	# not mistaken for imports. -e tolerates broken packages and still reports
	# their imports. GOWORK=off keeps the check honest: in workspace mode an
	# unlisted module would be skipped and a violation would slip through, so
	# every kit module is resolved standalone, against its own go.mod.
	#
	# go files _test.go imports under TestImports (same-package tests) and
	# XTestImports (external *_test package), never under Imports, so reading
	# Imports alone lets a kit test import backend/internal/** unnoticed
	# (AUDIT-012). All three fields are rendered; each field's join carries its
	# own line separator so an empty field cannot glue two paths into a bogus
	# one.
	imports=$(cd "$dir" && GOWORK=off go list -e -f '{{join .Imports "\n"}}
{{join .TestImports "\n"}}
{{join .XTestImports "\n"}}' ./... 2>/dev/null) || {
		echo "FAIL: go list failed in $dir" >&2
		exit 1
	}

	for imp in $(printf '%s\n' "$imports" | sort -u); do
		if printf '%s\n' "$imp" | grep -Eq "$forbidden"; then
			echo "VIOLATION: $dir imports $imp" >&2
			violations=$((violations + 1))
		fi
	done
done

if [ "$modules" -eq 0 ]; then
	echo "FAIL: no kit module found (backend/kit/*/go.mod)" >&2
	exit 1
fi

if [ "$violations" -ne 0 ]; then
	echo "FAIL: $violations internal/ import(s) in kit modules" >&2
	exit 1
fi

echo "OK: $modules kit module(s) without internal/ imports"
