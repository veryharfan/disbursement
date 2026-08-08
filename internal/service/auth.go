package service

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/veryharfan/disbursement/internal/apperr"
	"github.com/veryharfan/disbursement/internal/model"
	"github.com/veryharfan/disbursement/internal/repository"
)

type TokenPair struct {
	AccessToken  string
	RefreshToken string
	ExpiresIn    int
}

type AuthService struct {
	transactions *repository.TxManager
	users        *repository.UserRepository
	tokens       *repository.RefreshTokenRepository
	issuer       *TokenIssuer
}

func NewAuthService(
	transactions *repository.TxManager,
	users *repository.UserRepository,
	tokens *repository.RefreshTokenRepository,
	issuer *TokenIssuer,
) *AuthService {
	return &AuthService{transactions: transactions, users: users, tokens: tokens, issuer: issuer}
}

func (s *AuthService) Login(ctx context.Context, username, password string) (*TokenPair, error) {
	user, err := s.users.FindByUsername(ctx, username)
	if errors.Is(err, repository.ErrNotFound) {
		slog.WarnContext(ctx, "login failed, unknown username", "username", username)
		return nil, apperr.InvalidCredentials()
	}
	if err != nil {
		slog.ErrorContext(ctx, "login user lookup failed", "username", username, "error", err)
		return nil, apperr.Internal(err)
	}

	if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)) != nil {
		slog.WarnContext(ctx, "login failed, password mismatch", "user_id", user.ID)
		return nil, apperr.InvalidCredentials()
	}

	slog.InfoContext(ctx, "user logged in", "user_id", user.ID, "role", user.Role)
	return s.issueTokenPair(ctx, s.transactions.Conn(), authenticatedUser(user), uuid.New(), time.Now())
}

// rejected travels out through a variable rather than the closure's error so the
// transaction still commits: reuse detection must persist its family revocation
// even though the caller receives a 401.
func (s *AuthService) Refresh(ctx context.Context, rawRefreshToken string) (*TokenPair, error) {
	var pair *TokenPair
	var rejected error

	err := s.transactions.WithTx(ctx, func(q repository.Queryer) error {
		stored, err := s.tokens.LockByHash(ctx, q, HashRefreshToken(rawRefreshToken))
		if errors.Is(err, repository.ErrNotFound) {
			slog.WarnContext(ctx, "refresh rejected, token not found")
			rejected = apperr.InvalidToken("Refresh token is invalid")
			return nil
		}
		if err != nil {
			slog.ErrorContext(ctx, "lock refresh token failed", "error", err)
			return err
		}

		if stored.IsRevoked() {
			slog.WarnContext(ctx, "refresh token reuse detected, revoking family",
				"user_id", stored.UserID,
				"family_id", stored.FamilyID,
			)
			rejected = apperr.InvalidToken("Refresh token has already been used")
			if err := s.tokens.RevokeFamily(ctx, q, stored.FamilyID); err != nil {
				slog.ErrorContext(ctx, "revoke refresh token family failed",
					"user_id", stored.UserID, "family_id", stored.FamilyID, "error", err)
				return err
			}
			return nil
		}

		now := time.Now()
		if stored.IsExpired(now) {
			slog.WarnContext(ctx, "refresh rejected, token expired",
				"user_id", stored.UserID, "expired_at", stored.ExpiresAt)
			rejected = apperr.InvalidToken("Refresh token has expired")
			return nil
		}

		user, err := s.users.FindByID(ctx, stored.UserID)
		if err != nil {
			slog.ErrorContext(ctx, "refresh user lookup failed", "user_id", stored.UserID, "error", err)
			return err
		}
		if err := s.tokens.Revoke(ctx, q, stored.ID); err != nil {
			slog.ErrorContext(ctx, "revoke rotated refresh token failed",
				"user_id", stored.UserID, "token_id", stored.ID, "error", err)
			return err
		}

		slog.InfoContext(ctx, "refresh token rotated", "user_id", user.ID, "family_id", stored.FamilyID)
		pair, err = s.issueTokenPair(ctx, q, authenticatedUser(user), stored.FamilyID, now)
		return err
	})
	if err != nil {
		return nil, apperr.Internal(err)
	}
	if rejected != nil {
		return nil, rejected
	}
	return pair, nil
}

func (s *AuthService) Logout(ctx context.Context, rawRefreshToken string) error {
	if err := s.tokens.RevokeByHash(ctx, s.transactions.Conn(), HashRefreshToken(rawRefreshToken)); err != nil {
		slog.ErrorContext(ctx, "logout refresh token revoke failed", "error", err)
		return apperr.Internal(err)
	}
	return nil
}

func (s *AuthService) issueTokenPair(
	ctx context.Context,
	q repository.Queryer,
	user model.AuthenticatedUser,
	familyID uuid.UUID,
	now time.Time,
) (*TokenPair, error) {
	accessToken, err := s.issuer.IssueAccessToken(ctx, user, now)
	if err != nil {
		slog.ErrorContext(ctx, "issue access token failed", "user_id", user.ID, "error", err)
		return nil, apperr.Internal(err)
	}

	rawRefreshToken, err := GenerateRefreshToken(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "issue refresh token failed", "user_id", user.ID, "error", err)
		return nil, apperr.Internal(err)
	}

	refreshToken := &model.RefreshToken{
		UserID:    user.ID,
		TokenHash: HashRefreshToken(rawRefreshToken),
		FamilyID:  familyID,
		ExpiresAt: s.issuer.RefreshTokenExpiry(now),
	}
	if err := s.tokens.Create(ctx, q, refreshToken); err != nil {
		slog.ErrorContext(ctx, "persist refresh token failed",
			"user_id", user.ID, "family_id", familyID, "error", err)
		return nil, apperr.Internal(err)
	}

	return &TokenPair{
		AccessToken:  accessToken,
		RefreshToken: rawRefreshToken,
		ExpiresIn:    int(s.issuer.AccessTokenTTL().Seconds()),
	}, nil
}

func authenticatedUser(user *model.User) model.AuthenticatedUser {
	return model.AuthenticatedUser{ID: user.ID, Username: user.Username, Role: user.Role}
}
