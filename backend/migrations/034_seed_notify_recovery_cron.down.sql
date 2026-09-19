-- Migration 034 (down): unschedule the notification recovery sweep.

DELETE FROM cron_jobs WHERE name = 'notify-recovery';
