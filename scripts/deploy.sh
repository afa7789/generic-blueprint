#!/usr/bin/env bash
set -euo pipefail

# ---------------------------------------------------------------------------
# deploy.sh — Build a release locally and hand it to the host's immutable
# release promoter.
#
# Usage: ./scripts/deploy.sh [--backend] [--frontend] [--all] [--dry-run]
# Reads config from scripts/.deploy.env
#
# The artifact is uploaded to /opt/blueprint/releases/incoming/<sha>/ and
# activated by scripts/deploy-native.sh on the VPS, which does the atomic
# symlink swap, the health gate and the automatic rollback. This script never
# writes into the live release: that is what makes a deploy reversible.
# ---------------------------------------------------------------------------

GREEN='\033[0;32m'
YELLOW='\033[1;33m'
RED='\033[0;31m'
CYAN='\033[0;36m'
NC='\033[0m'

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
DEPLOY_ENV="${BLUEPRINT_DEPLOY_ENV:-$SCRIPT_DIR/.deploy.env}"

info()    { echo -e "${CYAN}[deploy]${NC} $*"; }
success() { echo -e "${GREEN}[deploy]${NC} $*"; }
warn()    { echo -e "${YELLOW}[deploy]${NC} $*"; }
error()   { echo -e "${RED}[deploy]${NC} $*" >&2; }
die()     { error "$*"; exit 1; }

# ---------------------------------------------------------------------------
# Parse flags
# ---------------------------------------------------------------------------
DEPLOY_BACKEND=false
DEPLOY_FRONTEND=false
DRY_RUN=false

for arg in "$@"; do
    case "$arg" in
        --backend)  DEPLOY_BACKEND=true ;;
        --frontend) DEPLOY_FRONTEND=true ;;
        --all)      DEPLOY_BACKEND=true; DEPLOY_FRONTEND=true ;;
        --dry-run)  DRY_RUN=true ;;
        *)          die "Unknown flag: $arg" ;;
    esac
done

if ! $DEPLOY_BACKEND && ! $DEPLOY_FRONTEND; then
    die "Specify at least one of: --backend, --frontend, --all"
fi

# ---------------------------------------------------------------------------
# Load deploy config
# ---------------------------------------------------------------------------
if [ ! -f "$DEPLOY_ENV" ]; then
    die "Missing $DEPLOY_ENV — copy .deploy.env.example and fill in values"
fi

# shellcheck source=/dev/null
source "$DEPLOY_ENV"

VPS_HOST="${VPS_HOST:?VPS_HOST must be set in .deploy.env}"
VPS_USER="${VPS_USER:?VPS_USER must be set in .deploy.env}"
VPS_PATH="${VPS_PATH:-/opt/blueprint}"
DOMAIN="${DOMAIN:-}"

SSH_TARGET="$VPS_USER@$VPS_HOST"
BUILD_DIR="$PROJECT_ROOT/build"
RELEASE_DIR="$BUILD_DIR/release"

# The release id is the artifact identity: same id, same binaries.
RELEASE_ID="$(git -C "$PROJECT_ROOT" rev-parse --short=12 HEAD 2>/dev/null || date +%Y%m%d%H%M%S)"

run() {
    if $DRY_RUN; then
        echo -e "${YELLOW}[dry-run]${NC} $*"
    else
        eval "$@"
    fi
}

ssh_run() {
    if $DRY_RUN; then
        echo -e "${YELLOW}[dry-run ssh]${NC} $*"
    else
        ssh "$SSH_TARGET" "$@"
    fi
}

# ---------------------------------------------------------------------------
# Build the release artifact
# ---------------------------------------------------------------------------
build_backend() {
    mkdir -p "$RELEASE_DIR/bin"
    info "Building blueprint-api..."
    run "cd \"$PROJECT_ROOT/backend\" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags=\"-s -w\" -o \"$RELEASE_DIR/bin/blueprint-api\" ./cmd/server"

    info "Building blueprint-health..."
    run "cd \"$PROJECT_ROOT/backend\" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags=\"-s -w\" -o \"$RELEASE_DIR/bin/blueprint-health\" ./cmd/health"

    info "Building blueprint-worker..."
    run "cd \"$PROJECT_ROOT/backend\" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags=\"-s -w\" -o \"$RELEASE_DIR/bin/blueprint-worker\" ./cmd/worker"
}

build_frontend() {
    info "Building frontend..."
    run "cd \"$PROJECT_ROOT/frontend\" && bun run build"
    mkdir -p "$RELEASE_DIR/frontend"
    run "cp -a \"$PROJECT_ROOT/frontend/dist/.\" \"$RELEASE_DIR/frontend/\""
}

# ---------------------------------------------------------------------------
# Upload and promote
# ---------------------------------------------------------------------------
promote() {
    info "Uploading release $RELEASE_ID to $VPS_PATH/releases/incoming/$RELEASE_ID/..."
    ssh_run "mkdir -p $VPS_PATH/releases/incoming/$RELEASE_ID"
    run "rsync -az --delete \"$RELEASE_DIR/\" \"$SSH_TARGET:$VPS_PATH/releases/incoming/$RELEASE_ID/\""

    # The promoter and its primitives live on the host, so the host must be
    # running the same version of them as this checkout.
    run "rsync -az \"$SCRIPT_DIR/deploy-native.sh\" \"$SCRIPT_DIR/lib-release.sh\" \"$SCRIPT_DIR/rollback.sh\" \"$SSH_TARGET:$VPS_PATH/scripts/\""
    ssh_run "chmod +x $VPS_PATH/scripts/deploy-native.sh $VPS_PATH/scripts/rollback.sh"

    info "Activating release (atomic swap + health gate on the host)..."
    if ! $DRY_RUN; then
        if ! ssh "$SSH_TARGET" "$VPS_PATH/scripts/deploy-native.sh $RELEASE_ID"; then
            error "Deploy failed — the host rolled back to the previous release."
            error "Inspect: ssh $SSH_TARGET systemctl status blueprint-api blueprint-health blueprint-worker"
            exit 1
        fi
    else
        echo -e "${YELLOW}[dry-run]${NC} ssh $SSH_TARGET $VPS_PATH/scripts/deploy-native.sh $RELEASE_ID"
    fi
}

# ---------------------------------------------------------------------------
# Main
# ---------------------------------------------------------------------------
if $DRY_RUN; then
    warn "DRY RUN mode — no changes will be made"
else
    mkdir -p "$RELEASE_DIR"
fi

$DEPLOY_BACKEND  && build_backend
$DEPLOY_FRONTEND && build_frontend

promote

success "Deploy finished. Release $RELEASE_ID is live."
