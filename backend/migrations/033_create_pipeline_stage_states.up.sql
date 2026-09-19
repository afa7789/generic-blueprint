-- Migration 033: durable per-stage pipeline state (T-14 / FEAT-024).
--
-- One row per stage outcome, addressed by the stage's cache key: the
-- fingerprint of the stage's definition version and its input. The key is the
-- identity, so two runs that reach the same stage with the same input and the
-- same definition version share one row — which is what makes a rerun reuse
-- completed stages and a restarted process resume from the last completed one
-- instead of redoing work.
--
-- Upserting on the key is the idempotent transition: recording the same outcome
-- twice leaves one row. A 'failed' row is never reused; the next run executes
-- that stage again and overwrites it.

CREATE TABLE IF NOT EXISTS pipeline_stage_states (
    cache_key  CHAR(64)     PRIMARY KEY,
    stage      VARCHAR(120) NOT NULL,
    status     VARCHAR(20)  NOT NULL CHECK (status IN ('done', 'failed')),
    output     BYTEA,
    error      TEXT         NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);
