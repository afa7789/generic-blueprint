-- Migration 029: Invites with a signed token (FEAT-008)
--
-- An invite carries the role/tier the account is granted on redemption and the
-- instant it stops being redeemable. The signed token itself is not stored: it
-- is derived from the row's id at issuance time, so this table holds no secret.
-- used_at makes redemption single-use — the accepting statement claims the row
-- only while used_at IS NULL, so a second attempt finds nothing to claim. The
-- partial unique index allows one pending invite per address: an address holds
-- one row with used_at IS NULL, so expiry alone does not free it — the store's
-- Create clears the elapsed row before inserting its replacement, and the index
-- then means one LIVE pending invite. A redeemed invite carries used_at and
-- leaves the index by itself.
--
-- instants are TIMESTAMPTZ, as in migrations 025/027: expiry is compared against
-- NOW() and to the clock that wrote the row, so the column must carry an instant
-- and not a wall clock. tier mirrors the CHECK migration 024 puts on users.tier;
-- role carries no CHECK because users.role has none — the handler validates it
-- against the vocabulary RequireRole recognises.

CREATE TABLE IF NOT EXISTS invites (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    email      VARCHAR(255) NOT NULL,
    role       VARCHAR(50) NOT NULL DEFAULT 'user',
    tier       VARCHAR(32) NOT NULL DEFAULT 'free',
    invited_by UUID REFERENCES users(id) ON DELETE SET NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    used_at    TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT invites_tier_valid CHECK (tier IN ('free', 'pro', 'enterprise'))
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_invites_pending_email
    ON invites(email) WHERE used_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_invites_invited_by ON invites(invited_by);
