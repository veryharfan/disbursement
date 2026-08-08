package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"

	"github.com/veryharfan/disbursement/internal/model"
)

type RefreshTokenRepository struct {
	db *sql.DB
}

func NewRefreshTokenRepository(db *sql.DB) *RefreshTokenRepository {
	return &RefreshTokenRepository{db: db}
}

func (r *RefreshTokenRepository) Create(ctx context.Context, q Queryer, token *model.RefreshToken) error {
	const query = `
		INSERT INTO refresh_tokens (user_id, token_hash, family_id, expires_at)
		VALUES ($1, $2, $3, $4)
		RETURNING id, created_at`

	err := q.QueryRowContext(ctx, query,
		token.UserID, token.TokenHash, token.FamilyID, token.ExpiresAt,
	).Scan(&token.ID, &token.CreatedAt)
	if err != nil {
		slog.ErrorContext(ctx, "create refresh token failed", "error", err)
		return fmt.Errorf("create refresh token: %w", err)
	}
	return nil
}

func (r *RefreshTokenRepository) LockByHash(ctx context.Context, q Queryer, tokenHash string) (*model.RefreshToken, error) {
	const query = `
		SELECT id, user_id, token_hash, family_id, expires_at, revoked_at, created_at
		FROM refresh_tokens
		WHERE token_hash = $1
		FOR UPDATE`

	var token model.RefreshToken
	err := q.QueryRowContext(ctx, query, tokenHash).Scan(
		&token.ID, &token.UserID, &token.TokenHash, &token.FamilyID,
		&token.ExpiresAt, &token.RevokedAt, &token.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		slog.ErrorContext(ctx, "lock refresh token failed", "error", err)
		return nil, fmt.Errorf("lock refresh token: %w", err)
	}
	return &token, nil
}

func (r *RefreshTokenRepository) Revoke(ctx context.Context, q Queryer, id uuid.UUID) error {
	const query = `UPDATE refresh_tokens SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL`

	if _, err := q.ExecContext(ctx, query, id); err != nil {
		slog.ErrorContext(ctx, "revoke refresh token failed", "error", err)
		return fmt.Errorf("revoke refresh token: %w", err)
	}
	return nil
}

func (r *RefreshTokenRepository) RevokeFamily(ctx context.Context, q Queryer, familyID uuid.UUID) error {
	const query = `UPDATE refresh_tokens SET revoked_at = now() WHERE family_id = $1 AND revoked_at IS NULL`

	if _, err := q.ExecContext(ctx, query, familyID); err != nil {
		slog.ErrorContext(ctx, "revoke refresh token family failed", "error", err)
		return fmt.Errorf("revoke refresh token family: %w", err)
	}
	return nil
}

func (r *RefreshTokenRepository) RevokeByHash(ctx context.Context, q Queryer, tokenHash string) error {
	const query = `UPDATE refresh_tokens SET revoked_at = now() WHERE token_hash = $1 AND revoked_at IS NULL`

	if _, err := q.ExecContext(ctx, query, tokenHash); err != nil {
		slog.ErrorContext(ctx, "revoke refresh token by hash failed", "error", err)
		return fmt.Errorf("revoke refresh token by hash: %w", err)
	}
	return nil
}

// DeleteExpired removes only tokens past their expiry. Revoked but unexpired
// tokens are kept on purpose: they are what reuse detection reads, and deleting
// one would turn a stolen-token replay into a plain "not found".
func (r *RefreshTokenRepository) DeleteExpired(ctx context.Context) (int64, error) {
	const query = `DELETE FROM refresh_tokens WHERE expires_at < now()`

	result, err := r.db.ExecContext(ctx, query)
	if err != nil {
		slog.ErrorContext(ctx, "delete expired refresh tokens failed", "error", err)
		return 0, fmt.Errorf("delete expired refresh tokens: %w", err)
	}
	return result.RowsAffected()
}
