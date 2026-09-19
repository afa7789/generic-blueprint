-- Migration 015 (down): Email Verification
DROP TABLE IF EXISTS security_settings;
DELETE FROM feature_flags WHERE key = 'email_verification_required';
ALTER TABLE users DROP COLUMN IF EXISTS email_verified;
ALTER TABLE users DROP COLUMN IF EXISTS email_verified_at;
