package handlers

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afa/blueprint/backend/internal/domain"
	"github.com/afa/blueprint/backend/pkg/middleware"
)

// PostgresAPIKeyStore is the pgx-backed APIKeyStore. It lives beside the handler
// that owns the feature because the wave that introduced it owned no path under
// internal/infrastructure; the type is self-contained and can move there
// unchanged.
type PostgresAPIKeyStore struct {
	pool *pgxpool.Pool
}

func NewPostgresAPIKeyStore(pool *pgxpool.Pool) *PostgresAPIKeyStore {
	return &PostgresAPIKeyStore{pool: pool}
}

const apiKeyColumns = `id,name,prefix,scopes,created_by,revoked_at,created_at`

// Create stores a key under its fingerprint. The raw token is not a parameter it
// can store.
func (s *PostgresAPIKeyStore) Create(ctx context.Context, key *APIKey, hash string) error {
	return s.pool.QueryRow(ctx,
		`INSERT INTO api_keys (id,name,prefix,key_hash,scopes,created_by) VALUES ($1,$2,$3,$4,$5,$6) RETURNING created_at`,
		key.ID, key.Name, key.Prefix, hash, key.Scopes, key.CreatedBy,
	).Scan(&key.CreatedAt)
}

// FindByPrefix reads the key identified by prefix together with its stored
// fingerprint, so the caller can compare it against the presented key.
func (s *PostgresAPIKeyStore) FindByPrefix(ctx context.Context, prefix string) (*APIKey, string, error) {
	key := &APIKey{}
	var hash string
	err := s.pool.QueryRow(ctx,
		`SELECT `+apiKeyColumns+`,key_hash FROM api_keys WHERE prefix=$1`, prefix,
	).Scan(&key.ID, &key.Name, &key.Prefix, &key.Scopes, &key.CreatedBy, &key.RevokedAt, &key.CreatedAt, &hash)
	if err != nil {
		return nil, "", err
	}
	return key, hash, nil
}

// List returns every issued key, newest first.
func (s *PostgresAPIKeyStore) List(ctx context.Context) ([]APIKey, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+apiKeyColumns+` FROM api_keys ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	keys := make([]APIKey, 0)
	for rows.Next() {
		var key APIKey
		if err := rows.Scan(&key.ID, &key.Name, &key.Prefix, &key.Scopes, &key.CreatedBy, &key.RevokedAt, &key.CreatedAt); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

// Revoke stamps revoked_at on the key, or reports domain.ErrNotFound when no key
// carries that id. Revoking twice keeps the first timestamp.
func (s *PostgresAPIKeyStore) Revoke(ctx context.Context, id string) (*APIKey, error) {
	key := &APIKey{}
	err := s.pool.QueryRow(ctx,
		`UPDATE api_keys SET revoked_at=COALESCE(revoked_at, NOW()) WHERE id=$1 RETURNING `+apiKeyColumns, id,
	).Scan(&key.ID, &key.Name, &key.Prefix, &key.Scopes, &key.CreatedBy, &key.RevokedAt, &key.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	return key, nil
}

// Authenticate resolves a presented key. A malformed, unknown, revoked or
// non-matching key reports middleware.ErrAPIKeyInvalid — the same answer for
// all of them, so a caller cannot tell a used-up prefix from an invented one.
func (s *PostgresAPIKeyStore) Authenticate(ctx context.Context, rawKey string) (middleware.APIKeyIdentity, error) {
	prefix := apiKeyPrefix(rawKey)
	if prefix == "" {
		return middleware.APIKeyIdentity{}, middleware.ErrAPIKeyInvalid
	}
	key, storedHash, err := s.FindByPrefix(ctx, prefix)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return middleware.APIKeyIdentity{}, middleware.ErrAPIKeyInvalid
		}
		return middleware.APIKeyIdentity{}, err
	}
	if key.Revoked() || !matchesAPIKeyHash(rawKey, storedHash) {
		return middleware.APIKeyIdentity{}, middleware.ErrAPIKeyInvalid
	}
	return middleware.APIKeyIdentity{ID: key.ID, Name: key.Name, Scopes: key.Scopes}, nil
}
