package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/debankole/sbx/internal/domain"
	"github.com/debankole/sbx/internal/limits"
	httpapi "github.com/debankole/sbx/internal/transport/http"
)

type fakePinger struct {
	pgErr    error
	redisErr error
}

func (f fakePinger) PingPostgres(context.Context) error { return f.pgErr }
func (f fakePinger) PingRedis(context.Context) error    { return f.redisErr }

type noopLimiter struct{}

func (noopLimiter) Allow(context.Context, string, limits.Rule, int) (limits.Decision, error) {
	return limits.Decision{Allowed: true, Limit: 1_000_000, Remaining: 1_000_000}, nil
}

type noopPlanSource struct{}

func (noopPlanSource) PlanForProject(context.Context, uuid.UUID) (domain.Plan, error) {
	return domain.Plan{RequestsPerMinute: 1_000_000, Burst: 1_000_000}, nil
}

func testDeps(pinger httpapi.Pinger) httpapi.Deps {
	return httpapi.Deps{
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Pinger:  pinger,
		Limiter: noopLimiter{},
		Plans:   noopPlanSource{},
		RateLimits: httpapi.RateLimitConfig{
			UserRPM: 1_000_000, UserBurst: 1_000_000,
			IPRPM: 1_000_000, IPBurst: 1_000_000,
		},
	}
}

func TestHealthzIsAlwaysOK(t *testing.T) {
	router := httpapi.NewRouter(testDeps(fakePinger{}))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
	if rec.Header().Get("X-Request-Id") == "" {
		t.Error("X-Request-Id header missing: every response must be correlatable")
	}
}

func TestReadyzFailsWhenPostgresIsGone(t *testing.T) {
	router := httpapi.NewRouter(testDeps(fakePinger{pgErr: errors.New("postgres down")}))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", rec.Code)
	}
}

func TestReadyzStaysReadyWhenRedisIsGone(t *testing.T) {
	router := httpapi.NewRouter(testDeps(fakePinger{redisErr: errors.New("redis down")}))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
	var body map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body["status"] != "ready" {
		t.Errorf("status = %q, want %q", body["status"], "ready")
	}
	if body["redis"] != "degraded" {
		t.Errorf("redis = %q, want %q: the outage must be visible even though the probe passes",
			body["redis"], "degraded")
	}
}

func TestReadyzSucceedsWhenDependenciesAreUp(t *testing.T) {
	router := httpapi.NewRouter(testDeps(fakePinger{}))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
	var body map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body["status"] != "ready" || body["redis"] != "ok" {
		t.Errorf("body = %v, want status=ready redis=ok", body)
	}
}
