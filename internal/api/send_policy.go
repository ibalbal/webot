package api

import (
	"errors"
	"net/http"

	"github.com/openilink/openilink-hub/internal/messaging"
)

func sendParseStatus(err error) int {
	var tooLarge *http.MaxBytesError
	if errors.Is(err, messaging.ErrMediaTooLarge) || errors.As(err, &tooLarge) {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusBadRequest
}

func writeSendError(w http.ResponseWriter, err error) {
	if errors.Is(err, messaging.ErrRateLimited) {
		w.Header().Set("Retry-After", "1")
	}
	jsonError(w, err.Error(), sendErrorStatus(err))
}

func sendErrorStatus(err error) int {
	switch {
	case errors.Is(err, messaging.ErrRateLimited):
		return http.StatusTooManyRequests
	case errors.Is(err, messaging.ErrInvalidMessage), errors.Is(err, messaging.ErrRecipientRequired):
		return http.StatusBadRequest
	case errors.Is(err, messaging.ErrMediaTooLarge):
		return http.StatusRequestEntityTooLarge
	case errors.Is(err, messaging.ErrContextRequired):
		return http.StatusConflict
	case errors.Is(err, messaging.ErrNotConnected), errors.Is(err, messaging.ErrSessionExpired):
		return http.StatusServiceUnavailable
	case errors.Is(err, messaging.ErrStore):
		return http.StatusInternalServerError
	default:
		return http.StatusBadGateway
	}
}
