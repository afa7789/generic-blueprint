-- Migration 026 (down): LLM layer persistence

DROP INDEX IF EXISTS idx_llm_usage_period;
DROP TABLE IF EXISTS llm_usage;

DROP INDEX IF EXISTS idx_llm_messages_session;
DROP TABLE IF EXISTS llm_messages;

DROP INDEX IF EXISTS idx_llm_sessions_user;
DROP TABLE IF EXISTS llm_sessions;

DROP TABLE IF EXISTS llm_feature_configs;
