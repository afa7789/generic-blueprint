-- Migration 012 (down): Logs and Observability
DROP TABLE IF EXISTS log_config;
DROP TABLE IF EXISTS app_logs;
DROP TABLE IF EXISTS audit_logs;
