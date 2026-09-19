-- Migration 031 (down): unschedule the retention crons.
DELETE FROM cron_jobs WHERE name IN ('storage-gc', 'logs-cleanup');
