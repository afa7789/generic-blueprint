-- Migration 025 down: drop the refresh machinery and the reporting views.

DELETE FROM cron_jobs WHERE name = 'materialized-view-refresh';

DROP FUNCTION IF EXISTS refresh_materialized_view(TEXT, INTERVAL);

DROP TABLE IF EXISTS matview_refreshes;

DROP MATERIALIZED VIEW IF EXISTS mv_users_by_tenant;
DROP MATERIALIZED VIEW IF EXISTS mv_orders_daily;
