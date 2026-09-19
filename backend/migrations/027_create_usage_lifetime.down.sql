-- Migration 027 down: drop the durable lifetime ledger.
DROP TABLE IF EXISTS usage_lifetime;
