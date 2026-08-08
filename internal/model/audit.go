package model

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

type AuditAction string

const (
	ActionCreated       AuditAction = "created"
	ActionStatusChanged AuditAction = "status_changed"
	ActionDeleted       AuditAction = "deleted"
)

type AuditLog struct {
	ID        uuid.UUID
	EntityID  uuid.UUID
	Action    AuditAction
	Actor     string
	ActorID   *uuid.UUID
	Before    json.RawMessage
	After     json.RawMessage
	CreatedAt time.Time
}

type AuditFilter struct {
	Page     int
	Limit    int
	EntityID *uuid.UUID
	Action   AuditAction
	DateFrom *time.Time
	DateTo   *time.Time
}

func (f AuditFilter) Offset() int {
	return (f.Page - 1) * f.Limit
}
