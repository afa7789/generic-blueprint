-- Migration 031: retention crons (T-16 / FEAT-026).
--
-- The scheduler only runs a job whose handler is registered AND whose
-- cron_jobs row exists. Two retention handlers had no row, so they never ran:
--
--   * storage.gc   - sweeps expired objects from the object-storage staging
--                    namespaces (incoming/, quarantine/). Released objects
--                    under public/ are never swept: nothing counts the rows
--                    that reference them, so age alone cannot prove an object
--                    is an orphan. That refcount debt is documented on the
--                    collector in internal/infrastructure/storage/gc.go.
--   * logs.cleanup - purges application logs older than the declared policy in
--                    log_config.retention_days; cmd/server registers the
--                    handler but no row scheduled it.
--
-- Both run in the low-traffic window after midnight.
INSERT INTO cron_jobs (name, schedule, handler, is_active) VALUES
    ('storage-gc',   '0 3 * * *',  'storage.gc',   true),
    ('logs-cleanup', '30 3 * * *', 'logs.cleanup', true)
ON CONFLICT (name) DO NOTHING;
