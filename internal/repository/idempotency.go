package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"

	"github.com/veryharfan/disbursement/internal/model"
)

type IdempotencyRepository struct {
	db *sql.DB
}

func NewIdempotencyRepository(db *sql.DB) *IdempotencyRepository {
	return &IdempotencyRepository{db: db}
}

// Claim takes ownership of a key, reclaiming it only if the previous one expired.
// A concurrent duplicate blocks here on the primary key until the holder's
// transaction ends, then falls through to Find.
func (r *IdempotencyRepository) Claim(ctx context.Context, q Queryer, record *model.IdempotencyRecord) (bool, error) {
	const query = `
		INSERT INTO idempotency_keys (idempotency_key, request_hash, expires_at)
		VALUES ($1, $2, $3)
		ON CONFLICT (idempotency_key) DO UPDATE
		SET request_hash = EXCLUDED.request_hash,
			response_status = NULL,
			response_body = NULL,
			created_at = now(),
			expires_at = EXCLUDED.expires_at
		WHERE idempotency_keys.expires_at < now()
		RETURNING idempotency_key`

	var claimed uuid.UUID
	err := q.QueryRowContext(ctx, query, record.Key, record.RequestHash, record.ExpiresAt).Scan(&claimed)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		slog.ErrorContext(ctx, "claim idempotency key failed", "error", err)
		return false, fmt.Errorf("claim idempotency key: %w", err)
	}
	return true, nil
}

func (r *IdempotencyRepository) Find(ctx context.Context, q Queryer, key uuid.UUID) (*model.IdempotencyRecord, error) {
	const query = `
		SELECT idempotency_key, request_hash, response_status, response_body, expires_at
		FROM idempotency_keys
		WHERE idempotency_key = $1 AND expires_at > now()`

	var record model.IdempotencyRecord
	var body []byte
	err := q.QueryRowContext(ctx, query, key).Scan(
		&record.Key, &record.RequestHash, &record.ResponseStatus, &body, &record.ExpiresAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		slog.ErrorContext(ctx, "find idempotency key failed", "error", err)
		return nil, fmt.Errorf("find idempotency key: %w", err)
	}
	record.ResponseBody = json.RawMessage(body)
	return &record, nil
}

func (r *IdempotencyRepository) SaveResponse(
	ctx context.Context,
	q Queryer,
	key uuid.UUID,
	status int,
	body json.RawMessage,
) error {
	const query = `
		UPDATE idempotency_keys
		SET response_status = $1, response_body = $2
		WHERE idempotency_key = $3`

	if _, err := q.ExecContext(ctx, query, status, []byte(body), key); err != nil {
		slog.ErrorContext(ctx, "save idempotency response failed", "error", err)
		return fmt.Errorf("save idempotency response: %w", err)
	}
	return nil
}

func (r *IdempotencyRepository) DeleteExpired(ctx context.Context) (int64, error) {
	const query = `DELETE FROM idempotency_keys WHERE expires_at < now()`

	result, err := r.db.ExecContext(ctx, query)
	if err != nil {
		slog.ErrorContext(ctx, "delete expired idempotency keys failed", "error", err)
		return 0, fmt.Errorf("delete expired idempotency keys: %w", err)
	}
	return result.RowsAffected()
}
