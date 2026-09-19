#!/usr/bin/env bash
set -euo pipefail

# Color output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m' # No Color

info()    { echo -e "${GREEN}[INFO]${NC} $*"; }
warn()    { echo -e "${YELLOW}[WARN]${NC} $*"; }
error()   { echo -e "${RED}[ERROR]${NC} $*" >&2; }
die()     { error "$*"; exit 1; }

ENV_FILE=/opt/blueprint/.env.production

# url_secret <url> — the password inside a connection URL. Handles
# user:pass@host, :pass@host and a URL with no credentials at all.
url_secret() {
  local rest="${1#*://}"
  case "$rest" in
    *@*) rest="${rest%@*}" ;;
    *)   printf ''; return ;;
  esac
  printf '%s' "${rest#*:}"
}

# Idempotency (FEAT-073): once the env file exists it is the source of truth.
# Re-running provisioning must not rotate the database/Redis passwords or the
# JWT secret out from under a running deployment. Delete the file to rotate.
if [[ -f "$ENV_FILE" ]]; then
  # shellcheck source=/dev/null
  source "$ENV_FILE"
  DB_PASSWORD="$(url_secret "${DATABASE_URL:-}")"
  REDIS_PASSWORD="$(url_secret "${REDIS_URL:-}")"
  JWT_SECRET="${JWT_SECRET:-$(openssl rand -base64 32)}"
  REUSED_ENV=true
else
  DB_PASSWORD="${1:-$(openssl rand -base64 24)}"
  REDIS_PASSWORD="${2:-$(openssl rand -base64 24)}"
  JWT_SECRET="$(openssl rand -base64 32)"
  REUSED_ENV=false
fi

echo "=== Blueprint VPS Setup ==="
echo "DB Password: $DB_PASSWORD"
echo "Redis Password: $REDIS_PASSWORD"
echo ""

[[ $EUID -eq 0 ]] || die "This script must be run as root"

# optional_section <name> <function>: an optional ops service that fails to
# install must not abort the whole provisioning run. The deployment-critical
# parts (user, directories, database, units, firewall, env file) come before or
# after it and still run.
optional_section() {
  local name="$1"; shift
  if "$@"; then
    info "${name} ready"
  else
    warn "${name} failed — continuing without it"
  fi
}

# ---------------------------------------------------------------------------
# 1. System update
# ---------------------------------------------------------------------------
info "Updating system packages..."
apt-get update -y
apt-get upgrade -y

# ---------------------------------------------------------------------------
# 2. Essential packages
# ---------------------------------------------------------------------------
info "Installing essential packages..."
apt-get install -y curl wget git build-essential unzip jq software-properties-common \
  apt-transport-https ca-certificates gnupg lsb-release

# ---------------------------------------------------------------------------
# 3. Go — latest stable from go.dev
# ---------------------------------------------------------------------------
info "Installing Go..."
GO_VERSION=$(curl -fsSL "https://go.dev/dl/?mode=json" | jq -r '.[0].version')
GO_ARCH="linux-amd64"
GO_TAR="${GO_VERSION}.${GO_ARCH}.tar.gz"

if [[ ! -d /usr/local/go ]] || [[ "$(/usr/local/go/bin/go version 2>/dev/null | awk '{print $3}')" != "${GO_VERSION}" ]]; then
  wget -q "https://go.dev/dl/${GO_TAR}" -O "/tmp/${GO_TAR}"
  rm -rf /usr/local/go
  tar -C /usr/local -xzf "/tmp/${GO_TAR}"
  rm "/tmp/${GO_TAR}"
  info "Go ${GO_VERSION} installed"
else
  info "Go ${GO_VERSION} already installed, skipping"
fi

# Add Go to PATH for all users
if [[ ! -f /etc/profile.d/go.sh ]]; then
  echo 'export PATH=$PATH:/usr/local/go/bin' > /etc/profile.d/go.sh
fi
export PATH=$PATH:/usr/local/go/bin

# ---------------------------------------------------------------------------
# 4. Bun
# ---------------------------------------------------------------------------
info "Installing Bun..."
if ! command -v bun &>/dev/null; then
  curl -fsSL https://bun.sh/install | bash
  # Make bun available system-wide
  ln -sf "$HOME/.bun/bin/bun" /usr/local/bin/bun 2>/dev/null || true
  info "Bun installed"
else
  info "Bun already installed, skipping"
fi

# ---------------------------------------------------------------------------
# 5. PostgreSQL 16
# ---------------------------------------------------------------------------
info "Installing PostgreSQL 16..."
if ! command -v psql &>/dev/null; then
  install -d /usr/share/postgresql-common/pgdg
  curl -o /usr/share/postgresql-common/pgdg/apt.postgresql.org.asc --fail \
    https://www.postgresql.org/media/keys/ACCC4CF8.asc
  echo "deb [signed-by=/usr/share/postgresql-common/pgdg/apt.postgresql.org.asc] \
    https://apt.postgresql.org/pub/repos/apt $(lsb_release -cs)-pgdg main" \
    > /etc/apt/sources.list.d/pgdg.list
  apt-get update -y
  apt-get install -y postgresql-16 postgresql-client-16
  systemctl enable postgresql
  systemctl start postgresql
  info "PostgreSQL 16 installed"
else
  info "PostgreSQL already installed, skipping package install"
fi

info "Configuring PostgreSQL user and database..."
su -c "psql -tc \"SELECT 1 FROM pg_roles WHERE rolname='blueprint'\" | grep -q 1 || \
  psql -c \"CREATE USER blueprint WITH PASSWORD '${DB_PASSWORD}';\"" postgres

# Converge the role's password to the env file's value: a re-run must leave the
# application able to authenticate, whatever the role password was before.
su -c "psql -c \"ALTER USER blueprint WITH PASSWORD '${DB_PASSWORD}';\"" postgres

su -c "psql -tc \"SELECT 1 FROM pg_database WHERE datname='blueprint'\" | grep -q 1 || \
  psql -c \"CREATE DATABASE blueprint OWNER blueprint;\"" postgres

su -c "psql -c \"GRANT ALL PRIVILEGES ON DATABASE blueprint TO blueprint;\"" postgres

# ---------------------------------------------------------------------------
# 6. Redis 7
# ---------------------------------------------------------------------------
info "Installing Redis..."
if ! command -v redis-server &>/dev/null; then
  apt-get install -y redis-server
  systemctl enable redis-server
  info "Redis installed"
else
  info "Redis already installed, skipping package install"
fi

info "Configuring Redis password..."
REDIS_CONF="/etc/redis/redis.conf"
if grep -q "^requirepass " "$REDIS_CONF" 2>/dev/null; then
  sed -i "s|^requirepass .*|requirepass ${REDIS_PASSWORD}|" "$REDIS_CONF"
else
  echo "requirepass ${REDIS_PASSWORD}" >> "$REDIS_CONF"
fi
systemctl restart redis-server

# ---------------------------------------------------------------------------
# 7. Nginx with Brotli
# ---------------------------------------------------------------------------
info "Installing Nginx..."
if ! command -v nginx &>/dev/null; then
  add-apt-repository -y ppa:ondrej/nginx-mainline
  apt-get update -y
  apt-get install -y nginx libnginx-mod-http-brotli-filter libnginx-mod-http-brotli-static
  systemctl enable nginx
  systemctl start nginx
  info "Nginx installed"
else
  info "Nginx already installed, skipping"
fi

# ---------------------------------------------------------------------------
# 8. Certbot
# ---------------------------------------------------------------------------
install_certbot() {
  if command -v certbot &>/dev/null; then
    info "Certbot already installed, skipping"
    return 0
  fi
  snap install --classic certbot
  ln -sf /snap/bin/certbot /usr/bin/certbot
  info "Certbot installed"
}
optional_section "Certbot" install_certbot

# ---------------------------------------------------------------------------
# 9. pgweb
# ---------------------------------------------------------------------------
install_pgweb() {
  if [[ -f /usr/local/bin/pgweb ]]; then
    info "pgweb already installed, skipping"
    return 0
  fi
  local version
  version="$(curl -fsSL https://api.github.com/repos/sosedoff/pgweb/releases/latest \
    | jq -r '.tag_name')"
  wget -q "https://github.com/sosedoff/pgweb/releases/download/${version}/pgweb_linux_amd64.zip" \
    -O /tmp/pgweb.zip
  unzip -o /tmp/pgweb.zip -d /tmp/pgweb_extract
  install -m 0755 /tmp/pgweb_extract/pgweb_linux_amd64 /usr/local/bin/pgweb
  rm -rf /tmp/pgweb.zip /tmp/pgweb_extract
  info "pgweb ${version} installed"
}
optional_section "pgweb" install_pgweb

# ---------------------------------------------------------------------------
# 10. Prometheus
# ---------------------------------------------------------------------------
install_prometheus() {
  if [[ ! -f /usr/local/bin/prometheus ]]; then
    # The version lookup needs GitHub; it only runs when the binary is missing
    # so a re-provisioned host works offline.
    local version tar
    version="$(curl -fsSL https://api.github.com/repos/prometheus/prometheus/releases/latest \
      | jq -r '.tag_name' | tr -d 'v')"
    tar="prometheus-${version}.linux-amd64.tar.gz"
    wget -q "https://github.com/prometheus/prometheus/releases/download/v${version}/${tar}" \
      -O "/tmp/${tar}"
    tar -xzf "/tmp/${tar}" -C /tmp
    install -m 0755 "/tmp/prometheus-${version}.linux-amd64/prometheus" /usr/local/bin/prometheus
    install -m 0755 "/tmp/prometheus-${version}.linux-amd64/promtool" /usr/local/bin/promtool
    rm -rf "/tmp/${tar}" "/tmp/prometheus-${version}.linux-amd64"
    info "Prometheus ${version} installed"
  else
    info "Prometheus already installed, skipping binary"
  fi

  mkdir -p /etc/prometheus /var/lib/prometheus
  if [[ ! -f /etc/prometheus/prometheus.yml ]]; then
    cat > /etc/prometheus/prometheus.yml <<'PROMYML'
global:
  scrape_interval: 15s
  evaluation_interval: 15s

scrape_configs:
  - job_name: 'node'
    static_configs:
      - targets: ['localhost:9100']

  - job_name: 'blueprint-api'
    static_configs:
      - targets: ['localhost:8080']
    metrics_path: /healthz
PROMYML
    info "Prometheus config written"
  fi

  if [[ ! -f /etc/systemd/system/prometheus.service ]]; then
    useradd --no-create-home --shell /bin/false prometheus 2>/dev/null || true
    chown -R prometheus:prometheus /etc/prometheus /var/lib/prometheus

    cat > /etc/systemd/system/prometheus.service <<'PROMSVC'
[Unit]
Description=Prometheus Monitoring
After=network.target

[Service]
Type=simple
User=prometheus
Group=prometheus
ExecStart=/usr/local/bin/prometheus \
  --config.file=/etc/prometheus/prometheus.yml \
  --storage.tsdb.path=/var/lib/prometheus \
  --web.listen-address=0.0.0.0:9090
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
PROMSVC

    systemctl daemon-reload
    systemctl enable prometheus
    systemctl start prometheus
    info "Prometheus service created and started"
  fi
}
optional_section "Prometheus" install_prometheus

# ---------------------------------------------------------------------------
# 11. Node Exporter
# ---------------------------------------------------------------------------
install_node_exporter() {
  if [[ ! -f /usr/local/bin/node_exporter ]]; then
    # Version lookup only when the binary is missing (see Prometheus above).
    local version tar
    version="$(curl -fsSL https://api.github.com/repos/prometheus/node_exporter/releases/latest \
      | jq -r '.tag_name' | tr -d 'v')"
    tar="node_exporter-${version}.linux-amd64.tar.gz"
    wget -q "https://github.com/prometheus/node_exporter/releases/download/v${version}/${tar}" \
      -O "/tmp/${tar}"
    tar -xzf "/tmp/${tar}" -C /tmp
    install -m 0755 "/tmp/node_exporter-${version}.linux-amd64/node_exporter" \
      /usr/local/bin/node_exporter
    rm -rf "/tmp/${tar}" "/tmp/node_exporter-${version}.linux-amd64"
    info "Node Exporter ${version} installed"
  else
    info "Node Exporter already installed, skipping binary"
  fi

  if [[ ! -f /etc/systemd/system/node_exporter.service ]]; then
    useradd --no-create-home --shell /bin/false node_exporter 2>/dev/null || true

    cat > /etc/systemd/system/node_exporter.service <<'NESVC'
[Unit]
Description=Prometheus Node Exporter
After=network.target

[Service]
Type=simple
User=node_exporter
Group=node_exporter
ExecStart=/usr/local/bin/node_exporter
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
NESVC

    systemctl daemon-reload
    systemctl enable node_exporter
    systemctl start node_exporter
    info "Node Exporter service created and started"
  fi
}
optional_section "Node Exporter" install_node_exporter

# ---------------------------------------------------------------------------
# 12. Grafana
# ---------------------------------------------------------------------------
install_grafana() {
  if command -v grafana-server &>/dev/null; then
    info "Grafana already installed, skipping"
    return 0
  fi
  mkdir -p /etc/apt/keyrings
  wget -q -O - https://apt.grafana.com/gpg.key | gpg --dearmor \
    > /etc/apt/keyrings/grafana.gpg
  echo "deb [signed-by=/etc/apt/keyrings/grafana.gpg] https://apt.grafana.com stable main" \
    > /etc/apt/sources.list.d/grafana.list
  apt-get update -y
  apt-get install -y grafana
  systemctl enable grafana-server
  systemctl start grafana-server
  info "Grafana installed"
}
optional_section "Grafana" install_grafana

# ---------------------------------------------------------------------------
# 13. System user
# ---------------------------------------------------------------------------
info "Creating system user 'blueprint'..."
if ! id blueprint &>/dev/null; then
  useradd --system --no-create-home --shell /sbin/nologin blueprint
  info "User 'blueprint' created"
else
  info "User 'blueprint' already exists, skipping"
fi

# ---------------------------------------------------------------------------
# 14. Directories
# ---------------------------------------------------------------------------
info "Creating application directories..."
# api/, health/ and frontend/ are gone: the running binaries and assets live in
# an immutable release and are reached through /opt/blueprint/current.
for dir in backups uploads logs scripts releases releases/incoming; do
  mkdir -p "/opt/blueprint/${dir}"
done
chown -R blueprint:blueprint /opt/blueprint
info "Directories created under /opt/blueprint/"

# ---------------------------------------------------------------------------
# 15. Systemd units
# ---------------------------------------------------------------------------
info "Installing Blueprint systemd units..."
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

for svc in blueprint-api blueprint-health blueprint-worker; do
  SRC="${SCRIPT_DIR}/systemd/${svc}.service"
  DST="/etc/systemd/system/${svc}.service"
  if [[ -f "$SRC" ]]; then
    cp "$SRC" "$DST"
    info "Installed ${svc}.service"
  else
    warn "Systemd unit not found at ${SRC}, skipping"
  fi
done

systemctl daemon-reload

# ---------------------------------------------------------------------------
# 16. UFW firewall
# ---------------------------------------------------------------------------
info "Configuring UFW firewall..."
if command -v ufw &>/dev/null; then
  ufw --force reset
  ufw default deny incoming
  ufw default allow outgoing
  ufw allow 22/tcp comment 'SSH'
  ufw allow 80/tcp comment 'HTTP'
  ufw allow 443/tcp comment 'HTTPS'

  # Restricted ports — prompt for admin IP or skip
  ADMIN_IP="${ADMIN_IP:-}"
  if [[ -n "$ADMIN_IP" ]]; then
    ufw allow from "$ADMIN_IP" to any port 8081 comment 'Blueprint Health Monitor'
    ufw allow from "$ADMIN_IP" to any port 3000 comment 'Grafana'
    ufw allow from "$ADMIN_IP" to any port 9090 comment 'Prometheus'
    info "Restricted ports open for $ADMIN_IP"
  else
    warn "ADMIN_IP not set — ports 8081, 3000, 9090 are NOT open."
    warn "Run: ufw allow from YOUR_IP to any port 8081"
    warn "     ufw allow from YOUR_IP to any port 3000"
    warn "     ufw allow from YOUR_IP to any port 9090"
  fi

  ufw --force enable
  info "UFW configured"
else
  warn "ufw not found, skipping firewall configuration"
fi

# ---------------------------------------------------------------------------
# 17. Environment file
# ---------------------------------------------------------------------------
# boot_required_env — one KEY=VALUE line per variable the deployed binaries
# cannot boot without, with the value provisioning generates for it. Derived
# from their boot paths, not from the docs:
#   DATABASE_URL / DATABASE_MIGRATION_URL  config.Load + database.NewPool
#   REDIS_URL                              the worker's boot-time dial
#   JWT_SECRET                             cmd/server Validate() refuses the template default
#   FRONTEND_URL                           cmd/server Validate() refuses a non-https origin
#   EMAIL_FROM                             pkg/notify.NewMailSender refuses a blank sender
#                                          (backend/pkg/notify/mail.go), fatal in cmd/worker
# This is the single declaration of the required set: write_env_file emits it
# and top_up_env_file completes a file that predates a key, so a key added here
# reaches every host instead of being forgotten in one of two lists.
boot_required_env() {
  cat <<BOOTENV
DATABASE_URL=postgres://blueprint:${DB_PASSWORD}@localhost:5432/blueprint?sslmode=disable
DATABASE_MIGRATION_URL=postgres://blueprint:${DB_PASSWORD}@localhost:5432/blueprint?sslmode=disable
REDIS_URL=redis://:${REDIS_PASSWORD}@localhost:6379
JWT_SECRET=${JWT_SECRET}
FRONTEND_URL=https://YOUR_DOMAIN
EMAIL_FROM=noreply@YOUR_DOMAIN
BOOTENV
}

# deployment_env — the rest of the generated file: keys the binaries can boot
# without, written for the operator and the deploy tooling.
deployment_env() {
  cat <<DEPLOYENV
PORT=8080
ENV=production
STORAGE_TYPE=local
UPLOAD_DIR=/opt/blueprint/uploads
PGWEB_URL=http://localhost:8081
DEPLOYENV
}

# write_env_file — the whole file a fresh host gets, on stdout, so
# scripts/tests/test-provision-helpers.sh can exercise its content: this script
# itself only runs as root on a Linux host.
write_env_file() {
  boot_required_env
  deployment_env
}

# top_up_env_file — append the boot-required lines an existing file predates or
# carries blank. A blank EMAIL_FROM is the same crash loop as a missing one
# (NewMailSender rejects it), so both are completed. The append never rewrites a
# line the file already has with a value, so the no-rotation guarantee (FEAT-073)
# still holds while a host provisioned before EMAIL_FROM existed gets it instead
# of keeping a worker that crash-loops.
top_up_env_file() {
  local line key added=
  while IFS= read -r line; do
    key="${line%%=*}"
    if grep -q "^${key}=." "$ENV_FILE"; then
      continue
    fi
    warn "$ENV_FILE has no value for $key — adding the provisioning default"
    # A blank line the file already carries is dropped before the append: two
    # lines for one key would leave the effective value to the reader's order.
    sed -i.bak "/^${key}=$/d" "$ENV_FILE"
    rm -f "$ENV_FILE.bak"
    printf '%s\n' "$line" >> "$ENV_FILE"
    added=1
  done < <(boot_required_env)
  [[ -z "$added" ]] || info "$ENV_FILE completed with the boot-required variables"
}

if [[ "$REUSED_ENV" == true ]]; then
  info "Keeping the existing $ENV_FILE (secrets already in use)"
  top_up_env_file
else
  info "Generating $ENV_FILE..."
  write_env_file > "$ENV_FILE"
  chmod 600 "$ENV_FILE"
  chown blueprint:blueprint "$ENV_FILE"
  info ".env.production written"
fi

# ---------------------------------------------------------------------------
# Summary
# ---------------------------------------------------------------------------
echo ""
echo -e "${GREEN}=== Setup Complete ===${NC}"
echo ""
echo "  PostgreSQL user:   blueprint"
echo "  PostgreSQL db:     blueprint"
echo "  DB password:       ${DB_PASSWORD}"
echo "  Redis password:    ${REDIS_PASSWORD}"
echo "  JWT secret:        ${JWT_SECRET}"
echo ""
echo "  Services:"
echo "    PostgreSQL       :5432"
echo "    Redis            :6379"
echo "    Nginx            :80 / :443"
echo "    Prometheus       :9090"
echo "    Node Exporter    :9100"
echo "    Grafana          :3000  (admin/admin — change on first login)"
echo ""
echo "  Blueprint app dirs: /opt/blueprint/"
echo "  Env file:           /opt/blueprint/.env.production"
echo ""
echo -e "${YELLOW}  Next steps:${NC}"
echo "    1. Edit $ENV_FILE and replace YOUR_DOMAIN"
echo "    2. Configure Nginx vhost and run: certbot --nginx -d your.domain"
echo "    3. Deploy a release: CI uploads to releases/incoming/<sha>/ and runs"
echo "       scripts/deploy-native.sh <sha> (atomic swap + health-gated rollback)"
echo "    4. Or promote manually: /opt/blueprint/scripts/deploy-native.sh <sha>"
echo "    5. Roll back: /opt/blueprint/scripts/rollback.sh"
echo ""
