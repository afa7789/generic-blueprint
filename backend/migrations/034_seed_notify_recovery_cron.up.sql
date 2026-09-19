-- Migration 034: schedule the notification recovery sweep (T-22 / FEAT-042).
--
-- The scheduler runs a job only when its handler is registered AND a cron_jobs
-- row exists (see 031). cmd/server registers "notify.recovery" and the worker
-- runs it once at boot, but no row scheduled it: the recurring sweep the handler
-- exists for never ran, so a notification dropped after boot stayed invisible
-- until the next restart.
--
-- The row below is what makes the sweep recur. It only reads the receipts
-- (pkg/notify) — a notification is never re-sent — so a missed delivery reaches
-- the job history rather than staying silent. Twice an hour keeps that history
-- current without competing with the boot sweep.
INSERT INTO cron_jobs (name, schedule, handler, is_active)
VALUES ('notify-recovery', '*/30 * * * *', 'notify.recovery', true)
ON CONFLICT (name) DO NOTHING;
