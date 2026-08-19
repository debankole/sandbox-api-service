package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	httpapi "github.com/debankole/sbx/internal/transport/http"
)

func TestSpecValidatorRejectsSchemaViolation(t *testing.T) {
	validator, err := httpapi.SpecValidator()
	if err != nil {
		t.Fatalf("SpecValidator() error = %v", err)
	}

	r := chi.NewRouter()
	r.Use(httpapi.RequestID)
	r.With(validator).Post("/auth/refresh", func(_ http.ResponseWriter, _ *http.Request) {
		t.Fatal("handler must not be reached: the request violates the spec")
	})

	req := httptest.NewRequest(http.MethodPost, "/auth/refresh", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body = %s", rec.Code, rec.Body.String())
	}

	var body struct {
		Code      string `json:"code"`
		Message   string `json:"message"`
		RequestID string `json:"request_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("response body is not our JSON envelope: %v (body = %s)", err, rec.Body.String())
	}
	if body.Code != "invalid_request" {
		t.Errorf("code = %q, want %q", body.Code, "invalid_request")
	}
	if body.RequestID == "" {
		t.Error("request_id missing from validator error envelope")
	}
}

func TestSpecValidatorAllowsConformingRequest(t *testing.T) {
	validator, err := httpapi.SpecValidator()
	if err != nil {
		t.Fatalf("SpecValidator() error = %v", err)
	}

	r := chi.NewRouter()
	r.Use(httpapi.RequestID)
	reached := false
	r.With(validator).Post("/auth/refresh", func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodPost, "/auth/refresh", strings.NewReader(`{"refresh_token":"abc"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	r.ServeHTTP(rec, req)

	if !reached {
		t.Errorf("handler was not reached; validator body = %s", rec.Body.String())
	}
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func TestSpecValidatorDoesNotAuthenticate(t *testing.T) {
	validator, err := httpapi.SpecValidator()
	if err != nil {
		t.Fatalf("SpecValidator() error = %v", err)
	}

	r := chi.NewRouter()
	r.Use(httpapi.RequestID)
	reached := false
	r.With(validator).Get("/v1/me", func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/v1/me", nil)
	rec := httptest.NewRecorder()

	r.ServeHTTP(rec, req)

	if !reached {
		t.Fatalf("handler was not reached; validator rejected an unauthenticated request itself (status = %d, body = %s)", rec.Code, rec.Body.String())
	}
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func TestSpecValidatorEnforcesUUIDFormatOnPathParameters(t *testing.T) {
	validator, err := httpapi.SpecValidator()
	if err != nil {
		t.Fatalf("SpecValidator() error = %v", err)
	}

	r := chi.NewRouter()
	r.Use(httpapi.RequestID)
	r.With(validator).Get("/v1/projects/{projectId}", func(_ http.ResponseWriter, _ *http.Request) {
		t.Fatal("handler must not be reached: the path parameter is not a uuid")
	})

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/projects/not-a-uuid", nil))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body = %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("response body is not our JSON envelope: %v (body = %s)", err, rec.Body.String())
	}
	if body.Code != "invalid_request" {
		t.Errorf("code = %q, want %q", body.Code, "invalid_request")
	}
}

func TestSpecValidatorAcceptsUUIDv7PathParameters(t *testing.T) {
	validator, err := httpapi.SpecValidator()
	if err != nil {
		t.Fatalf("SpecValidator() error = %v", err)
	}

	id, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("generate uuidv7: %v", err)
	}

	r := chi.NewRouter()
	r.Use(httpapi.RequestID)
	reached := false
	r.With(validator).Get("/v1/projects/{projectId}", func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		w.WriteHeader(http.StatusOK)
	})

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/projects/"+id.String(), nil))

	if !reached {
		t.Fatalf("a UUIDv7 path parameter was rejected (status = %d, body = %s)", rec.Code, rec.Body.String())
	}
}

func TestSpecValidatorEnforcesEmailFormat(t *testing.T) {
	validator, err := httpapi.SpecValidator()
	if err != nil {
		t.Fatalf("SpecValidator() error = %v", err)
	}

	id, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("generate uuidv7: %v", err)
	}

	r := chi.NewRouter()
	r.Use(httpapi.RequestID)
	reached := false
	r.With(validator).Post("/v1/projects/{projectId}/members", func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		w.WriteHeader(http.StatusOK)
	})

	target := "/v1/projects/" + id.String() + "/members"
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(`{"email":"not-an-email"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if reached {
		t.Fatal("handler was reached: a malformed email satisfied the validator")
	}
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400; body = %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, target, strings.NewReader(`{"email":"new@example.com"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if !reached {
		t.Errorf("a valid email was rejected (status = %d, body = %s)", rec.Code, rec.Body.String())
	}
}
