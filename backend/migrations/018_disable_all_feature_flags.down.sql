-- Migration 018 (down): All feature flags start disabled by default
-- Restores the column default only. Re-enabling every flag would be a data
-- change with no counterpart in the up migration, so it is left alone.
ALTER TABLE feature_flags ALTER COLUMN enabled SET DEFAULT true;
