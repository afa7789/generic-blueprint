-- Migration 026: LLM layer persistence
--
-- Backs the three stateful parts of the LLM layer (T-25):
--   * llm_feature_configs  - per-feature prompt/model overrides read by the
--                            config manager; a row shadows the code default and
--                            a reload picks it up without a restart.
--   * llm_sessions / llm_messages - persisted, moderated chat sessions, so a
--                            reload recovers the conversation.
--   * llm_usage            - one row per accounted call (tokens + estimated
--                            USD cost), aggregated by feature and period.

CREATE TABLE IF NOT EXISTS llm_feature_configs (
    feature       VARCHAR(120) PRIMARY KEY,
    provider      VARCHAR(60) NOT NULL DEFAULT '',
    model         VARCHAR(120) NOT NULL DEFAULT '',
    system_prompt TEXT NOT NULL DEFAULT '',
    temperature   DOUBLE PRECISION NOT NULL DEFAULT 0,
    max_tokens    INTEGER NOT NULL DEFAULT 0,
    updated_at    TIMESTAMP NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS llm_sessions (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id       UUID REFERENCES users(id) ON DELETE CASCADE,
    feature       VARCHAR(120) NOT NULL,
    resource_type VARCHAR(60) NOT NULL DEFAULT '',
    resource_id   VARCHAR(120) NOT NULL DEFAULT '',
    title         TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMP NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMP NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_llm_sessions_user ON llm_sessions(user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS llm_messages (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    session_id UUID NOT NULL REFERENCES llm_sessions(id) ON DELETE CASCADE,
    role       VARCHAR(20) NOT NULL,
    content    TEXT NOT NULL,
    created_at TIMESTAMP NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_llm_messages_session ON llm_messages(session_id, created_at);

CREATE TABLE IF NOT EXISTS llm_usage (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id           UUID REFERENCES users(id) ON DELETE SET NULL,
    feature           VARCHAR(120) NOT NULL,
    provider          VARCHAR(60) NOT NULL,
    model             VARCHAR(120) NOT NULL,
    prompt_tokens     INTEGER NOT NULL DEFAULT 0,
    completion_tokens INTEGER NOT NULL DEFAULT 0,
    cost_usd          NUMERIC(12, 6) NOT NULL DEFAULT 0,
    created_at        TIMESTAMP NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_llm_usage_period ON llm_usage(created_at, feature);
