-- Migration 024 down: drop the per-tier rate limiting state.

DROP INDEX IF EXISTS idx_users_tier;

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_tier_valid;

ALTER TABLE users DROP COLUMN IF EXISTS tier;
