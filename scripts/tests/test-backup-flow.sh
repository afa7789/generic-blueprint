#!/usr/bin/env bash

# test-backup-flow.sh — exercises scripts/backup.sh with stubbed pg_dump/aws,
# covering both the happy path and the failure path, without a database.

set -uo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

sandbox
bash3_shim

# GNU stat, which backup.sh uses for the retention pass.
stub stat <<'EOF'
#!/usr/bin/env bash
if [ "${1:-}" = "-c" ] && [ "${2:-}" = "%Y" ]; then
    exec /usr/bin/stat -f %m "$3"
fi
exec /usr/bin/stat "$@"
EOF

cat > "$SANDBOX/prod.env" <<'EOF'
DATABASE_URL=postgres://blueprint:s3cret@db.internal:5432/blueprint
AWS_BUCKET=blueprint-backups
EOF
export BLUEPRINT_ENV_FILE="$SANDBOX/prod.env"

echo "== success path =="
stub pg_dump <<'EOF'
#!/usr/bin/env bash
echo "PGDMP-STUB-PAYLOAD"
EOF
stub aws <<'EOF'
#!/usr/bin/env bash
echo "$*" >> "$AWS_CALLS"
EOF
stub gzip <<'EOF'
#!/usr/bin/env bash
# -t is the integrity check backup.sh runs on the archive it just wrote.
[ "${1:-}" = "-t" ] && exit 0
cat
EOF

export BLUEPRINT_BACKUP_DIR="$SANDBOX/backups"
export AWS_CALLS="$SANDBOX/aws-calls.txt"

PATH="$(stub_path)" bash "$ROOT/scripts/backup.sh" > "$SANDBOX/success.log" 2>&1
status=$?

check "success path exits 0" test "$status" -eq 0
check "success path writes exactly one dump" test "$(ls "$BLUEPRINT_BACKUP_DIR" | wc -l)" -eq 1
check "success path uploads to S3" test -s "$AWS_CALLS"
check_output "success path reports completion" "Backup complete." "$(cat "$SANDBOX/success.log")"

echo
echo "== failure path (pg_dump dies halfway) =="
rm -rf "$BLUEPRINT_BACKUP_DIR" "$AWS_CALLS"
stub pg_dump <<'EOF'
#!/usr/bin/env bash
echo "partial output before the error"
exit 1
EOF

PATH="$(stub_path)" bash "$ROOT/scripts/backup.sh" > "$SANDBOX/failure.log" 2>&1
status=$?

check "failure path exits non-zero" test "$status" -ne 0
check "failure path leaves no backup behind" test ! -d "$BLUEPRINT_BACKUP_DIR" -o -z "$(ls -A "$BLUEPRINT_BACKUP_DIR" 2>/dev/null)"
check "failure path skips the S3 upload" test ! -s "$AWS_CALLS"
check_output "failure path names the cause" "pg_dump failed" "$(cat "$SANDBOX/failure.log")"

echo
echo "== missing env file =="
BLUEPRINT_ENV_FILE="$SANDBOX/nope.env" PATH="$(stub_path)" \
    bash "$ROOT/scripts/backup.sh" > "$SANDBOX/noenv.log" 2>&1
status=$?
check "missing env file exits non-zero" test "$status" -ne 0
check_output "missing env file is reported" "Env file not found" "$(cat "$SANDBOX/noenv.log")"

echo
echo "== unreadable archive fails the integrity check =="
rm -rf "$BLUEPRINT_BACKUP_DIR" "$AWS_CALLS"
stub pg_dump <<'EOF'
#!/usr/bin/env bash
echo "PGDMP-STUB-PAYLOAD"
EOF
stub gzip <<'EOF'
#!/usr/bin/env bash
if [ "${1:-}" = "-t" ]; then
    echo "gzip: stdin: unexpected end of file" >&2
    exit 1
fi
cat
EOF

PATH="$(stub_path)" bash "$ROOT/scripts/backup.sh" > "$SANDBOX/corrupt.log" 2>&1
status=$?

check "corrupt archive exits non-zero" test "$status" -ne 0
check "corrupt archive leaves no backup behind" \
    test ! -d "$BLUEPRINT_BACKUP_DIR" -o -z "$(ls -A "$BLUEPRINT_BACKUP_DIR" 2>/dev/null)"
check "corrupt archive is never mirrored" test ! -s "$AWS_CALLS"
check_output "corrupt archive names the cause" "integrity check" "$(cat "$SANDBOX/corrupt.log")"

summary
