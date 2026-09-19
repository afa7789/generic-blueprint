package handlers

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afa/blueprint/backend/internal/domain"
)

// PostgresInviteStore is the pgx-backed InviteStore. It lives beside the handler
// that owns the feature because the wave that introduced it owned no path under
// internal/infrastructure; the type is self-contained and can move there
// unchanged.
type PostgresInviteStore struct {
	pool *pgxpool.Pool
}

func NewPostgresInviteStore(pool *pgxpool.Pool) *PostgresInviteStore {
	return &PostgresInviteStore{pool: pool}
}

const inviteColumns = `id,email,role,tier,invited_by,expires_at,used_at,created_at`

// Create stores a pending invite. An address that already holds a live one is
// reported as ErrInvitePending, which the one-pending-invite index enforces —
// the check is not a read-then-write race in the handler.
//
// The index keys on used_at IS NULL, so an invite that ran out of time still
// occupies it while being unredeemable (Redeem refuses an elapsed row). Clearing
// the elapsed row in the same transaction is what makes the index mean one live
// pending invite; without it the address could never be invited again.
func (s *PostgresInviteStore) Create(ctx context.Context, invite *Invite) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx,
		`DELETE FROM invites WHERE email=$1 AND used_at IS NULL AND expires_at <= NOW()`,
		invite.Email,
	); err != nil {
		return err
	}

	err = tx.QueryRow(ctx,
		`INSERT INTO invites (id,email,role,tier,invited_by,expires_at) VALUES ($1,$2,$3,$4,$5,$6) RETURNING created_at`,
		invite.ID, invite.Email, invite.Role, invite.Tier, invite.InvitedBy, invite.ExpiresAt,
	).Scan(&invite.CreatedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ErrInvitePending
		}
		return err
	}
	return tx.Commit(ctx)
}

// Redeem claims the invite and installs its account in one transaction: the
// claiming UPDATE matches only a pending, unexpired row, so a second attempt —
// or a concurrent one — finds nothing and the whole redemption rolls back.
//
// The account is upserted by email: an address that already has an account keeps
// its history and receives the invited role and plan.
func (s *PostgresInviteStore) Redeem(ctx context.Context, inviteID string, redemption InviteRedemption) (*RedeemedInvite, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	invite := Invite{}
	err = tx.QueryRow(ctx,
		`UPDATE invites SET used_at=NOW() WHERE id=$1 AND used_at IS NULL AND expires_at > NOW() RETURNING `+inviteColumns,
		inviteID,
	).Scan(&invite.ID, &invite.Email, &invite.Role, &invite.Tier, &invite.InvitedBy, &invite.ExpiresAt, &invite.UsedAt, &invite.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, s.redeemMiss(ctx, tx, inviteID)
	}
	if err != nil {
		return nil, err
	}

	var userID string
	err = tx.QueryRow(ctx,
		`INSERT INTO users (email,password_hash,name,role,tier,email_verified,email_verified_at)
		 VALUES ($1,$2,$3,$4,$5,true,NOW())
		 ON CONFLICT (email) DO UPDATE SET
		     password_hash=EXCLUDED.password_hash,
		     name=COALESCE(EXCLUDED.name, users.name),
		     role=EXCLUDED.role,
		     tier=EXCLUDED.tier,
		     email_verified=true,
		     updated_at=NOW()
		 RETURNING id`,
		invite.Email, redemption.PasswordHash, redemption.Name, invite.Role, invite.Tier,
	).Scan(&userID)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &RedeemedInvite{Invite: invite, UserID: userID}, nil
}

// redeemMiss explains a claim that matched nothing: an invite that ran out of
// time is reported expired, and one that was already used (or never existed) is
// reported absent — a consumed token must not be told apart from an invented one.
func (s *PostgresInviteStore) redeemMiss(ctx context.Context, tx pgx.Tx, inviteID string) error {
	var expiresAt time.Time
	var used bool
	err := tx.QueryRow(ctx,
		`SELECT expires_at, used_at IS NOT NULL FROM invites WHERE id=$1`, inviteID,
	).Scan(&expiresAt, &used)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	if err != nil {
		return err
	}
	if !used && !expiresAt.After(time.Now()) {
		return domain.ErrExpired
	}
	return domain.ErrNotFound
}
