package kit

import (
	"errors"
	"net/http"
)

// ErrorDetail attaches strongly-typed structured context to an AppError.
type ErrorDetail struct {
	Location string
	Message  string
	Value    string
}

// AppError is a structured domain/API error mapped cleanly to HTTP & Huma Problem Details.
type AppError struct {
	Status     int
	Code       string
	Message    string
	Field      string
	RetryAfter int
	Details    []ErrorDetail
}

func (e *AppError) Error() string {
	if e == nil {
		return ""
	}
	if e.Field != "" {
		return e.Code + " (" + e.Field + "): " + e.Message
	}
	return e.Code + ": " + e.Message
}

func AsAppError(err error) (*AppError, bool) {
	var ae *AppError
	if errors.As(err, &ae) {
		return ae, true
	}
	return nil, false
}

func BadRequest(code, msg string, field ...string) *AppError {
	f := ""
	if len(field) > 0 {
		f = field[0]
	}
	return &AppError{Status: http.StatusBadRequest, Code: code, Message: msg, Field: f}
}

func Unauthorized(code, msg string) *AppError {
	return &AppError{Status: http.StatusUnauthorized, Code: code, Message: msg}
}

func Forbidden(code, msg string) *AppError {
	return &AppError{Status: http.StatusForbidden, Code: code, Message: msg}
}

func NotFound(msg string) *AppError {
	return &AppError{Status: http.StatusNotFound, Code: "not_found", Message: msg}
}

func Conflict(code, msg string) *AppError {
	return &AppError{Status: http.StatusConflict, Code: code, Message: msg}
}

func TooManyRequests(code, msg string, retryAfter int) *AppError {
	return &AppError{Status: http.StatusTooManyRequests, Code: code, Message: msg, RetryAfter: retryAfter}
}

func ServiceUnavailable(code, msg string, retryAfter int) *AppError {
	return &AppError{Status: http.StatusServiceUnavailable, Code: code, Message: msg, RetryAfter: retryAfter}
}

func BadGateway(code, msg string) *AppError {
	return &AppError{Status: http.StatusBadGateway, Code: code, Message: msg}
}
