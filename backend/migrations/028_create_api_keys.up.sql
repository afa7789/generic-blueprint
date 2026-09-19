-- Migration 028: API keys for the versioned public API (FEAT-007)
--
-- A key is persisted as its SHA-256 fingerprint (key_hash), never as the raw
-- token: the plaintext is revealed once, in the issuance response, and cannot be
-- recovered from this table. prefix is the non-secret lookup id embedded in the
-- raw token ("bp_<prefix>_<secret>") so authentication reads one indexed row;
-- scopes is the grant set the public API enforces per route. A row is revoked by
-- stamping revoked_at, which keeps the audit trail of who issued what. Instants
-- are TIMESTAMPTZ, as in migrations 025/027, so a value written by the app and a
-- NOW() in the database denote the same instant regardless of session time zone.

CREATE TABLE IF NOT EXISTS api_keys (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name       VARCHAR(120) NOT NULL,
    prefix     VARCHAR(24) NOT NULL UNIQUE,
    key_hash   CHAR(64) NOT NULL UNIQUE,
    scopes     TEXT[] NOT NULL DEFAULT '{}',
    created_by UUID REFERENCES users(id) ON DELETE SET NULL,
    revoked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_api_keys_prefix ON api_keys(prefix);
CREATE INDEX IF NOT EXISTS idx_api_keys_created_by ON api_keys(created_by);
