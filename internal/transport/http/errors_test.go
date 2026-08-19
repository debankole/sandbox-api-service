package httpapi_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/debankole/sbx/internal/domain"
	httpapi "github.com/debankole/sbx/internal/transport/http"
)

func TestStatusForMapsEveryDomainError(t *testing.T) {
	cases := []struct {
		err      error
		wantCode int
		wantKey  string
	}{
		{domain.ErrNotFound, http.StatusNotFound, "not_found"},
		{domain.ErrInvalidArgument, http.StatusBadRequest, "invalid_request"},
		{domain.ErrUnauthenticated, http.StatusUnauthorized, "unauthenticated"},
		{domain.ErrQuotaExceeded, http.StatusConflict, "sandbox_quota_exceeded"},
		{domain.ErrRateLimited, http.StatusTooManyRequests, "rate_limited"},
		{domain.ErrConflict, http.StatusConflict, "conflict"},
		{domain.ErrEmailTaken, http.StatusConflict, "email_taken"},
		{fmt.Errorf("some internal failure"), http.StatusInternalServerError, "internal"},
	}
	for _, tc := range cases {
		// Wrapped errors must map the same way: services always wrap sentinels
		// with context, so errors.Is is the only correct comparison.
		wrapped := fmt.Errorf("while doing the thing: %w", tc.err)
		gotStatus, gotKey := httpapi.StatusFor(wrapped)
		if gotStatus != tc.wantCode || gotKey != tc.wantKey {
			t.Errorf("StatusFor(%v) = %d/%s, want %d/%s",
				tc.err, gotStatus, gotKey, tc.wantCode, tc.wantKey)
		}
	}
}

func TestWriteErrorEmitsEnvelopeWithRequestID(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/projects", nil)
	req = req.WithContext(httpapi.ContextWithRequestID(req.Context(), "req-123"))

	httpapi.WriteError(rec, req, fmt.Errorf("looking up project: %w", domain.ErrNotFound))

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
	var body struct {
		Code      string `json:"code"`
		Message   string `json:"message"`
		RequestID string `json:"request_id"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body.Code != "not_found" {
		t.Errorf("code = %q, want not_found", body.Code)
	}
	if body.RequestID != "req-123" {
		t.Errorf("request_id = %q, want req-123", body.RequestID)
	}
	if body.Message == "" {
		t.Error("message is empty")
	}
}

func TestWriteErrorHidesInternalDetail(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/projects", nil)

	httpapi.WriteError(rec, req, fmt.Errorf("pq: password authentication failed for user \"e2b\""))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	var body struct {
		Message string `json:"message"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	// Leaking the driver error would disclose infrastructure detail; the
	// request_id is how an operator finds the real cause in the logs.
	if body.Message != "internal server error" {
		t.Errorf("message = %q, want a generic message", body.Message)
	}
}

func TestWriteErrorSetsRetryAfterForRateLimits(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/projects", nil)

	httpapi.WriteRateLimited(rec, req, 3)

	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "3" {
		t.Errorf("Retry-After = %q, want 3", got)
	}
}
