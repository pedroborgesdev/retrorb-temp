package domain

import (
	"errors"
	"net/http"
)

type AppError struct {
	Status  int
	Message string
	Err     error
}

func (e *AppError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

func (e *AppError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func NewAppError(status int, message string, err error) *AppError {
	return &AppError{
		Status:  status,
		Message: message,
		Err:     err,
	}
}

func BadRequest(message string) *AppError {
	return NewAppError(http.StatusBadRequest, message, nil)
}

func NotFound(message string) *AppError {
	return NewAppError(http.StatusNotFound, message, nil)
}

func Conflict(message string) *AppError {
	return NewAppError(http.StatusConflict, message, nil)
}

func BadGateway(message string, err error) *AppError {
	return NewAppError(http.StatusBadGateway, message, err)
}

func ServiceUnavailable(message string, err error) *AppError {
	return NewAppError(http.StatusServiceUnavailable, message, err)
}

func GatewayTimeout(message string, err error) *AppError {
	return NewAppError(http.StatusGatewayTimeout, message, err)
}

func StatusFromError(err error, fallback string) (int, string) {
	var appErr *AppError
	if errors.As(err, &appErr) && appErr != nil {
		status := appErr.Status
		if status < 400 || status > 599 {
			status = http.StatusBadGateway
		}
		msg := appErr.Message
		if msg == "" {
			msg = fallback
		}
		return status, msg
	}
	return http.StatusBadGateway, fallback
}
