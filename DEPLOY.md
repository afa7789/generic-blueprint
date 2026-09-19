# Blueprint — Deployment Guide

## Overview

Blueprint deploys as two Go binaries + Vue 3 static frontend on a VPS with Nginx reverse proxy.

```
Internet → Nginx (SSL + Brotli) → Go API :8080
                                 → Health Monitor :8081
                                 → Frontend (static files)
                                 → pgweb :8082
                                 → Grafana :3000
```

---

## 1. VPS Provisioning

### Automated (recommended)

From your local machine:

```bash
bash scripts/setup-vps-runner.sh user@your-vps [db_password] [redis_password]
```

This script:
1. Copies `setup-vps.sh` + systemd units to the VPS
2. Executes via `ssh -t` with sudo
3. Downloads the generated `.env.production` back to `scripts/.env.production.local`

If passwords are omitted, they're generated automatically with `openssl rand`.

### Via CI

`.github/workflows/provision-production-services.yml` runs the same provisioning from GitHub Actions: manual dispatch only (it needs the `confirm` input), with a secret pre-flight, ephemeral SSH config and `ADMIN_IP` passed through the environment (not committed anywhere).

### Re-running it

Provisioning is idempotent and safe to re-run on a live host:

- an existing `/opt/blueprint/.env.production` is the source of truth — re-running never rotates the database/Redis passwords or the JWT secret out from under a running deployment (delete the file to rotate deliberately);
- users, directories, databases and units are created only when absent, and the database role's password is converged to the env file;
- an optional ops service that fails to install (Grafana, Prometheus, node_exporter, pgweb, Certbot) does **not** abort the run — it is reported and skipped, and the deployment-critical work still completes.

### What gets installed

| Software | Method | Version |
|----------|--------|---------|
| Go | Official tarball | Latest stable |
| Bun | Official installer | Latest |
| PostgreSQL | pgdg apt repo | 16 |
| Redis | apt | 7 |
| Nginx | ppa:ondrej/nginx-mainline | Latest |
| Brotli module | libnginx-mod-http-brotli-* | Matches Nginx |
| Certbot | snap | Latest |
| pgweb | GitHub releases binary | Latest |
| Prometheus | Official binary | Latest LTS |
| Node Exporter | Official binary | Latest |
| Grafana | Official apt repo | Latest |

### What gets configured

- System user `blueprint` (no login shell)
- Directories: `/opt/blueprint/{backups,uploads,logs,scripts,releases,releases/incoming}`
- Systemd units: `blueprint-api.service`, `blueprint-health.service`, `blueprint-worker.service`
- PostgreSQL: user `blueprint` + database `blueprint`
- Redis: password authentication
- UFW firewall: 22, 80, 443 open; 8081/3000/9090 restricted
- `.env.production` with all credentials and config

### Manual provisioning

If you prefer to set up manually, run on the VPS:

```bash
sudo bash scripts/setup-vps.sh [db_password] [redis_password]
```

Or for just the dependencies (no DB/service configuration):

```bash
sudo bash scripts/install.sh
```

---

## 2. Nginx + SSL

```bash
sudo bash /opt/blueprint/scripts/setup-nginx.sh your-domain.com
```

### What it configures

- **Reverse proxy**: `/api/` → `:8080`, `/health` → `:8081`, `/pgweb/` → `:8082`, `/grafana/` → `:3000`
- **Static files**: Frontend served from `/opt/blueprint/current/frontend/` (through the release symlink)
- **Compression**: Brotli (level 6) + gzip fallback
- **SSL**: Certbot with auto-renewal (optional, interactive prompt)
- **HTTP/2**: Enabled
- **Rate limiting**: 30r/s for API, 5r/s for auth endpoints
- **Security headers**: HSTS, X-Frame-Options, X-Content-Type-Options, Referrer-Policy, Permissions-Policy
- **Cache**: 1 year for static assets (immutable), no-cache for service worker
- **SSE**: Buffering disabled for `/api/v1/admin/logs/stream`
- **SPA**: Fallback to `index.html` for client-side routing
- **Uploads**: `/static/` aliased to `/opt/blueprint/uploads/`

---

## 3. Monitoring Setup

```bash
sudo bash /opt/blueprint/scripts/setup-monitoring.sh
```

### Prometheus

Scrapes:
- Node Exporter (`:9100`) — host metrics (CPU, memory, disk, network)
- Blueprint API (`:8080/healthz`) — application health
- Health Monitor (`:8081/health?format=json`) — service health checks

Config at `/etc/prometheus/prometheus.yml`.

### Grafana

- Accessible at `https://your-domain.com/grafana/`
- Default credentials: admin/admin (change on first login)
- Prometheus datasource auto-configured

### Node Exporter

Exposes host metrics for Prometheus on `:9100`.

---

## 4. Deploy

### How it works

Production deploys use **immutable artifacts**. CI builds everything (binaries, frontend, Grafana config) and uploads a complete release bundle to the VPS. A promotion script on the server activates it — no build tools needed on the host.

```
GitHub Actions (CI) → build release → rsync to VPS → deploy-native.sh → health check
```

### Automatic deploy (recommended)

Pushing to `main` triggers the pipeline automatically:

1. **CI** runs security, build, lint, test, e2e, and semantic-release.
2. On success, **deploy.yml** builds a release bundle:
   - `bin/blueprint-api` + `bin/blueprint-health` + `bin/blueprint-worker` (Linux amd64, static)
   - `frontend/` (Vue 3 dist)
   - `grafana/` (dashboards + provisioning)
3. Uploads to `/opt/blueprint/releases/incoming/<sha>/`
4. Runs `deploy-native.sh <sha>` on the VPS
5. Health check passes → done. Fails → `current` is swapped back to the previous release, the proxy config is restored, and the deploy exits non-zero.

### Secrets required

| Secret | Purpose |
|--------|---------|
| `VPS_SSH_KEY` | SSH private key for the VPS |
| `VPS_HOST` | VPS hostname or IP |
| `VPS_USER` | SSH user (default: `blueprint`) |

### Manual deploy (fallback)

For emergencies or when CI is unavailable, the old local-build-and-upload flow still works:

```bash
cp scripts/.deploy.env.example scripts/.deploy.env
# edit .deploy.env with your VPS credentials

make deploy           # Deploy backend + frontend
make deploy-backend   # Backend only
make deploy-frontend  # Frontend only
make deploy-dry       # Dry run (preview)
```

### Deploy flow — automatic (deploy.yml)

1. **Checkout** code at the commit SHA that passed CI
2. **Build** Go binaries with `CGO_ENABLED=0 -trimpath -ldflags="-s -w"`
3. **Build** frontend with `bun run build`
4. **Assemble** Grafana dashboards + provisioning
5. **Upload** entire release to `/opt/blueprint/releases/incoming/<sha>/`
6. **Activate** by running `deploy-native.sh <sha>` on the VPS

### Deploy flow — deploy-native.sh (on VPS)

1. **Gate** — verify the uploaded artifact carries all three binaries and the frontend before anything moves
2. **Publish** — copy the artifact into `releases/<sha>/` through a staging dir and `rename(2)` it in place; an existing release id is reused, never rewritten
3. **Remember** — record the release serving now as `/opt/blueprint/previous`
4. **Swap** — `current` → `releases/<sha>` in one `rename(2)`, so a reader sees the old or the new release, never a half-written link
5. **Restart** — `blueprint-api`, `blueprint-health`, `blueprint-worker` (the units start `/opt/blueprint/current/bin/<binary>`), reload nginx
6. **Health check** — 30 retries, 2s interval, `curl /healthz`
7. **Rollback** automatically on failure: swap `current` back to `previous`, restore the proxy config, restart, re-check health, exit non-zero
8. **Cleanup** — drop `releases/incoming/<sha>/` and keep the newest `BLUEPRINT_KEEP_RELEASES` releases (default 5) besides `current` and `previous`

### Deploy flow — manual (deploy.sh)

1. **Build** locally: `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w"` for api/health/worker
2. **Upload** the artifact to `releases/incoming/<sha>/` (`<sha>` = `git rev-parse --short=12 HEAD`)
3. **Upload** `deploy-native.sh` + `lib-release.sh` + `rollback.sh` to `/opt/blueprint/scripts/`
4. **Activate** by running `deploy-native.sh <sha>` on the host — same gates, same atomic swap, same auto-rollback as CI. The script never writes into the live release.

### Deploy flow — Frontend

`deploy.sh --frontend` ships `frontend/` inside a release; nginx serves `/opt/blueprint/current/frontend`, so the site switches with the same atomic swap and reverts with the same rollback. The old `rsync dist/ → /opt/blueprint/frontend` path is gone.

---

## 5. Service Control

```bash
bash /opt/blueprint/scripts/start.sh          # Start all (api + health + worker)
bash /opt/blueprint/scripts/start.sh api      # Start API only
bash /opt/blueprint/scripts/start.sh health   # Start health monitor only
bash /opt/blueprint/scripts/start.sh worker   # Start job worker only
bash /opt/blueprint/scripts/stop.sh           # Stop all
bash /opt/blueprint/scripts/restart.sh        # Restart all
```

---

## 6. Rollback

### Automatic (deploy-native.sh)

If the health check fails after a deploy, `deploy-native.sh` swaps `current` back to the `previous` release, restores the proxy config, restarts the services and re-runs the health check. It then exits non-zero.

### Manual

```bash
bash /opt/blueprint/scripts/rollback.sh
```

Swaps `current` to the `previous` release, restores the proxy config, restarts the services and runs the health check. It refuses to run when there is no previous release recorded, or when the release asked for is already serving.

### From a specific release

Releases are kept on disk for rollback: everything the prune pass retains is a valid target. To roll back (or re-promote) a specific release:

```bash
ls /opt/blueprint/releases/          # find the SHA you want
bash /opt/blueprint/scripts/deploy-native.sh <sha>
bash /opt/blueprint/scripts/rollback.sh <sha>
```

---

## 7. Health Checks

```bash
bash /opt/blueprint/scripts/health.sh
```

| Check | What it tests | Fail condition |
|-------|---------------|----------------|
| API | `curl /healthz` | HTTP error or timeout |
| PostgreSQL | `pg_isready` | Connection failed |
| Redis | `redis-cli ping` | No PONG |
| Disk | `df /` | Usage > 80% |
| Backup | Last `.dump.gz` age | Older than 25 hours |
| Health Monitor | `curl :8081/health` | HTTP error |

Output: `{"checks":[...],"overall":"healthy|unhealthy"}`

Exit code: 0 = healthy, 1 = unhealthy.

### Telegram alerts

```bash
bash /opt/blueprint/scripts/health.sh --telegram
```

Requires `TELEGRAM_BOT_TOKEN` and `TELEGRAM_CHAT_ID` in env.

---

## 8. Backup

```bash
bash /opt/blueprint/scripts/backup.sh
```

- **Method**: `pg_dump -Fc | gzip`
- **Location**: `/opt/blueprint/backups/blueprint_YYYYMMDD_HHMMSS.dump.gz`
- **Verification**: the archive is checked with `gzip -t` right after it is written; a truncated dump is deleted and the run fails, so retention and `health.sh` never treat an unreadable file as the newest backup
- **Retention**: 7 daily, 4 weekly, 12 monthly
- **Off-host mirror**: copied to `s3://$AWS_BUCKET/backups/` when `AWS_BUCKET` is set
- **Logs**: `/opt/blueprint/logs/backup.log`

### Restore

```bash
gunzip -c /opt/blueprint/backups/blueprint_20260409_020000.dump.gz | pg_restore -d blueprint
```

---

## 9. Monitoring (Cron)

```bash
bash /opt/blueprint/scripts/monitor.sh
```

6 checks: API, PostgreSQL, Redis, Disk, Memory, SSL cert expiry. JSON output. Telegram alert on failure. Run via cron every 5 minutes.

---

## 10. Performance Audit

```bash
bash /opt/blueprint/scripts/check-perf.sh your-domain.com
```

Tests: Brotli, gzip, HTTP/2, Cache-Control, HSTS, X-Frame-Options, X-Content-Type-Options, Referrer-Policy, CSP.

---

## 11. Cron Setup

```bash
crontab scripts/crontab.example
```

`scripts/crontab.example` is the versioned source of truth: each line carries its justification, sets its own `PATH`/`SHELL` and writes to its own log under `/opt/blueprint/logs` (backup, monitor, certbot, cleanup), so one noisy duty cannot drown another.

| Schedule | Duty | Log |
|----------|------|-----|
| `0 2 * * *` | `backup.sh` — database backup with retention tiers + optional off-host mirror | `backup.log` |
| `*/5 * * * *` | `monitor.sh` — health/monitor sweep, non-zero exit when unhealthy | `monitor.log` |
| `0 4 * * 0` | `certbot renew` — TLS renewal, reloads nginx on renewal | `certbot.log` |
| `0 3 1 * *` | log cleanup — removes `*.log` older than 30 days | `cleanup.log` |

---

## 12. Systemd Services

The units are versioned in `scripts/systemd/` and installed by `setup-vps.sh` / `install.sh`. Every service:

- starts its binary through the release symlink (`ExecStart=/opt/blueprint/current/bin/<binary>`), so activating a release never rewrites a unit;
- declares its dependencies explicitly (`After=`/`Wants=` on `network-online.target`, `postgresql.service`, `redis-server.service`);
- runs under the same hardening set: `NoNewPrivileges`, `PrivateTmp`, `PrivateDevices`, `ProtectSystem=strict`, `ProtectHome`, `ProtectKernel*`, `ProtectControlGroups`, `ProtectClock`, `ProtectHostname`, `RestrictSUIDSGID`, `RestrictRealtime`, `RestrictNamespaces`, `RestrictAddressFamilies`, `LockPersonality`, `MemoryDenyWriteExecute`, `SystemCallArchitectures=native` and an empty `CapabilityBoundingSet`.

| Unit | ExecStart | Extra |
|------|-----------|-------|
| `blueprint-api.service` | `/opt/blueprint/current/bin/blueprint-api` | `ReadWritePaths=/opt/blueprint/uploads /opt/blueprint/logs`, `LimitNOFILE=65536` |
| `blueprint-health.service` | `/opt/blueprint/current/bin/blueprint-health` | `PartOf=blueprint-api.service`, no writable host path |
| `blueprint-worker.service` | `/opt/blueprint/current/bin/blueprint-worker` | `KillSignal=SIGTERM`, `TimeoutStopSec=30` for job draining |

Inspect the effective settings on the host with `systemd-analyze security blueprint-api.service`.

---

## 13. Environment Variables (Production)

Generated by `setup-vps.sh` at `/opt/blueprint/.env.production`:

```env
DATABASE_URL=postgres://blueprint:PASSWORD@localhost:5432/blueprint?sslmode=disable
DATABASE_MIGRATION_URL=postgres://blueprint:PASSWORD@localhost:5432/blueprint?sslmode=disable
REDIS_URL=redis://:PASSWORD@localhost:6379
JWT_SECRET=GENERATED_SECRET
PORT=8080
ENV=production
FRONTEND_URL=https://your-domain.com
STORAGE_TYPE=local
UPLOAD_DIR=/opt/blueprint/uploads
PGWEB_URL=http://localhost:8082
GRAFANA_URL=http://localhost:3000/grafana
PROMETHEUS_URL=http://localhost:9090
SMTP_HOST=smtp.example.com
SMTP_PORT=587
STRIPE_KEY=
STRIPE_WEBHOOK_SECRET=
OPENAI_KEY=
TELEGRAM_BOT_TOKEN=
TELEGRAM_CHAT_ID=

# Rate Limiting (defaults — also configurable via Admin > Security)
RATE_LIMIT_API=60
RATE_LIMIT_AUTH=10
RATE_LIMIT_REGISTER=5
RATE_LIMIT_FORGOT=3
MAX_REQUEST_BODY_MB=10

# Email Verification (also toggleable via Admin > Feature Flags)
EMAIL_VERIFICATION_REQUIRED=false
```

---

## 14. VPS Directory Structure

```
/opt/blueprint/
├── current -> releases/<sha>/  # Symlink: the release serving traffic
├── previous -> releases/<sha>/ # Symlink: the target of a rollback
├── releases/
│   ├── incoming/              # Staging area for next deploy (empty after promote)
│   ├── <sha>/                 # Immutable release, never rewritten
│   │   ├── bin/               # blueprint-api, blueprint-health, blueprint-worker
│   │   ├── frontend/          # Vue 3 dist (served through `current`)
│   │   ├── grafana/           # Dashboards + provisioning
│   │   └── nginx/             # Optional: proxy config this release requires
│   └── staging-<sha>/         # Transient, cleaned up by trap
├── uploads/                   # User uploads
├── backups/                   # pg_dump files
├── logs/                      # App logs
├── scripts/                   # Operational scripts (including deploy-native.sh)
└── .env.production            # Environment config
```

---

## Scripts Reference

| Script | Runs on | Purpose |
|--------|---------|---------|
| `setup-vps-runner.sh` | Local | Orchestrates VPS provisioning via SSH |
| `setup-vps.sh` | VPS | Full setup (packages, DB, services, firewall) |
| `install.sh` | VPS | Lightweight dependency installer |
| `setup-nginx.sh` | VPS | Nginx + SSL + Brotli config |
| `setup-monitoring.sh` | VPS | Prometheus + Grafana + Node Exporter |
| `deploy.sh` | Local | Build + upload a release, activate it on the host |
| `deploy-native.sh` | VPS | Publish/activate a release id: gate + atomic swap + health gate + auto-rollback |
| `lib-release.sh` | VPS | Release primitives shared by `deploy-native.sh` and `rollback.sh` |
| `start.sh` / `stop.sh` / `restart.sh` | VPS | Service control |
| `rollback.sh` | VPS | Activate `/opt/blueprint/previous` (or a release id) |
| `health.sh` | VPS | 6-check health report (JSON) |
| `backup.sh` | VPS | pg_dump + retention + S3 |
| `monitor.sh` | VPS | Full monitoring + Telegram (cron) |
| `check-perf.sh` | Any | Performance + security header audit |
