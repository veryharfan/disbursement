package reqctx

import (
	"context"

	"github.com/veryharfan/disbursement/internal/model"
)

type contextKey int

const (
	requestIDKey contextKey = iota
	userKey
)

func WithRequestID(ctx context.Context, requestID string) context.Context {
	return context.WithValue(ctx, requestIDKey, requestID)
}

func RequestID(ctx context.Context) string {
	requestID, _ := ctx.Value(requestIDKey).(string)
	return requestID
}

func WithUser(ctx context.Context, user model.AuthenticatedUser) context.Context {
	return context.WithValue(ctx, userKey, user)
}

func User(ctx context.Context) (model.AuthenticatedUser, bool) {
	user, ok := ctx.Value(userKey).(model.AuthenticatedUser)
	return user, ok
}

func Username(ctx context.Context) string {
	user, ok := User(ctx)
	if !ok {
		return ""
	}
	return user.Username
}
