package service

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/veryharfan/disbursement/internal/apperr"
	"github.com/veryharfan/disbursement/internal/config"
	"github.com/veryharfan/disbursement/internal/model"
	"github.com/veryharfan/disbursement/internal/repository"
)

type AuditEntry struct {
	EntityID   uuid.UUID
	Action     model.AuditAction
	Actor      model.AuthenticatedUser
	Before     json.RawMessage
	After      json.RawMessage
	OccurredAt time.Time
}

type queuedAuditEntry struct {
	ctx   context.Context
	entry AuditEntry
}

type Auditor struct {
	audits       *repository.AuditRepository
	queue        chan queuedAuditEntry
	stop         chan struct{}
	done         chan struct{}
	writeTimeout time.Duration
}

func NewAuditor(audits *repository.AuditRepository, cfg config.Audit) *Auditor {
	return &Auditor{
		audits:       audits,
		queue:        make(chan queuedAuditEntry, cfg.BufferSize),
		stop:         make(chan struct{}),
		done:         make(chan struct{}),
		writeTimeout: cfg.WriteTimeout,
	}
}

func (a *Auditor) Start() {
	go a.run()
}

// Submit never blocks. context.WithoutCancel keeps request_id and user on the
// context while shedding the cancellation that fires when the handler returns.
func (a *Auditor) Submit(ctx context.Context, entry AuditEntry) {
	select {
	case a.queue <- queuedAuditEntry{ctx: context.WithoutCancel(ctx), entry: entry}:
	default:
		slog.ErrorContext(ctx, "audit queue full, entry dropped",
			"entity_id", entry.EntityID, "action", entry.Action)
	}
}

// Shutdown must run after the HTTP server has stopped, so no Submit can race
// with the drain.
func (a *Auditor) Shutdown(ctx context.Context) error {
	close(a.stop)
	select {
	case <-a.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (a *Auditor) run() {
	defer close(a.done)
	for {
		select {
		case item := <-a.queue:
			a.write(item)
		case <-a.stop:
			a.drain()
			return
		}
	}
}

func (a *Auditor) drain() {
	for {
		select {
		case item := <-a.queue:
			a.write(item)
		default:
			return
		}
	}
}

func (a *Auditor) write(item queuedAuditEntry) {
	ctx, cancel := context.WithTimeout(item.ctx, a.writeTimeout)
	defer cancel()

	entry := item.entry
	err := a.audits.Write(ctx, &model.AuditLog{
		EntityID:  entry.EntityID,
		Action:    entry.Action,
		Actor:     entry.Actor.Username,
		ActorID:   &entry.Actor.ID,
		Before:    entry.Before,
		After:     entry.After,
		CreatedAt: entry.OccurredAt,
	})
	if err != nil {
		slog.ErrorContext(ctx, "audit write failed, disbursement is unaffected",
			"entity_id", entry.EntityID, "action", entry.Action, "error", err)
	}
}

type AuditLogResponse struct {
	ID        uuid.UUID       `json:"id"`
	EntityID  uuid.UUID       `json:"entity_id"`
	Action    string          `json:"action"`
	Actor     string          `json:"actor"`
	ActorID   *uuid.UUID      `json:"actor_id"`
	Before    json.RawMessage `json:"before"`
	After     json.RawMessage `json:"after"`
	CreatedAt time.Time       `json:"created_at"`
}

type AuditLogList struct {
	Items      []AuditLogResponse
	Page       int
	Limit      int
	Total      int64
	TotalPages int
}

type AuditService struct {
	audits *repository.AuditRepository
}

func NewAuditService(audits *repository.AuditRepository) *AuditService {
	return &AuditService{audits: audits}
}

func (s *AuditService) List(ctx context.Context, filter model.AuditFilter) (*AuditLogList, error) {
	effective := normalizeAuditFilter(filter)

	logs, total, err := s.audits.List(ctx, effective)
	if err != nil {
		slog.ErrorContext(ctx, "list audit logs failed",
			"page", effective.Page, "limit", effective.Limit, "error", err)
		return nil, apperr.Internal(err)
	}

	items := make([]AuditLogResponse, 0, len(logs))
	for _, entry := range logs {
		items = append(items, AuditLogResponse{
			ID:        entry.ID,
			EntityID:  entry.EntityID,
			Action:    string(entry.Action),
			Actor:     entry.Actor,
			ActorID:   entry.ActorID,
			Before:    entry.Before,
			After:     entry.After,
			CreatedAt: entry.CreatedAt,
		})
	}

	return &AuditLogList{
		Items:      items,
		Page:       effective.Page,
		Limit:      effective.Limit,
		Total:      total,
		TotalPages: int((total + int64(effective.Limit) - 1) / int64(effective.Limit)),
	}, nil
}

func normalizeAuditFilter(filter model.AuditFilter) model.AuditFilter {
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
