package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/veryharfan/disbursement/internal/apperr"
	"github.com/veryharfan/disbursement/internal/model"
	"github.com/veryharfan/disbursement/internal/repository"
)

// BatchItem carries the parsed input plus, when the handler already rejected it,
// the reason. Input stays populated either way so the request hash covers the
// whole payload the client actually sent.
type BatchItem struct {
	Input     CreateDisbursementInput
	Rejection *apperr.Error
}

type BatchItemError struct {
	Code    string              `json:"code"`
	Message string              `json:"message"`
	Details []apperr.FieldError `json:"details,omitempty"`
}

type BatchItemResult struct {
	Index   int                   `json:"index"`
	Success bool                  `json:"success"`
	Data    *DisbursementResponse `json:"data,omitempty"`
	Error   *BatchItemError       `json:"error,omitempty"`
}

type BatchCreateResult struct {
	Items  []BatchItemResult
	Replay *ReplayedResponse
}

func (s *DisbursementService) CreateBatch(
	ctx context.Context,
	items []BatchItem,
	actor model.AuthenticatedUser,
	idempotencyKey uuid.UUID,
) (*BatchCreateResult, error) {
	if idempotencyKey == uuid.Nil {
		results, created, err := s.insertBatch(ctx, s.transactions.Conn(), items, actor)
		if err != nil {
			slog.ErrorContext(ctx, "create disbursement batch failed", "user_id", actor.ID, "error", err)
			return nil, apperr.Internal(err)
		}
		s.recordBatchCreated(ctx, created, actor)
		return &BatchCreateResult{Items: results}, nil
	}

	requestHash, err := hashBatchRequest(items)
	if err != nil {
		slog.ErrorContext(ctx, "hash batch request body failed", "user_id", actor.ID, "error", err)
		return nil, apperr.Internal(err)
	}

	var result BatchCreateResult
	var created []*model.Disbursement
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
			slog.InfoContext(ctx, "replaying stored idempotent batch response",
				"idempotency_key", idempotencyKey)
			result.Replay = replay
			return nil
		}

		results, inserted, err := s.insertBatch(ctx, q, items, actor)
		if err != nil {
			slog.ErrorContext(ctx, "create disbursement batch failed",
				"idempotency_key", idempotencyKey, "user_id", actor.ID, "error", err)
			return err
		}

		body, err := json.Marshal(results)
		if err != nil {
			slog.ErrorContext(ctx, "marshal idempotent batch response failed",
				"idempotency_key", idempotencyKey, "error", err)
			return fmt.Errorf("marshal idempotent batch response: %w", err)
		}
		if err := s.idempotency.SaveResponse(ctx, q, record.Key, http.StatusOK, body); err != nil {
			slog.ErrorContext(ctx, "save idempotent response failed",
				"idempotency_key", idempotencyKey, "error", err)
			return err
		}

		result.Items = results
		created = inserted
		return nil
	})
	if err != nil {
		return nil, apperr.Internal(err)
	}
	if rejected != nil {
		return nil, rejected
	}

	s.recordBatchCreated(ctx, created, actor)
	return &result, nil
}

func (s *DisbursementService) insertBatch(
	ctx context.Context,
	q repository.Queryer,
	items []BatchItem,
	actor model.AuthenticatedUser,
) ([]BatchItemResult, []*model.Disbursement, error) {
	results := make([]BatchItemResult, 0, len(items))
	created := make([]*model.Disbursement, 0, len(items))

	for index, item := range items {
		if item.Rejection != nil {
			results = append(results, BatchItemResult{
				Index:   index,
				Success: false,
				Error: &BatchItemError{
					Code:    item.Rejection.Code,
					Message: item.Rejection.Message,
					Details: item.Rejection.Details,
				},
			})
			continue
		}

		disbursement, err := s.insert(ctx, q, item.Input, actor)
		if err != nil {
			return nil, nil, err
		}

		response := toDisbursementResponse(disbursement)
		results = append(results, BatchItemResult{Index: index, Success: true, Data: &response})
		created = append(created, disbursement)
	}

	return results, created, nil
}

func (s *DisbursementService) recordBatchCreated(
	ctx context.Context,
	created []*model.Disbursement,
	actor model.AuthenticatedUser,
) {
	for _, disbursement := range created {
		s.recordCreated(ctx, disbursement, actor)
	}
}

func hashBatchRequest(items []BatchItem) (string, error) {
	inputs := make([]CreateDisbursementInput, 0, len(items))
	for _, item := range items {
		inputs = append(inputs, item.Input)
	}
	return hashRequest(any(inputs))
}
