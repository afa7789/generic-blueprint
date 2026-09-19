package llm

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PGStore is the Postgres-backed SessionStore, UsageStore and ConfigStore for
// migration 026. Build it once over the shared pool.
type PGStore struct {
	pool *pgxpool.Pool
}

// NewPGStore builds a store over pool.
func NewPGStore(pool *pgxpool.Pool) *PGStore { return &PGStore{pool: pool} }

var (
	_ SessionStore = (*PGStore)(nil)
	_ UsageStore   = (*PGStore)(nil)
	_ ConfigStore  = (*PGStore)(nil)
)

// CreateSession implements SessionStore.
func (s *PGStore) CreateSession(ctx context.Context, session *Session) error {
	return s.pool.QueryRow(ctx,
		`INSERT INTO llm_sessions (id, user_id, feature, resource_type, resource_id, title, created_at, updated_at)
		 VALUES (COALESCE(NULLIF($1,'')::uuid, gen_random_uuid()), NULLIF($2,'')::uuid, $3, $4, $5, $6, $7, $7)
		 RETURNING id`,
		session.ID, session.UserID, session.Feature, session.ResourceType, session.ResourceID, session.Title, nowOr(session.CreatedAt),
	).Scan(&session.ID)
}

// Session implements SessionStore.
func (s *PGStore) Session(ctx context.Context, id string) (*Session, error) {
	row := s.pool.QueryRow(ctx,
		`SELECT id, COALESCE(user_id::text,''), feature, resource_type, resource_id, title, created_at, updated_at
		 FROM llm_sessions WHERE id = $1`, id)
	out := &Session{}
	if err := row.Scan(&out.ID, &out.UserID, &out.Feature, &out.ResourceType, &out.ResourceID, &out.Title, &out.CreatedAt, &out.UpdatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("llm: session %s not found", id)
		}
		return nil, err
	}
	return out, nil
}

// AppendMessage implements SessionStore.
func (s *PGStore) AppendMessage(ctx context.Context, m *ChatMessage) error {
	return s.pool.QueryRow(ctx,
		`INSERT INTO llm_messages (id, session_id, role, content, created_at)
		 VALUES (COALESCE(NULLIF($1,'')::uuid, gen_random_uuid()), $2, $3, $4, $5)
		 RETURNING id`,
		m.ID, m.SessionID, string(m.Role), m.Content, nowOr(m.CreatedAt),
	).Scan(&m.ID)
}

// Messages implements SessionStore.
func (s *PGStore) Messages(ctx context.Context, sessionID string) ([]ChatMessage, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id, session_id, role, content, created_at FROM llm_messages
		 WHERE session_id = $1 ORDER BY created_at, id`, sessionID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ChatMessage, error) {
		var m ChatMessage
		var role string
		err := row.Scan(&m.ID, &m.SessionID, &role, &m.Content, &m.CreatedAt)
		m.Role = Role(role)
		return m, err
	})
}

// Record implements UsageStore.
func (s *PGStore) Record(ctx context.Context, rec UsageRecord) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO llm_usage (user_id, feature, provider, model, prompt_tokens, completion_tokens, cost_usd, created_at)
		 VALUES (NULLIF($1,'')::uuid, $2, $3, $4, $5, $6, $7, $8)`,
		rec.UserID, rec.Feature, rec.Provider, rec.Model,
		rec.Usage.PromptTokens, rec.Usage.CompletionTokens, rec.CostUSD, nowOr(rec.At),
	)
	return err
}

// Aggregate implements UsageStore.
func (s *PGStore) Aggregate(ctx context.Context, from, to time.Time) ([]UsageAggregate, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT feature, COUNT(*), COALESCE(SUM(prompt_tokens),0), COALESCE(SUM(completion_tokens),0), COALESCE(SUM(cost_usd),0)
		 FROM llm_usage WHERE created_at >= $1 AND created_at < $2
		 GROUP BY feature ORDER BY feature`, from, to)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (UsageAggregate, error) {
		var a UsageAggregate
		var cost float64
		err := row.Scan(&a.Feature, &a.Calls, &a.PromptTokens, &a.CompletionTokens, &cost)
		a.CostUSD = cost
		return a, err
	})
}

// FeatureConfigs implements ConfigStore.
func (s *PGStore) FeatureConfigs(ctx context.Context) (map[string]FeatureConfig, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT feature, provider, model, system_prompt, temperature, max_tokens FROM llm_feature_configs`)
	if err != nil {
		return nil, err
	}
	configs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (FeatureConfig, error) {
		var cfg FeatureConfig
		err := row.Scan(&cfg.Feature, &cfg.Provider, &cfg.Model, &cfg.SystemPrompt, &cfg.Temperature, &cfg.MaxTokens)
		return cfg, err
	})
	if err != nil {
		return nil, err
	}
	out := make(map[string]FeatureConfig, len(configs))
	for _, cfg := range configs {
		out[cfg.Feature] = cfg
	}
	return out, nil
}

// SetFeatureConfig upserts one override, the write behind a panel edit.
func (s *PGStore) SetFeatureConfig(ctx context.Context, cfg FeatureConfig) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO llm_feature_configs (feature, provider, model, system_prompt, temperature, max_tokens, updated_at)
		 VALUES ($1, $2, $3, $4, $5, $6, NOW())
		 ON CONFLICT (feature) DO UPDATE SET provider=$2, model=$3, system_prompt=$4, temperature=$5, max_tokens=$6, updated_at=NOW()`,
		cfg.Feature, cfg.Provider, cfg.Model, cfg.SystemPrompt, cfg.Temperature, cfg.MaxTokens,
	)
	return err
}

func nowOr(t time.Time) time.Time {
	if t.IsZero() {
		return time.Now()
	}
	return t
}
