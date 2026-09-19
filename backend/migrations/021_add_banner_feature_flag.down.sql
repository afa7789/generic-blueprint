-- Migration 021 (down): Banner feature flag
DELETE FROM feature_flags WHERE key = 'banners_enabled';
