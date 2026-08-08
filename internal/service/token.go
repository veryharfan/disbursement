package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"log/slog"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/veryharfan/disbursement/internal/apperr"
	"github.com/veryharfan/disbursement/internal/model"
)

const signingMethod = "HS256"

type TokenIssuer struct {
	secret     []byte
	accessTTL  time.Duration
	refreshTTL time.Duration
}

func NewTokenIssuer(secret string, accessTTL, refreshTTL time.Duration) *TokenIssuer {
	return &TokenIssuer{
		secret:     []byte(secret),
		accessTTL:  accessTTL,
		refreshTTL: refreshTTL,
	}
}

type accessClaims struct {
	Username string `json:"username"`
	Role     string `json:"role"`
	jwt.RegisteredClaims
}

func (t *TokenIssuer) IssueAccessToken(ctx context.Context, user model.AuthenticatedUser, now time.Time) (string, error) {
	claims := accessClaims{
		Username: user.Username,
		Role:     string(user.Role),
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   user.ID.String(),
			ID:        uuid.NewString(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(t.accessTTL)),
		},
	}

	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(t.secret)
	if err != nil {
		slog.ErrorContext(ctx, "sign access token failed", "error", err)
		return "", fmt.Errorf("sign access token: %w", err)
	}
	return signed, nil
}

func (t *TokenIssuer) ParseAccessToken(raw string) (model.AuthenticatedUser, error) {
	var claims accessClaims

	_, err := jwt.ParseWithClaims(raw, &claims, func(*jwt.Token) (any, error) {
		return t.secret, nil
	}, jwt.WithValidMethods([]string{signingMethod}))
	if err != nil {
		return model.AuthenticatedUser{}, apperr.InvalidToken("Access token is invalid or expired")
	}

	userID, err := uuid.Parse(claims.Subject)
	if err != nil {
		return model.AuthenticatedUser{}, apperr.InvalidToken("Access token subject is malformed")
	}

	return model.AuthenticatedUser{
		ID:       userID,
		Username: claims.Username,
		Role:     model.Role(claims.Role),
	}, nil
}

func (t *TokenIssuer) AccessTokenTTL() time.Duration {
	return t.accessTTL
}

func (t *TokenIssuer) RefreshTokenExpiry(now time.Time) time.Time {
	return now.Add(t.refreshTTL)
}

func GenerateRefreshToken(ctx context.Context) (string, error) {
	buffer := make([]byte, 32)
	if _, err := rand.Read(buffer); err != nil {
		slog.ErrorContext(ctx, "generate refresh token failed", "error", err)
		return "", fmt.Errorf("generate refresh token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buffer), nil
}

func HashRefreshToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}
