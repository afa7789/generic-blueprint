#!/usr/bin/env python3
"""Blueprint dev stack: PostgreSQL and Redis embedded in-process, no Docker.

PostgreSQL comes from pgserver and Redis from redislite; dev_stack.sh fetches
both on demand through `uv`, so the machine needs neither Docker nor a
system-wide Postgres/Redis install.

Both servers listen on unix sockets under backend/tmp/devstack. Their DSNs are
written to backend/tmp/devstack/dev.env as DATABASE_URL and REDIS_URL, which is
exactly what the API and the suite consume.

This file only runs the servers in the foreground; dev_stack.sh owns the
lifecycle commands (up/down/status/env).
"""

from __future__ import annotations

import atexit
import os
import signal
import subprocess
import sys
import time
import urllib.parse
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parent.parent
STATE_DIR = REPO_ROOT / "backend" / "tmp" / "devstack"
PGDATA = STATE_DIR / "pgdata"
REDIS_DB = STATE_DIR / "redis" / "redis.db"
ENV_FILE = STATE_DIR / "dev.env"
PID_FILE = STATE_DIR / "supervisor.pid"

DB_USER = "blueprint"
DB_PASSWORD = "blueprint"
DB_NAME = "blueprint"


def log(message: str) -> None:
    print(f"[devstack] {message}", flush=True)


def socket_dir(postgres_uri: str) -> str:
    query = urllib.parse.parse_qs(urllib.parse.urlparse(postgres_uri).query)
    host = query.get("host", [None])[0]
    if not host:
        raise RuntimeError(f"pgserver did not report a unix socket host: {postgres_uri}")
    return host


def database_url(postgres_uri: str) -> str:
    return (
        f"postgresql://{DB_USER}:{DB_PASSWORD}@/{DB_NAME}"
        f"?host={socket_dir(postgres_uri)}&sslmode=disable"
    )


def ensure(db, command: str) -> None:  # noqa: ANN001 - pgserver server handle
    """Run a CREATE that must be idempotent across stack restarts."""
    try:
        db.psql(command)
    except subprocess.CalledProcessError as err:
        output = (err.output or b"").decode() if isinstance(err.output, bytes) else (err.output or "")
        if "already exists" not in output:
            raise


def serve() -> int:
    import pgserver
    import redislite

    STATE_DIR.mkdir(parents=True, exist_ok=True)
    (STATE_DIR / "redis").mkdir(parents=True, exist_ok=True)
    PID_FILE.write_text(f"{os.getpid()}\n")

    stop_called = False

    def shutdown(signum, _frame):  # noqa: ANN001 - signal handler signature
        nonlocal stop_called
        if stop_called:
            return
        stop_called = True
        log(f"received signal {signum}, stopping")
        raise SystemExit(0)

    signal.signal(signal.SIGTERM, shutdown)
    signal.signal(signal.SIGINT, shutdown)

    log("starting PostgreSQL (pgserver)")
    # cleanup_mode 'stop' (the default) stops the server through atexit once
    # the last handle is gone, so pgdata survives across runs.
    db = pgserver.get_server(PGDATA)

    ensure(db, f"CREATE ROLE {DB_USER} LOGIN PASSWORD '{DB_PASSWORD}'")
    ensure(db, f"CREATE DATABASE {DB_NAME} OWNER {DB_USER}")

    postgres_uri = db.get_uri()
    log(f"PostgreSQL ready on {socket_dir(postgres_uri)}")

    log("starting Redis (redislite)")
    redis = redislite.Redis(str(REDIS_DB))
    redis_url = f"unix://{redis.socket_file}"

    def stop_redis() -> None:
        try:
            redis.shutdown(nosave=True)
        except Exception:  # noqa: BLE001 - best effort on shutdown
            pass

    atexit.register(stop_redis)
    log(f"Redis ready on {redis.socket_file}")

    dsn = database_url(postgres_uri)
    ENV_FILE.write_text(
        f"DATABASE_URL={dsn}\nDATABASE_MIGRATION_URL={dsn}\nREDIS_URL={redis_url}\n"
    )
    log(f"wrote {ENV_FILE.relative_to(REPO_ROOT)}")

    try:
        while True:
            time.sleep(1)
            if not db.get_postmaster_info().is_running():
                log("PostgreSQL exited unexpectedly; stopping stack")
                return 1
    finally:
        ENV_FILE.unlink(missing_ok=True)
        PID_FILE.unlink(missing_ok=True)
        log("stack stopped")


def main() -> int:
    if len(sys.argv) != 2 or sys.argv[1] != "serve":
        print(__doc__.strip(), file=sys.stderr)
        return 2
    return serve()


if __name__ == "__main__":
    sys.exit(main())
