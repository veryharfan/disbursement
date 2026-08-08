package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/google/uuid"

	"github.com/veryharfan/disbursement/internal/model"
)

type DisbursementRepository struct {
	db *sql.DB
}

func NewDisbursementRepository(db *sql.DB) *DisbursementRepository {
	return &DisbursementRepository{db: db}
}

const disbursementColumns = `id, recipient_name, account_number, bank_code, amount, admin_fee,
	note, admin_note, status, created_by, approved_by, created_at, updated_at, deleted_at`

// sort_by and sort_order are SQL identifiers, so they can never be bind
// parameters. Whitelisting here, at the only place that builds the statement,
// is what keeps them out of reach of injection.
var sortableColumns = map[string]string{
	"created_at": "created_at",
	"amount":     "amount",
}

func sortColumn(name string) string {
	if column, ok := sortableColumns[name]; ok {
		return column
	}
	return "created_at"
}

func sortDirection(order string) string {
	if strings.EqualFold(order, "asc") {
		return "ASC"
	}
	return "DESC"
}

func (r *DisbursementRepository) Create(ctx context.Context, q Queryer, d *model.Disbursement) error {
	const query = `
		INSERT INTO disbursements (recipient_name, account_number, bank_code, amount, admin_fee, note, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, status, created_at, updated_at`

	err := q.QueryRowContext(ctx, query,
		d.RecipientName, d.AccountNumber, d.BankCode, d.Amount, d.AdminFee, d.Note, d.CreatedBy,
	).Scan(&d.ID, &d.Status, &d.CreatedAt, &d.UpdatedAt)
	if err != nil {
		slog.ErrorContext(ctx, "create disbursement failed", "error", err)
		return fmt.Errorf("create disbursement: %w", err)
	}
	return nil
}

func (r *DisbursementRepository) FindByID(ctx context.Context, id uuid.UUID) (*model.Disbursement, error) {
	query := `SELECT ` + disbursementColumns + ` FROM disbursements WHERE id = $1 AND deleted_at IS NULL`

	d, err := scanDisbursement(r.db.QueryRowContext(ctx, query, id))
	if err != nil && !errors.Is(err, ErrNotFound) {
		slog.ErrorContext(ctx, "find disbursement failed", "error", err)
	}
	return d, err
}

func (r *DisbursementRepository) LockByID(ctx context.Context, q Queryer, id uuid.UUID) (*model.Disbursement, error) {
	query := `SELECT ` + disbursementColumns + ` FROM disbursements WHERE id = $1 FOR UPDATE`

	d, err := scanDisbursement(q.QueryRowContext(ctx, query, id))
	if err != nil && !errors.Is(err, ErrNotFound) {
		slog.ErrorContext(ctx, "lock disbursement failed", "error", err)
	}
	return d, err
}

func (r *DisbursementRepository) UpdateStatus(
	ctx context.Context,
	q Queryer,
	id uuid.UUID,
	status model.DisbursementStatus,
	adminNote *string,
	approvedBy uuid.UUID,
) (*model.Disbursement, error) {
	query := `
		UPDATE disbursements
		SET status = $1, admin_note = COALESCE($2, admin_note), approved_by = $3, updated_at = now()
		WHERE id = $4 AND status = 'PENDING' AND deleted_at IS NULL
		RETURNING ` + disbursementColumns

	d, err := scanDisbursement(q.QueryRowContext(ctx, query, status, adminNote, approvedBy, id))
	if err != nil && !errors.Is(err, ErrNotFound) {
		slog.ErrorContext(ctx, "update disbursement status failed", "error", err)
	}
	return d, err
}

func (r *DisbursementRepository) SoftDelete(ctx context.Context, q Queryer, id uuid.UUID) (*model.Disbursement, error) {
	query := `
		UPDATE disbursements
		SET deleted_at = now(), updated_at = now()
		WHERE id = $1 AND status = 'PENDING' AND deleted_at IS NULL
		RETURNING ` + disbursementColumns

	d, err := scanDisbursement(q.QueryRowContext(ctx, query, id))
	if err != nil && !errors.Is(err, ErrNotFound) {
		slog.ErrorContext(ctx, "soft delete disbursement failed", "error", err)
	}
	return d, err
}

func (r *DisbursementRepository) List(ctx context.Context, filter model.DisbursementFilter) ([]model.Disbursement, int64, error) {
	where, args := buildDisbursementFilter(filter)

	var total int64
	countQuery := `SELECT count(*) FROM disbursements WHERE ` + where
	if err := r.db.QueryRowContext(ctx, countQuery, args...).Scan(&total); err != nil {
		slog.ErrorContext(ctx, "count disbursements failed", "error", err)
		return nil, 0, fmt.Errorf("count disbursements: %w", err)
	}
	if total == 0 {
		return []model.Disbursement{}, 0, nil
	}

	direction := sortDirection(filter.SortOrder)
	listQuery := fmt.Sprintf(
		`SELECT %s FROM disbursements WHERE %s ORDER BY %s %s, id %s LIMIT $%d OFFSET $%d`,
		disbursementColumns, where,
		sortColumn(filter.SortBy), direction, direction,
		len(args)+1, len(args)+2,
	)
	args = append(args, filter.Limit, filter.Offset())

	rows, err := r.db.QueryContext(ctx, listQuery, args...)
	if err != nil {
		slog.ErrorContext(ctx, "list disbursements failed", "error", err)
		return nil, 0, fmt.Errorf("list disbursements: %w", err)
	}
	defer rows.Close()

	disbursements := make([]model.Disbursement, 0, filter.Limit)
	for rows.Next() {
		var d model.Disbursement
		if err := scanDisbursementInto(rows, &d); err != nil {
			slog.ErrorContext(ctx, "scan disbursement failed", "error", err)
			return nil, 0, fmt.Errorf("scan disbursement: %w", err)
		}
		disbursements = append(disbursements, d)
	}
	if err := rows.Err(); err != nil {
		slog.ErrorContext(ctx, "iterate disbursements failed", "error", err)
		return nil, 0, fmt.Errorf("iterate disbursements: %w", err)
	}
	return disbursements, total, nil
}

func buildDisbursementFilter(filter model.DisbursementFilter) (string, []any) {
	conditions := []string{"deleted_at IS NULL"}
	var args []any

	if filter.Search != "" {
		args = append(args, "%"+filter.Search+"%")
		conditions = append(conditions, fmt.Sprintf("recipient_name ILIKE $%d", len(args)))
	}
	if filter.Status != "" {
		args = append(args, filter.Status)
		conditions = append(conditions, fmt.Sprintf("status = $%d", len(args)))
	}
	if filter.DateFrom != nil {
		args = append(args, *filter.DateFrom)
		conditions = append(conditions, fmt.Sprintf("created_at >= $%d", len(args)))
	}
	if filter.DateTo != nil {
		args = append(args, *filter.DateTo)
		conditions = append(conditions, fmt.Sprintf("created_at < $%d", len(args)))
	}

	return strings.Join(conditions, " AND "), args
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanDisbursement(row rowScanner) (*model.Disbursement, error) {
	var d model.Disbursement
	err := scanDisbursementInto(row, &d)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan disbursement: %w", err)
	}
	return &d, nil
}

func scanDisbursementInto(row rowScanner, d *model.Disbursement) error {
	return row.Scan(
		&d.ID, &d.RecipientName, &d.AccountNumber, &d.BankCode, &d.Amount, &d.AdminFee,
		&d.Note, &d.AdminNote, &d.Status, &d.CreatedBy, &d.ApprovedBy,
		&d.CreatedAt, &d.UpdatedAt, &d.DeletedAt,
	)
}
