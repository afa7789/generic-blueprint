-- Migration 027: durable lifetime consumption ledger (FEAT-009)
--
-- The per-tier limiter keeps its minute/day/month windows in Redis: those are
-- genuinely ephemeral and a flush only forgets the current window. The lifetime
-- ceiling is different — it must "block for good", so its counter cannot live
-- in a flushable cache. It lives here, one row per user, written by the same
-- atomic UPSERT that consumes the request (middleware.PostgresLifetimeLedger).
--
-- The previous counter was a non-expiring Redis key: a FLUSHDB returned the
-- quota. Nothing durable recorded it, so the ledger legitimately starts empty;
-- the backfill below still creates a zeroed row per existing user so the first
-- increment finds an inserted row rather than paying an insert+conflict on the
-- hot path.

CREATE TABLE IF NOT EXISTS usage_lifetime (
    user_id    UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    count      BIGINT      NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Backfill: one zeroed ledger row per user that exists today. ON CONFLICT
-- keeps the statement idempotent if it ever runs against a populated ledger.
INSERT INTO usage_lifetime (user_id)
SELECT id FROM users
ON CONFLICT (user_id) DO NOTHING;
