#!/usr/bin/env bash
set -euo pipefail

# ---------------------------------------------------------------------------
# rollback.sh — Put the previous immutable release back in service.
#
#   rollback.sh                 -> activate /opt/blueprint/previous
#   rollback.sh <release-id>    -> activate a specific release already on disk
#
# Run ON the VPS. The swap is the same atomic symlink rename the deploy uses,
# plus the proxy config restored to what the previous release shipped.
# ---------------------------------------------------------------------------

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=/dev/null
source "$SCRIPT_DIR/lib-release.sh"

TARGET="${1:-}"
if [[ -z "$TARGET" ]]; then
  TARGET="$(previous_target)" || \
    die "No previous release recorded at $PREVIOUS_LINK — nothing to roll back to"
fi

TARGET_DIR="$(release_dir "$TARGET")"
[[ -d "$TARGET_DIR" ]] || die "Release not found: $TARGET_DIR"
verify_release "$TARGET_DIR"

CURRENT_ID="$(basename "$(current_target 2>/dev/null)" 2>/dev/null || true)"
if [[ -n "$CURRENT_ID" && "$CURRENT_ID" == "$(basename "$TARGET_DIR")" ]]; then
  die "Release $(basename "$TARGET_DIR") is already serving traffic — nothing to roll back to"
fi

log "Rolling back to $(basename "$TARGET_DIR")"
activate "$TARGET_DIR"
restore_proxy_config
restart_services
reload_proxy

health_check || die "Health check failed after rollback to $(basename "$TARGET_DIR") — manual intervention required"

log "Rollback complete: $(basename "$TARGET_DIR") is serving traffic"
