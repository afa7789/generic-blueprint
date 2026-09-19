-- Migration 030 (down): drop the reconciler's scan index.
DROP INDEX IF EXISTS idx_job_executions_job_started;
