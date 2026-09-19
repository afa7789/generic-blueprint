-- Migration 019 (down): Order receipt URL
ALTER TABLE orders DROP COLUMN IF EXISTS receipt_url;
