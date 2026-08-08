package handler

import (
	"github.com/gin-gonic/gin"
	"log/slog"

	"github.com/veryharfan/disbursement/internal/response"
	"github.com/veryharfan/disbursement/internal/service"
)

type Auth struct {
	auth *service.AuthService
}

func NewAuth(auth *service.AuthService) *Auth {
	return &Auth{auth: auth}
}

type loginRequest struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
}

type refreshTokenRequest struct {
	RefreshToken string `json:"refresh_token" binding:"required"`
}

type tokenPairResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
}

func (h *Auth) Login(c *gin.Context) {
	var request loginRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		slog.WarnContext(c.Request.Context(), "invalid request body", "error", err)
		response.Fail(c, validationError(err))
		return
	}

	pair, err := h.auth.Login(c.Request.Context(), request.Username, request.Password)
	if err != nil {
		slog.Log(c.Request.Context(), failureLevel(err), "login failed",
			"username", request.Username, "error", err)
		response.Fail(c, err)
		return
	}

	response.OK(c, toTokenPairResponse(pair))
}

func (h *Auth) Refresh(c *gin.Context) {
	var request refreshTokenRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		slog.WarnContext(c.Request.Context(), "invalid request body", "error", err)
		response.Fail(c, validationError(err))
		return
	}

	pair, err := h.auth.Refresh(c.Request.Context(), request.RefreshToken)
	if err != nil {
		slog.Log(c.Request.Context(), failureLevel(err), "refresh token failed", "error", err)
		response.Fail(c, err)
		return
	}

	response.OK(c, toTokenPairResponse(pair))
}

func (h *Auth) Logout(c *gin.Context) {
	var request refreshTokenRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		slog.WarnContext(c.Request.Context(), "invalid request body", "error", err)
		response.Fail(c, validationError(err))
		return
	}

	if err := h.auth.Logout(c.Request.Context(), request.RefreshToken); err != nil {
		slog.Log(c.Request.Context(), failureLevel(err), "logout failed", "error", err)
		response.Fail(c, err)
		return
	}

	response.OK(c, gin.H{"message": "Logged out"})
}

func toTokenPairResponse(pair *service.TokenPair) tokenPairResponse {
	return tokenPairResponse{
		AccessToken:  pair.AccessToken,
		RefreshToken: pair.RefreshToken,
		TokenType:    "Bearer",
		ExpiresIn:    pair.ExpiresIn,
	}
}
