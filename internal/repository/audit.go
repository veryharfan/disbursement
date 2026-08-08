package repository

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"strings"

	"github.com/veryharfan/disbursement/internal/model"
)

type AuditRepository struct {
	db *sql.DB
}

func NewAuditRepository(db *sql.DB) *AuditRepository {
	return &AuditRepository{db: db}
}

const auditColumns = `id, entity_id, action, actor, actor_id, before, after, created_at`

func (r *AuditRepository) Write(ctx context.Context, entry *model.AuditLog) error {
	const query = `
		INSERT INTO audit_logs (entity_id, action, actor, actor_id, before, after, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`

	_, err := r.db.ExecContext(ctx, query,
		entry.EntityID, entry.Action, entry.Actor, entry.ActorID,
		nullableJSON(entry.Before), nullableJSON(entry.After), entry.CreatedAt,
	)
	if err != nil {
		slog.ErrorContext(ctx, "write audit log failed", "error", err)
		return fmt.Errorf("write audit log: %w", err)
	}
	return nil
}

func (r *AuditRepository) List(ctx context.Context, filter model.AuditFilter) ([]model.AuditLog, int64, error) {
	where, args := buildAuditFilter(filter)

	var total int64
	countQuery := `SELECT count(*) FROM audit_logs` + where
	if err := r.db.QueryRowContext(ctx, countQuery, args...).Scan(&total); err != nil {
		slog.ErrorContext(ctx, "count audit logs failed", "error", err)
		return nil, 0, fmt.Errorf("count audit logs: %w", err)
	}
	if total == 0 {
		return []model.AuditLog{}, 0, nil
	}

	listQuery := fmt.Sprintf(`SELECT %s FROM audit_logs%s ORDER BY created_at DESC, id DESC LIMIT $%d OFFSET $%d`,
		auditColumns, where, len(args)+1, len(args)+2)
	args = append(args, filter.Limit, filter.Offset())

	rows, err := r.db.QueryContext(ctx, listQuery, args...)
	if err != nil {
		slog.ErrorContext(ctx, "list audit logs failed", "error", err)
		return nil, 0, fmt.Errorf("list audit logs: %w", err)
	}
	defer rows.Close()

	logs := make([]model.AuditLog, 0, filter.Limit)
	for rows.Next() {
		var entry model.AuditLog
		var before, after []byte
		err := rows.Scan(&entry.ID, &entry.EntityID, &entry.Action, &entry.Actor,
			&entry.ActorID, &before, &after, &entry.CreatedAt)
		if err != nil {
			slog.ErrorContext(ctx, "scan audit log failed", "error", err)
			return nil, 0, fmt.Errorf("scan audit log: %w", err)
		}
		entry.Before = before
		entry.After = after
		logs = append(logs, entry)
	}
	if err := rows.Err(); err != nil {
		slog.ErrorContext(ctx, "iterate audit logs failed", "error", err)
		return nil, 0, fmt.Errorf("iterate audit logs: %w", err)
	}
	return logs, total, nil
}

func buildAuditFilter(filter model.AuditFilter) (string, []any) {
	var conditions []string
	var args []any

	if filter.EntityID != nil {
		args = append(args, *filter.EntityID)
		conditions = append(conditions, fmt.Sprintf("entity_id = $%d", len(args)))
	}
	if filter.Action != "" {
		args = append(args, filter.Action)
		conditions = append(conditions, fmt.Sprintf("action = $%d", len(args)))
	}
	if filter.DateFrom != nil {
		args = append(args, *filter.DateFrom)
		conditions = append(conditions, fmt.Sprintf("created_at >= $%d", len(args)))
	}
	if filter.DateTo != nil {
		args = append(args, *filter.DateTo)
		conditions = append(conditions, fmt.Sprintf("created_at < $%d", len(args)))
	}

	if len(conditions) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(conditions, " AND "), args
}

func nullableJSON(raw []byte) any {
	if len(raw) == 0 {
		return nil
	}
	return []byte(raw)
}
