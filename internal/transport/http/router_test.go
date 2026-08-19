package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	httpapi "github.com/debankole/sbx/internal/transport/http"
)

func TestUnmatchedPathUsesTheStandardEnvelope(t *testing.T) {
	router := httpapi.NewRouter(testDeps(fakePinger{}))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/no-such-route", nil))

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Code      string `json:"code"`
		RequestID string `json:"request_id"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode error body: %v (body was %q)", err, rec.Body.String())
	}
	if body.Code != "not_found" {
		t.Errorf("code = %q, want %q", body.Code, "not_found")
	}
	if body.RequestID == "" {
		t.Error("request_id missing from a 404 that should carry the standard envelope")
	}
}

func TestWrongMethodUsesTheStandardEnvelope(t *testing.T) {
	router := httpapi.NewRouter(testDeps(fakePinger{}))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/v1/projects", nil))

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405, body = %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Code      string `json:"code"`
		RequestID string `json:"request_id"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode error body: %v (body was %q)", err, rec.Body.String())
	}
	if body.Code != "method_not_allowed" {
		t.Errorf("code = %q, want %q", body.Code, "method_not_allowed")
	}
	if body.RequestID == "" {
		t.Error("request_id missing from a 405 that should carry the standard envelope")
	}
}

func TestNewRouterPanicsOnMissingRateLimitDeps(t *testing.T) {
	t.Run("nil limiter", func(t *testing.T) {
		deps := testDeps(fakePinger{})
		deps.Limiter = nil
		defer func() {
			if recover() == nil {
				t.Error("NewRouter did not panic with a nil Limiter")
			}
		}()
		httpapi.NewRouter(deps)
	})

	t.Run("nil plans", func(t *testing.T) {
		deps := testDeps(fakePinger{})
		deps.Plans = nil
		defer func() {
			if recover() == nil {
				t.Error("NewRouter did not panic with a nil PlanSource")
			}
		}()
		httpapi.NewRouter(deps)
	})
}
