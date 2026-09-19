#!/usr/bin/env bash
# ---------------------------------------------------------------------------
# lib-release.sh — shared release primitives for deploy-native.sh / rollback.sh
#
# Sourced, not executed. Callers own `set -euo pipefail` and error reporting.
#
# Layout on the host:
#   /opt/blueprint/releases/<sha>/   immutable release (bin/, frontend/, ...)
#   /opt/blueprint/current           -> the release serving traffic
#   /opt/blueprint/previous          -> the release a rollback would go back to
# ---------------------------------------------------------------------------

APP_DIR="${BLUEPRINT_APP_DIR:-/opt/blueprint}"
RELEASES_DIR="$APP_DIR/releases"
INCOMING_DIR="$RELEASES_DIR/incoming"
CURRENT_LINK="$APP_DIR/current"
PREVIOUS_LINK="$APP_DIR/previous"
NGINX_SITE="${BLUEPRINT_NGINX_SITE:-/etc/nginx/sites-available/blueprint}"
NGINX_SNAPSHOT="$APP_DIR/nginx/blueprint.conf.previous"
HEALTH_URL="${BLUEPRINT_HEALTH_URL:-http://127.0.0.1:8080/healthz}"
HEALTH_RETRIES="${BLUEPRINT_HEALTH_RETRIES:-30}"
HEALTH_INTERVAL="${BLUEPRINT_HEALTH_INTERVAL:-2}"
SERVICES=(blueprint-api blueprint-health blueprint-worker)
BINARIES=(blueprint-api blueprint-health blueprint-worker)

log()  { echo "[release] $*"; }
warn() { echo "[release] $*" >&2; }
die()  { warn "$*"; exit 1; }

# resolve a release id (or path) to its directory
release_dir() {
  local id="$1"
  if [[ -d "$id" ]]; then
    (cd "$id" && pwd -P)
  else
    echo "$RELEASES_DIR/$id"
  fi
}

current_target() {
  [[ -L "$CURRENT_LINK" ]] || return 1
  (cd "$CURRENT_LINK" && pwd -P)
}

previous_target() {
  [[ -L "$PREVIOUS_LINK" ]] || return 1
  (cd "$PREVIOUS_LINK" && pwd -P)
}

# Swap a symlink in one rename(2): a reader sees either the old target or the
# new one, never a missing link. GNU `mv -T` does it; BSD mv has no -T (it
# would move *into* the directory the link points at), so perl renames there.
atomic_swap_symlink() {
  local target="$1"
  local link="$2"
  local tmp="$link.next"
  ln -sfn "$target" "$tmp"
  if mv -T "$tmp" "$link" 2>/dev/null; then
    return 0
  fi
  if command -v perl >/dev/null 2>&1 && \
     perl -e 'rename($ARGV[0], $ARGV[1]) or exit 1' "$tmp" "$link" 2>/dev/null; then
    return 0
  fi
  warn "No rename(2) available (mv -T/perl); swapping $link with ln -sfn"
  ln -sfn "$target" "$link"
  rm -f "$tmp"
}

# Atomic swap of the live release.
activate() {
  atomic_swap_symlink "$1" "$CURRENT_LINK"
}

point_previous_at() {
  atomic_swap_symlink "$1" "$PREVIOUS_LINK"
}

# Gate: an incomplete artifact never reaches `current`. The release is the
# whole app — both binaries and the frontend — because one symlink serves them.
verify_release() {
  local dir
  dir="$(release_dir "$1")"
  [[ -d "$dir/bin" ]] || die "Missing release artifacts: $dir/bin"
  local binary
  for binary in "${BINARIES[@]}"; do
    [[ -f "$dir/bin/$binary" ]] || die "Missing binary: $binary"
    [[ -s "$dir/bin/$binary" ]] || die "Empty binary: $binary"
    [[ -x "$dir/bin/$binary" ]] || die "Binary is not executable: $binary"
  done
  [[ -f "$dir/frontend/index.html" ]] || die "Missing release frontend: $dir/frontend/index.html"
}

restart_services() {
  systemctl daemon-reload
  systemctl restart "${SERVICES[@]}"
}

reload_proxy() {
  if systemctl list-unit-files nginx.service &>/dev/null; then
    systemctl reload nginx
  fi
}

health_check() {
  local attempt
  for ((attempt = 1; attempt <= HEALTH_RETRIES; attempt++)); do
    if curl -fsS "$HEALTH_URL" >/dev/null 2>&1; then
      return 0
    fi
    [[ "$attempt" -lt "$HEALTH_RETRIES" ]] && sleep "$HEALTH_INTERVAL"
  done
  return 1
}

# Proxy config ships with the release when the artifact carries nginx/.
# The live file is snapshotted first so a rollback can revert the proxy too.
install_proxy_config() {
  local dir
  dir="$(release_dir "$1")"
  [[ -f "$dir/nginx/blueprint.conf" ]] || return 0
  install -d "$(dirname "$NGINX_SNAPSHOT")"
  [[ -f "$NGINX_SITE" ]] && cp -a "$NGINX_SITE" "$NGINX_SNAPSHOT"
  cp -a "$dir/nginx/blueprint.conf" "$NGINX_SITE"
  nginx -t
}

restore_proxy_config() {
  [[ -f "$NGINX_SNAPSHOT" ]] || return 0
  log "Restoring proxy config from $NGINX_SNAPSHOT"
  cp -a "$NGINX_SNAPSHOT" "$NGINX_SITE"
}
