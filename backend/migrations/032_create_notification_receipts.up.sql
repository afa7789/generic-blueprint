-- Migration 032: at-most-once notification receipts (T-22 / FEAT-038)
--
-- One row per notification event: the durable deduplication key that makes a
-- notification at-most-once. Claiming the key (INSERT ... ON CONFLICT DO
-- NOTHING) is the transactional boundary of the notification decision; the row
-- commits before the transport is called, so a retry refuses instead of
-- notifying twice and a worker that dies mid-send leaves a pending row behind
-- instead of dropping the event silently.

CREATE TABLE IF NOT EXISTS notification_receipts (
    event_key  VARCHAR(200) PRIMARY KEY,
    topic      VARCHAR(120) NOT NULL DEFAULT '',
    recipient  VARCHAR(320) NOT NULL DEFAULT '',
    subject    VARCHAR(500) NOT NULL DEFAULT '',
    status     VARCHAR(20)  NOT NULL DEFAULT 'pending'
               CHECK (status IN ('pending', 'delivered', 'failed')),
    last_error TEXT         NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

-- Serves the recovery scan for claims whose send outcome was never recorded.
CREATE INDEX IF NOT EXISTS idx_notification_receipts_pending
    ON notification_receipts(status, created_at);
