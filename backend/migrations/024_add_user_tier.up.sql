-- Migration 024: per-tier rate limiting
-- Stores the plan each user belongs to, the source the tier limiter reads
-- (see middleware.TierFromLocals / middleware.DefaultTierLimits).

ALTER TABLE users ADD COLUMN IF NOT EXISTS tier VARCHAR(32);

UPDATE users SET tier = 'free' WHERE tier IS NULL;

ALTER TABLE users ALTER COLUMN tier SET DEFAULT 'free';
ALTER TABLE users ALTER COLUMN tier SET NOT NULL;

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_tier_valid;
ALTER TABLE users ADD CONSTRAINT users_tier_valid
    CHECK (tier IN ('free', 'pro', 'enterprise'));

CREATE INDEX IF NOT EXISTS idx_users_tier ON users(tier);
