// Package httpapi holds the HTTP transport: router, middleware, handlers, and
// the single place domain errors become status codes.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/debankole/sbx/internal/domain"
	"github.com/debankole/sbx/internal/observability"
)

type requestIDKey struct{}

func ContextWithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

func RequestIDFromContext(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

type errorBody struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

// StatusFor maps a domain error to its HTTP status and stable error code.
// Handlers never choose statuses themselves — this is the only mapping.
func StatusFor(err error) (int, string) {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return http.StatusNotFound, "not_found"
	case errors.Is(err, domain.ErrInvalidArgument):
		return http.StatusBadRequest, "invalid_request"
	case errors.Is(err, domain.ErrUnauthenticated):
		return http.StatusUnauthorized, "unauthenticated"
	case errors.Is(err, domain.ErrQuotaExceeded):
		return http.StatusConflict, "sandbox_quota_exceeded"
	case errors.Is(err, domain.ErrRateLimited):
		return http.StatusTooManyRequests, "rate_limited"
	case errors.Is(err, domain.ErrEmailTaken):
		return http.StatusConflict, "email_taken"
	case errors.Is(err, domain.ErrConflict):
		return http.StatusConflict, "conflict"
	case errors.Is(err, errUnavailable):
		return http.StatusServiceUnavailable, "unavailable"
	default:
		return http.StatusInternalServerError, "internal"
	}
}

// errUnavailable is transport-local: readiness failure is not a domain concept.
var errUnavailable = errors.New("dependency unavailable")

// WriteError renders err in the standard envelope. Internal failures are logged
// with their real cause and reported generically, so infrastructure detail never
// reaches a client while remaining findable by request_id.
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, domain.ErrQuotaExceeded) {
		observability.RecordQuotaRejection()
	}

	status, code := StatusFor(err)

	message := err.Error()
	if status == http.StatusInternalServerError {
		slog.ErrorContext(r.Context(), "request failed",
			"error", err,
			"request_id", RequestIDFromContext(r.Context()),
			"path", r.URL.Path,
		)
		message = "internal server error"
	}

	writeJSON(w, r, status, errorBody{
		Code:      code,
		Message:   message,
		RequestID: RequestIDFromContext(r.Context()),
	})
}

// WriteRateLimited renders a 429 with the retry hint clients need to back off.
func WriteRateLimited(w http.ResponseWriter, r *http.Request, retryAfterSeconds int) {
	if retryAfterSeconds < 1 {
		retryAfterSeconds = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(retryAfterSeconds))
	writeJSON(w, r, http.StatusTooManyRequests, errorBody{
		Code:      "rate_limited",
		Message:   "rate limit exceeded",
		RequestID: RequestIDFromContext(r.Context()),
	})
}

func writeJSON(w http.ResponseWriter, r *http.Request, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		slog.ErrorContext(r.Context(), "write response body", "error", err)
	}
}

// WriteJSON renders a successful payload. Exported for handlers.
func WriteJSON(w http.ResponseWriter, r *http.Request, status int, payload any) {
	writeJSON(w, r, status, payload)
}
