#!/usr/bin/env bash
set -euo pipefail

# ---------------------------------------------------------------------------
# stop.sh — Stop Blueprint services
# Usage: ./scripts/stop.sh [all|api|health|worker]
# ---------------------------------------------------------------------------

YELLOW='\033[1;33m'
CYAN='\033[0;36m'
NC='\033[0m'

info() { echo -e "${CYAN}[stop]${NC} $*"; }
warn() { echo -e "${YELLOW}[stop]${NC} $*"; }

SERVICE="${1:-all}"

if [ "$SERVICE" = "all" ]; then
    info "Stopping blueprint-api, blueprint-health and blueprint-worker..."
    sudo systemctl stop blueprint-api blueprint-health blueprint-worker
else
    info "Stopping blueprint-$SERVICE..."
    sudo systemctl stop "blueprint-$SERVICE"
fi

warn "Services stopped."
sudo systemctl status blueprint-api blueprint-health blueprint-worker --no-pager || true
