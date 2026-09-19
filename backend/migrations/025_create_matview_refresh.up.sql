-- Migration 025: Materialized view refresh pipeline (concurrent, scheduled)
--
-- Reporting materialized views and the machinery that makes them safe to
-- refresh from a scheduled job: a ledger that records how fresh each view is,
-- and a function that refreshes one view CONCURRENTLY — readers keep querying
-- the previous snapshot while the new one is built, and a failure leaves that
-- previous snapshot in place.
--
-- Every view carries a unique index, which is what CONCURRENTLY requires.

CREATE MATERIALIZED VIEW IF NOT EXISTS mv_orders_daily AS
SELECT date_trunc('day', created_at) AS day,
       COUNT(*)                      AS orders,
       COALESCE(SUM(total), 0)       AS revenue
FROM orders
WHERE status IN ('paid', 'completed')
GROUP BY 1;

CREATE UNIQUE INDEX IF NOT EXISTS idx_mv_orders_daily_day ON mv_orders_daily(day);

CREATE MATERIALIZED VIEW IF NOT EXISTS mv_users_by_tenant AS
SELECT tenant_id,
       role,
       COUNT(*) AS users
FROM users
GROUP BY 1, 2;

CREATE UNIQUE INDEX IF NOT EXISTS idx_mv_users_by_tenant ON mv_users_by_tenant(tenant_id, role);

-- Refresh ledger: one row per view, rewritten by every refresh. It is both the
-- freshness input (a view refreshed inside the minimum interval is skipped) and
-- the database-side counterpart of the per-view success metric.
CREATE TABLE IF NOT EXISTS matview_refreshes (
    view_name    VARCHAR(128) PRIMARY KEY,
    refreshed_at TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    duration_ms  INTEGER      NOT NULL,
    row_count    BIGINT       NOT NULL DEFAULT 0
);

-- refresh_materialized_view refreshes one view CONCURRENTLY and reports what it
-- did as a verdict instead of raising on the two benign outcomes:
--
--   'refreshed' — the view was rebuilt and the ledger updated;
--   'fresh'     — the ledger says the last refresh is younger than min_interval;
--   'locked'    — another session is already refreshing this view.
--
-- A real failure still raises, and the view keeps its previous contents: the
-- concurrent refresh only swaps the new snapshot in once it completed.
CREATE OR REPLACE FUNCTION refresh_materialized_view(
    target_view  TEXT,
    min_interval INTERVAL DEFAULT '0 seconds'
) RETURNS TEXT
LANGUAGE plpgsql AS $$
DECLARE
    last_refresh TIMESTAMPTZ;
    started_at   TIMESTAMPTZ;
    rows         BIGINT;
BEGIN
    -- The name reaches EXECUTE below, so it is validated against the catalogue
    -- rather than trusted: only a materialized view in the public schema passes.
    IF NOT EXISTS (
        SELECT 1
        FROM pg_class c
        JOIN pg_namespace n ON n.oid = c.relnamespace
        WHERE n.nspname = 'public'
          AND c.relname = target_view
          AND c.relkind = 'm'
    ) THEN
        RAISE EXCEPTION 'refresh_materialized_view: % is not a materialized view in public', target_view;
    END IF;

    SELECT r.refreshed_at INTO last_refresh
    FROM matview_refreshes r
    WHERE r.view_name = target_view;

    IF last_refresh IS NOT NULL
       AND min_interval > INTERVAL '0 seconds'
       AND NOW() - last_refresh < min_interval THEN
        RETURN 'fresh';
    END IF;

    -- Overlap guard: transaction-scoped, so an abandoned session can never keep
    -- a view locked. A second caller gives up instead of queueing a redundant
    -- refresh behind the one in flight.
    IF NOT pg_try_advisory_xact_lock(hashtext('matview:' || target_view)) THEN
        RETURN 'locked';
    END IF;

    started_at := clock_timestamp();
    EXECUTE format('REFRESH MATERIALIZED VIEW CONCURRENTLY %I', target_view);
    EXECUTE format('SELECT COUNT(*) FROM %I', target_view) INTO rows;

    INSERT INTO matview_refreshes (view_name, refreshed_at, duration_ms, row_count)
    VALUES (target_view,
            clock_timestamp(),
            (EXTRACT(EPOCH FROM clock_timestamp() - started_at) * 1000)::INTEGER,
            rows)
    ON CONFLICT (view_name) DO UPDATE
        SET refreshed_at = EXCLUDED.refreshed_at,
            duration_ms  = EXCLUDED.duration_ms,
            row_count    = EXCLUDED.row_count;

    RETURN 'refreshed';
END;
$$;

-- The scheduled trigger itself. The scheduler loads the active rows at boot, so
-- seeding the row is what makes the refresh run without an admin creating it by
-- hand. The executor is the "views.refresh" job handler registered by the
-- server, which calls refresh_materialized_view for every view below.
INSERT INTO cron_jobs (name, schedule, handler, is_active)
VALUES ('materialized-view-refresh', '*/15 * * * *', 'views.refresh', true)
ON CONFLICT (name) DO NOTHING;
