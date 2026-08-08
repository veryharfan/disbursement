package model

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

type IdempotencyRecord struct {
	Key            uuid.UUID
	RequestHash    string
	ResponseStatus *int
	ResponseBody   json.RawMessage
	ExpiresAt      time.Time
}

func (r IdempotencyRecord) HasResponse() bool {
	return r.ResponseStatus != nil && len(r.ResponseBody) > 0
}
