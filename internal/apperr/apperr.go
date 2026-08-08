package apperr

import (
	"errors"
	"fmt"
	"net/http"
)

const (
	CodeValidation         = "VALIDATION_ERROR"
	CodeInvalidCredentials = "INVALID_CREDENTIALS"
	CodeInvalidToken       = "INVALID_TOKEN"
	CodeUnauthorized       = "UNAUTHORIZED"
	CodeForbidden          = "FORBIDDEN"
	CodeNotFound           = "NOT_FOUND"
	CodeMethodNotAllowed   = "METHOD_NOT_ALLOWED"
	CodeIdempotencyReused  = "IDEMPOTENCY_KEY_REUSED"
	CodeAlreadyFinalized   = "DISBURSEMENT_ALREADY_FINALIZED"
	CodeNotPending         = "DISBURSEMENT_NOT_PENDING"
	CodeRateLimited        = "RATE_LIMIT_EXCEEDED"
	CodeInternal           = "INTERNAL_ERROR"
)

type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

type Error struct {
	Code       string
	Message    string
	HTTPStatus int
	Details    []FieldError
	cause      error
}

func (e *Error) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Message, e.cause)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *Error) Unwrap() error {
	return e.cause
}

func From(err error) (*Error, bool) {
	return errors.AsType[*Error](err)
}

func Validation(details ...FieldError) *Error {
	return &Error{
		Code:       CodeValidation,
		Message:    "Request validation failed",
		HTTPStatus: http.StatusBadRequest,
		Details:    details,
	}
}

func ValidationMessage(message string) *Error {
	return &Error{
		Code:       CodeValidation,
		Message:    message,
		HTTPStatus: http.StatusBadRequest,
	}
}

func InvalidCredentials() *Error {
	return &Error{
		Code:       CodeInvalidCredentials,
		Message:    "Username or password is incorrect",
		HTTPStatus: http.StatusUnauthorized,
	}
}

func InvalidToken(message string) *Error {
	return &Error{
		Code:       CodeInvalidToken,
		Message:    message,
		HTTPStatus: http.StatusUnauthorized,
	}
}

func Unauthorized(message string) *Error {
	return &Error{
		Code:       CodeUnauthorized,
		Message:    message,
		HTTPStatus: http.StatusUnauthorized,
	}
}

func Forbidden(message string) *Error {
	return &Error{
		Code:       CodeForbidden,
		Message:    message,
		HTTPStatus: http.StatusForbidden,
	}
}

func NotFound(resource string) *Error {
	return &Error{
		Code:       CodeNotFound,
		Message:    resource + " not found",
		HTTPStatus: http.StatusNotFound,
	}
}

func MethodNotAllowed(method string) *Error {
	return &Error{
		Code:       CodeMethodNotAllowed,
		Message:    method + " is not allowed on this endpoint",
		HTTPStatus: http.StatusMethodNotAllowed,
	}
}

func IdempotencyKeyReused() *Error {
	return &Error{
		Code:       CodeIdempotencyReused,
		Message:    "This Idempotency-Key was already used with a different request body",
		HTTPStatus: http.StatusConflict,
	}
}

func AlreadyFinalized(status string) *Error {
	return &Error{
		Code:       CodeAlreadyFinalized,
		Message:    fmt.Sprintf("Disbursement is already %s and can no longer be changed", status),
		HTTPStatus: http.StatusConflict,
	}
}

func NotPending(status string) *Error {
	return &Error{
		Code:       CodeNotPending,
		Message:    fmt.Sprintf("Only PENDING disbursements can be deleted, this one is %s", status),
		HTTPStatus: http.StatusConflict,
	}
}

func RateLimited() *Error {
	return &Error{
		Code:       CodeRateLimited,
		Message:    "Too many requests, please slow down",
		HTTPStatus: http.StatusTooManyRequests,
	}
}

func Internal(cause error) *Error {
	return &Error{
		Code:       CodeInternal,
		Message:    "An unexpected error occurred",
		HTTPStatus: http.StatusInternalServerError,
		cause:      cause,
	}
}
