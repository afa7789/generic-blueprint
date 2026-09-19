-- Migration 013 (down): Add missing feature flags
DELETE FROM feature_flags WHERE key IN (
    'linktree_enabled',
    'brand_kit_enabled',
    'helper_boxes_enabled',
    'pix_auto_enabled',
    'pix_manual_enabled',
    'email_auto_enabled'
);
