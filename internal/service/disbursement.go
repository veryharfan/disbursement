package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/veryharfan/disbursement/internal/apperr"
	"github.com/veryharfan/disbursement/internal/model"
	"github.com/veryharfan/disbursement/internal/repository"
)

const (
	defaultPageSize = 20
	maxPageSize     = 100
)

type CreateDisbursementInput struct {
	RecipientName string  `json:"recipient_name"`
	AccountNumber string  `json:"account_number"`
	BankCode      string  `json:"bank_code"`
	Amount        int64   `json:"amount"`
	Note          *string `json:"note"`
}

type DisbursementResponse struct {
	ID            uuid.UUID  `json:"id"`
	RecipientName string     `json:"recipient_name"`
	AccountNumber string     `json:"account_number"`
	BankCode      string     `json:"bank_code"`
	Amount        int64      `json:"amount"`
	AdminFee      int64      `json:"admin_fee"`
	Note          *string    `json:"note"`
	AdminNote     *string    `json:"admin_note"`
	Status        string     `json:"status"`
	CreatedBy     uuid.UUID  `json:"created_by"`
	ApprovedBy    *uuid.UUID `json:"approved_by"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

type ReplayedResponse struct {
	Status int
	Body   json.RawMessage
}

type DisbursementList struct {
	Items      []DisbursementResponse
	Page       int
	Limit      int
	Total      int64
	TotalPages int
}

type CreateDisbursementResult struct {
	Disbursement DisbursementResponse
	Replay       *ReplayedResponse
}

type DisbursementService struct {
	transactions   *repository.TxManager
	disbursements  *repository.DisbursementRepository
	idempotency    *repository.IdempotencyRepository
	auditor        *Auditor
	idempotencyTTL time.Duration
}

func NewDisbursementService(
	transactions *repository.TxManager,
	disbursements *repository.DisbursementRepository,
	idempotency *repository.IdempotencyRepository,
	auditor *Auditor,
	idempotencyTTL time.Duration,
) *DisbursementService {
	return &DisbursementService{
		transactions:   transactions,
		disbursements:  disbursements,
		idempotency:    idempotency,
		auditor:        auditor,
		idempotencyTTL: idempotencyTTL,
	}
}

func (s *DisbursementService) Create(
	ctx context.Context,
	input CreateDisbursementInput,
	actor model.AuthenticatedUser,
	idempotencyKey uuid.UUID,
) (*CreateDisbursementResult, error) {
	if idempotencyKey == uuid.Nil {
		created, err := s.insert(ctx, s.transactions.Conn(), input, actor)
		if err != nil {
			slog.ErrorContext(ctx, "create disbursement failed", "user_id", actor.ID, "error", err)
			return nil, apperr.Internal(err)
		}
		s.recordCreated(ctx, created, actor)
		return &CreateDisbursementResult{Disbursement: toDisbursementResponse(created)}, nil
	}

	requestHash, err := hashRequest(input)
	if err != nil {
		slog.ErrorContext(ctx, "hash request body failed", "user_id", actor.ID, "error", err)
		return nil, apperr.Internal(err)
	}

	var result CreateDisbursementResult
	var created *model.Disbursement
	var rejected error

	err = s.transactions.WithTx(ctx, func(q repository.Queryer) error {
		record := &model.IdempotencyRecord{
			Key:         idempotencyKey,
			RequestHash: requestHash,
			ExpiresAt:   time.Now().Add(s.idempotencyTTL),
		}

		claimed, err := s.idempotency.Claim(ctx, q, record)
		if err != nil {
			slog.ErrorContext(ctx, "claim idempotency key failed",
				"idempotency_key", idempotencyKey, "user_id", actor.ID, "error", err)
			return err
		}
		if !claimed {
			existing, err := s.idempotency.Find(ctx, q, idempotencyKey)
			if err != nil {
				slog.ErrorContext(ctx, "find idempotency key failed",
					"idempotency_key", idempotencyKey, "user_id", actor.ID, "error", err)
				return err
			}
			replay, problem, err := resolveIdempotentReplay(existing, requestHash)
			if err != nil {
				slog.ErrorContext(ctx, "resolve idempotent replay failed",
					"idempotency_key", idempotencyKey, "user_id", actor.ID, "error", err)
				return err
			}
			if problem != nil {
				slog.WarnContext(ctx, "idempotency key reused with a different request body",
					"idempotency_key", idempotencyKey)
				rejected = problem
				return nil
			}
			slog.InfoContext(ctx, "replaying stored idempotent response",
				"idempotency_key", idempotencyKey)
			result.Replay = replay
			return nil
		}

		created, err = s.insert(ctx, q, input, actor)
		if err != nil {
			slog.ErrorContext(ctx, "create disbursement failed",
				"idempotency_key", idempotencyKey, "user_id", actor.ID, "error", err)
			return err
		}

		response := toDisbursementResponse(created)
		body, err := json.Marshal(response)
		if err != nil {
			slog.ErrorContext(ctx, "marshal idempotent response failed",
				"disbursement_id", created.ID, "error", err)
			return fmt.Errorf("marshal idempotent response: %w", err)
		}
		if err := s.idempotency.SaveResponse(ctx, q, record.Key, http.StatusCreated, body); err != nil {
			slog.ErrorContext(ctx, "save idempotent response failed",
				"idempotency_key", idempotencyKey, "disbursement_id", created.ID, "error", err)
			return err
		}

		result.Disbursement = response
		return nil
	})
	if err != nil {
		return nil, apperr.Internal(err)
	}
	if rejected != nil {
		return nil, rejected
	}
	if created != nil {
		s.recordCreated(ctx, created, actor)
	}
	return &result, nil
}

func (s *DisbursementService) insert(
	ctx context.Context,
	q repository.Queryer,
	input CreateDisbursementInput,
	actor model.AuthenticatedUser,
) (*model.Disbursement, error) {
	disbursement := &model.Disbursement{
		RecipientName: input.RecipientName,
		AccountNumber: input.AccountNumber,
		BankCode:      input.BankCode,
		Amount:        input.Amount,
		AdminFee:      model.CalculateAdminFee(input.Amount),
		Note:          input.Note,
		CreatedBy:     actor.ID,
	}
	if err := s.disbursements.Create(ctx, q, disbursement); err != nil {
		return nil, err
	}
	return disbursement, nil
}

func (s *DisbursementService) Get(ctx context.Context, id uuid.UUID) (*DisbursementResponse, error) {
	disbursement, err := s.disbursements.FindByID(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		slog.WarnContext(ctx, "disbursement not found", "disbursement_id", id)
		return nil, apperr.NotFound("Disbursement")
	}
	if err != nil {
		slog.ErrorContext(ctx, "find disbursement failed", "disbursement_id", id, "error", err)
		return nil, apperr.Internal(err)
	}
	response := toDisbursementResponse(disbursement)
	return &response, nil
}

func (s *DisbursementService) List(ctx context.Context, filter model.DisbursementFilter) (*DisbursementList, error) {
	effective := normalizeFilter(filter)

	disbursements, total, err := s.disbursements.List(ctx, effective)
	if err != nil {
		slog.ErrorContext(ctx, "list disbursements failed",
			"page", effective.Page, "limit", effective.Limit, "error", err)
		return nil, apperr.Internal(err)
	}

	items := make([]DisbursementResponse, 0, len(disbursements))
	for i := range disbursements {
		items = append(items, toDisbursementResponse(&disbursements[i]))
	}

	return &DisbursementList{
		Items:      items,
		Page:       effective.Page,
		Limit:      effective.Limit,
		Total:      total,
		TotalPages: int((total + int64(effective.Limit) - 1) / int64(effective.Limit)),
	}, nil
}

func (s *DisbursementService) UpdateStatus(
	ctx context.Context,
	id uuid.UUID,
	status model.DisbursementStatus,
	adminNote *string,
	actor model.AuthenticatedUser,
) (*DisbursementResponse, error) {
	if !status.IsValidTarget() {
		slog.WarnContext(ctx, "status change rejected, unsupported target status",
			"disbursement_id", id, "target_status", status)
		return nil, apperr.ValidationMessage("status must be APPROVED or REJECTED")
	}

	var previous, updated *model.Disbursement
	var rejected error

	err := s.transactions.WithTx(ctx, func(q repository.Queryer) error {
		current, err := s.disbursements.LockByID(ctx, q, id)
		if errors.Is(err, repository.ErrNotFound) {
			slog.WarnContext(ctx, "disbursement not found", "disbursement_id", id)
			rejected = apperr.NotFound("Disbursement")
			return nil
		}
		if err != nil {
			slog.ErrorContext(ctx, "lock disbursement failed", "disbursement_id", id, "error", err)
			return err
		}
		if problem := validateStatusChange(current); problem != nil {
			slog.WarnContext(ctx, "status change rejected",
				"disbursement_id", id, "current_status", current.Status, "reason", problem.Code)
			rejected = problem
			return nil
		}

		previous = current
		updated, err = s.disbursements.UpdateStatus(ctx, q, id, status, adminNote, actor.ID)
		if err != nil {
			slog.ErrorContext(ctx, "update disbursement status failed",
				"disbursement_id", id, "target_status", status, "error", err)
		}
		return err
	})
	if err != nil {
		return nil, apperr.Internal(err)
	}
	if rejected != nil {
		return nil, rejected
	}

	s.recordStatusChange(ctx, previous, updated, actor)

	response := toDisbursementResponse(updated)
	return &response, nil
}

func (s *DisbursementService) Delete(ctx context.Context, id uuid.UUID, actor model.AuthenticatedUser) error {
	var deleted *model.Disbursement
	var rejected error

	err := s.transactions.WithTx(ctx, func(q repository.Queryer) error {
		current, err := s.disbursements.LockByID(ctx, q, id)
		if errors.Is(err, repository.ErrNotFound) {
			slog.WarnContext(ctx, "disbursement not found", "disbursement_id", id)
			rejected = apperr.NotFound("Disbursement")
			return nil
		}
		if err != nil {
			slog.ErrorContext(ctx, "lock disbursement failed", "disbursement_id", id, "error", err)
			return err
		}
		if problem := validateDeletable(current); problem != nil {
			slog.WarnContext(ctx, "delete rejected",
				"disbursement_id", id, "current_status", current.Status, "reason", problem.Code)
			rejected = problem
			return nil
		}

		deleted, err = s.disbursements.SoftDelete(ctx, q, id)
		if err != nil {
			slog.ErrorContext(ctx, "soft delete disbursement failed", "disbursement_id", id, "error", err)
		}
		return err
	})
	if err != nil {
		return apperr.Internal(err)
	}
	if rejected != nil {
		return rejected
	}

	s.recordDeleted(ctx, deleted, actor)
	return nil
}

func normalizeFilter(filter model.DisbursementFilter) model.DisbursementFilter {
	if filter.Page < 1 {
		filter.Page = 1
	}
	if filter.Limit < 1 {
		filter.Limit = defaultPageSize
	}
	if filter.Limit > maxPageSize {
		filter.Limit = maxPageSize
	}
	return filter
}

func hashRequest(payload any) (string, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("hash request body: %w", err)
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), nil
}

func toDisbursementResponse(d *model.Disbursement) DisbursementResponse {
	return DisbursementResponse{
		ID:            d.ID,
		RecipientName: d.RecipientName,
		AccountNumber: d.AccountNumber,
		BankCode:      d.BankCode,
		Amount:        d.Amount,
		AdminFee:      d.AdminFee,
		Note:          d.Note,
		AdminNote:     d.AdminNote,
		Status:        string(d.Status),
		CreatedBy:     d.CreatedBy,
		ApprovedBy:    d.ApprovedBy,
		CreatedAt:     d.CreatedAt,
		UpdatedAt:     d.UpdatedAt,
	}
}

func (s *DisbursementService) recordCreated(ctx context.Context, d *model.Disbursement, actor model.AuthenticatedUser) {
	slog.InfoContext(ctx, "disbursement created",
		"disbursement_id", d.ID, "amount", d.Amount, "admin_fee", d.AdminFee)
	s.auditor.Submit(ctx, AuditEntry{
		EntityID:   d.ID,
		Action:     model.ActionCreated,
		Actor:      actor,
		After:      mustJSON(toDisbursementResponse(d)),
		OccurredAt: d.CreatedAt,
	})
}

func (s *DisbursementService) recordStatusChange(ctx context.Context, previous, updated *model.Disbursement, actor model.AuthenticatedUser) {
	slog.InfoContext(ctx, "disbursement status changed",
		"disbursement_id", updated.ID, "from", previous.Status, "to", updated.Status)

	before := map[string]any{"status": previous.Status}
	after := map[string]any{"status": updated.Status}

	if !equalStrings(previous.AdminNote, updated.AdminNote) {
		before["admin_note"] = previous.AdminNote
		after["admin_note"] = updated.AdminNote
	}

	s.auditor.Submit(ctx, AuditEntry{
		EntityID:   updated.ID,
		Action:     model.ActionStatusChanged,
		Actor:      actor,
		Before:     mustJSON(before),
		After:      mustJSON(after),
		OccurredAt: updated.UpdatedAt,
	})
}

func (s *DisbursementService) recordDeleted(ctx context.Context, d *model.Disbursement, actor model.AuthenticatedUser) {
	slog.InfoContext(ctx, "disbursement soft deleted", "disbursement_id", d.ID)
	s.auditor.Submit(ctx, AuditEntry{
		EntityID:   d.ID,
		Action:     model.ActionDeleted,
		Actor:      actor,
		Before:     mustJSON(map[string]any{"deleted_at": nil}),
		After:      mustJSON(map[string]any{"deleted_at": d.DeletedAt}),
		OccurredAt: *d.DeletedAt,
	})
}

func equalStrings(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func mustJSON(value any) json.RawMessage {
	encoded, err := json.Marshal(value)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return encoded
}

func validateStatusChange(current *model.Disbursement) *apperr.Error {
	if current.DeletedAt != nil {
		return apperr.NotFound("Disbursement")
	}
	if current.Status.IsFinal() {
		return apperr.AlreadyFinalized(string(current.Status))
	}
	return nil
}

func validateDeletable(current *model.Disbursement) *apperr.Error {
	if current.DeletedAt != nil {
		return apperr.NotFound("Disbursement")
	}
	if current.Status.IsFinal() {
		return apperr.NotPending(string(current.Status))
	}
	return nil
}

// resolveIdempotentReplay decides what a repeated Idempotency-Key means:
// a replay, a client bug, or a state that should never have committed.
func resolveIdempotentReplay(existing *model.IdempotencyRecord, requestHash string) (*ReplayedResponse, *apperr.Error, error) {
	if existing.RequestHash != requestHash {
		return nil, apperr.IdempotencyKeyReused(), nil
	}
	if !existing.HasResponse() {
		return nil, nil, errors.New("idempotency key committed without a stored response")
	}
	return &ReplayedResponse{Status: *existing.ResponseStatus, Body: existing.ResponseBody}, nil, nil
}
