-- Migration 029 (down): Invites with a signed token

DROP INDEX IF EXISTS idx_invites_invited_by;
DROP INDEX IF EXISTS idx_invites_pending_email;
DROP TABLE IF EXISTS invites;
