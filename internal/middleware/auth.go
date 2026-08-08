package middleware

import (
	"log/slog"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/veryharfan/disbursement/internal/apperr"
	"github.com/veryharfan/disbursement/internal/model"
	"github.com/veryharfan/disbursement/internal/reqctx"
	"github.com/veryharfan/disbursement/internal/response"
)

type AccessTokenParser interface {
	ParseAccessToken(raw string) (model.AuthenticatedUser, error)
}

func Authenticate(parser AccessTokenParser) gin.HandlerFunc {
	return func(c *gin.Context) {
		raw, err := bearerToken(c.GetHeader("Authorization"))
		if err != nil {
			slog.WarnContext(c.Request.Context(), "authentication failed, missing bearer token", "error", err)
			response.Fail(c, err)
			return
		}

		user, err := parser.ParseAccessToken(raw)
		if err != nil {
			slog.WarnContext(c.Request.Context(), "authentication failed, access token rejected", "error", err)
			response.Fail(c, err)
			return
		}

		c.Request = c.Request.WithContext(reqctx.WithUser(c.Request.Context(), user))
		c.Next()
	}
}

func RequireRole(allowed ...model.Role) gin.HandlerFunc {
	return func(c *gin.Context) {
		user, ok := reqctx.User(c.Request.Context())
		if !ok {
			slog.ErrorContext(c.Request.Context(), "authorization check ran without an authenticated user")
			response.Fail(c, apperr.Unauthorized("Authentication is required"))
			return
		}

		if !slices.Contains(allowed, user.Role) {
			slog.WarnContext(c.Request.Context(), "authorization denied",
				"role", user.Role, "allowed", allowed)
			response.Fail(c, apperr.Forbidden("Your role is not allowed to perform this action"))
			return
		}

		c.Next()
	}
}

func bearerToken(header string) (string, error) {
	scheme, token, found := strings.Cut(strings.TrimSpace(header), " ")
	if !found || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(token) == "" {
		return "", apperr.Unauthorized("Authorization header must be a Bearer token")
	}
	return strings.TrimSpace(token), nil
}
