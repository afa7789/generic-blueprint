-- Migration 030: reconcile executions a dead process left running (T-13 / FEAT-023).
--
-- Postgres is the source of truth for the job lifecycle: executeJob records a
-- run as 'running' before it starts and closes it when it ends, so a process
-- that dies mid-run leaves that row open. The scheduler's reconciler closes
-- such rows — at boot, and periodically after — instead of leaving them
-- running forever.
--
-- The reconciler pages one job's execution history newest-first, in batches.
-- Migration 010 indexes job_id and started_at separately, but neither alone can
-- order a single job's history without a sort; the composite index below serves
-- the scan directly.
CREATE INDEX IF NOT EXISTS idx_job_executions_job_started
    ON job_executions (job_id, started_at DESC);
