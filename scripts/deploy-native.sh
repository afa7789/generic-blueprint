#!/usr/bin/env bash
set -euo pipefail

# ---------------------------------------------------------------------------
# deploy-native.sh — Promote a CI-built artifact into an immutable release.
#
#   incoming/<sha>/  (uploaded by CI)
#     -> releases/<sha>/            immutable, created once, never mutated
#     -> current -> releases/<sha>  atomic symlink swap
#     -> previous                   kept so rollback.sh can go back (and CI can
#                                   re-activate an existing release id)
#
# The artifact is verified *before* the symlink moves; the release is health
# checked after the restart. A failed health check swaps `current` back to the
# release that was serving, restores the proxy config, and exits non-zero.
#
# Run ON the VPS. Needs root (owns /opt/blueprint) or the blueprint user.
# ---------------------------------------------------------------------------

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=/dev/null
source "$SCRIPT_DIR/lib-release.sh"

KEEP_RELEASES="${BLUEPRINT_KEEP_RELEASES:-5}"

RELEASE_ID="${1:?usage: deploy-native.sh <release-id>}"
SOURCE_DIR="$INCOMING_DIR/$RELEASE_ID"
RELEASE_DIR="$RELEASES_DIR/$RELEASE_ID"
STAGE_DIR="$RELEASES_DIR/.staging-$RELEASE_ID"

cleanup() { rm -rf "$STAGE_DIR"; }
trap cleanup EXIT

# A release id is immutable: the first activation wins, a re-run of an id that
# is already staged reuses the directory instead of writing into it. That is
# also how a specific release is re-activated (rollback to an older id).
build_release() {
  if [[ -d "$RELEASE_DIR" ]]; then
    verify_release "$RELEASE_DIR"
    log "Release $RELEASE_ID already staged, reusing it"
    return
  fi

  verify_release "$SOURCE_DIR"
  rm -rf "$STAGE_DIR"
  mkdir -p "$STAGE_DIR"
  cp -a "$SOURCE_DIR/." "$STAGE_DIR/"

  # A partial upload (--backend / --frontend) carries forward the pieces it did
  # not ship, so the release published to `current` is always the whole app.
  local part
  for part in bin frontend; do
    [[ -e "$STAGE_DIR/$part" ]] && continue
    if [[ -e "$CURRENT_LINK/$part" ]]; then
      log "Carrying forward $part from $(basename "$(current_target)")"
      cp -a "$CURRENT_LINK/$part" "$STAGE_DIR/$part"
    fi
  done

  verify_release "$STAGE_DIR"
  chown -R blueprint:blueprint "$STAGE_DIR"
  # rename(2): the release dir appears complete or not at all. $RELEASE_DIR is
  # known absent here (checked above), so `mv` is a plain rename on both GNU
  # and BSD.
  mv "$STAGE_DIR" "$RELEASE_DIR"
  # mtime is the retention order key; stamp it at publish time so two releases
  # copied from artifacts with preserved timestamps cannot tie.
  touch "$RELEASE_DIR"
  log "Published immutable release $RELEASE_ID"
}

# Grafana provisioning is declarative release content (dashboards + data
# sources), not a versioned binary, so it is synced in place.
install_observability() {
  local dir
  dir="$(release_dir "$1")"
  [[ -d "$dir/grafana" && -d /etc/grafana ]] || return 0
  install -d /etc/grafana/provisioning /var/lib/grafana/dashboards
  rsync -az --delete "$dir/grafana/provisioning/" /etc/grafana/provisioning/
  rsync -az --delete "$dir/grafana/dashboards/" /var/lib/grafana/dashboards/
  if id grafana &>/dev/null; then
    chown -R grafana:grafana /etc/grafana/provisioning /var/lib/grafana/dashboards
  fi
  systemctl restart grafana-server 2>/dev/null || true
}

# Old releases stay on disk for rollback, but not forever. Ordered by publish
# time (newest first), so the oldest releases are the ones retired.
prune_releases() {
  local dir name real target previous count=0
  target="$(current_target || true)"
  previous="$(previous_target || true)"
  while IFS= read -r dir; do
    name="$(basename "$dir")"
    # never touch the upload inbox or a concurrent staging dir
    [[ "$name" == "incoming" || "$name" == .staging-* ]] && continue
    # compare canonical paths: the live/rollback targets are resolved, and a
    # host whose /opt is itself a symlink must still match
    real="$(cd "$dir" 2>/dev/null && pwd -P)" || continue
    [[ "$real" == "$target" || "$real" == "$previous" ]] && continue
    count=$((count + 1))
    [[ "$count" -le "$KEEP_RELEASES" ]] && continue
    log "Pruning old release: $name"
    rm -rf "$dir"
  done < <(ls -1dt "$RELEASES_DIR"/*/ 2>/dev/null | sed 's:/$::')
}

# Automatic rollback: put `current` back on the release that was serving.
rollback_to_previous() {
  local previous
  if ! previous="$(previous_target)"; then
    die "Health check failed and no previous release is available — manual intervention required"
  fi
  warn "Health check failed; rolling back to $(basename "$previous")"
  activate "$previous"
  restore_proxy_config
  restart_services
  reload_proxy
  if health_check; then
    warn "Rollback complete; $(basename "$previous") is serving traffic"
  else
    warn "Rollback health check failed — manual intervention required"
  fi
  exit 1
}

# One flip back is what ops needs; the release that was serving becomes the
# rollback target before the symlink moves.
remember_previous() {
  local target
  if target="$(current_target)"; then
    point_previous_at "$target"
  fi
}

# ---------------------------------------------------------------------------
# Main
# ---------------------------------------------------------------------------
mkdir -p "$RELEASES_DIR" "$INCOMING_DIR"

build_release
install_observability "$RELEASE_DIR"
install_proxy_config "$RELEASE_DIR"

remember_previous
activate "$RELEASE_DIR"
restart_services
reload_proxy

if health_check; then
  rm -rf "$SOURCE_DIR"
  prune_releases
  log "Release activated: $RELEASE_ID"
  exit 0
fi

rollback_to_previous
