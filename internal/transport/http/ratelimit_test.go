package httpapi_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/debankole/sbx/internal/domain"
	"github.com/debankole/sbx/internal/limits"
	httpapi "github.com/debankole/sbx/internal/transport/http"
)

func silenceDefaultLogger(t *testing.T) {
	t.Helper()
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
}

type scriptedLimiter struct {
	decisions []limits.Decision
	err       error

	calls atomic.Int64
	keys  []string
	costs []int
	rules []limits.Rule
}

func (s *scriptedLimiter) Allow(_ context.Context, key string, rule limits.Rule, cost int) (limits.Decision, error) {
	idx := int(s.calls.Add(1)) - 1
	s.keys = append(s.keys, key)
	s.costs = append(s.costs, cost)
	s.rules = append(s.rules, rule)
	if s.err != nil {
		return limits.Decision{}, s.err
	}
	if idx < len(s.decisions) {
		return s.decisions[idx], nil
	}
	return limits.Decision{Allowed: true, Limit: 100, Remaining: 99}, nil
}

type stubPlans struct {
	plan domain.Plan
	err  error
}

func (s stubPlans) PlanForProject(context.Context, uuid.UUID) (domain.Plan, error) {
	return s.plan, s.err
}

func limitedDeps(limiter limits.Limiter, plans httpapi.PlanSource) httpapi.Deps {
	deps := memberDeps(stubMembership{member: true, projectID: uuid.New()})
	deps.Sandboxes = &stubSandboxes{listed: nil}
	deps.Projects = &fakeProjectService{}
	deps.Limiter = limiter
	deps.Plans = plans
	deps.RateLimits = httpapi.RateLimitConfig{
		UserRPM: 300, UserBurst: 150, IPRPM: 20, IPBurst: 10,
	}
	return deps
}

func TestRateLimitRejectsWith429AndRetryAfter(t *testing.T) {
	limiter := &scriptedLimiter{decisions: []limits.Decision{
		{Allowed: false, Limit: 150, Remaining: 0, RetryAfter: 2500 * time.Millisecond},
	}}
	router := httpapi.NewRouter(limitedDeps(limiter, stubPlans{plan: domain.Plan{
		ID: "free", RequestsPerMinute: 60, Burst: 30,
	}}))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authed(http.MethodGet, "/v1/projects"))

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", rec.Code)
	}
	// Retry-After must round up: 2.5s reported as 2 would have the client retry
	// into another rejection.
	retry, err := strconv.Atoi(rec.Header().Get("Retry-After"))
	if err != nil {
		t.Fatalf("Retry-After = %q, want an integer", rec.Header().Get("Retry-After"))
	}
	if retry != 3 {
		t.Errorf("Retry-After = %d, want 3 (2.5s rounded up)", retry)
	}
}

func TestRateLimitSetsHeadersOnSuccess(t *testing.T) {
	limiter := &scriptedLimiter{decisions: []limits.Decision{
		{Allowed: true, Limit: 150, Remaining: 120},
	}}
	deps := limitedDeps(limiter, stubPlans{plan: domain.Plan{RequestsPerMinute: 60, Burst: 30}})
	deps.RateLimits.UserRPM = 60
	router := httpapi.NewRouter(deps)

	before := time.Now()
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authed(http.MethodGet, "/v1/projects"))

	if got := rec.Header().Get("X-RateLimit-Limit"); got != "150" {
		t.Errorf("X-RateLimit-Limit = %q, want 150", got)
	}
	if got := rec.Header().Get("X-RateLimit-Remaining"); got != "120" {
		t.Errorf("X-RateLimit-Remaining = %q, want 120", got)
	}

	reset, err := strconv.ParseInt(rec.Header().Get("X-RateLimit-Reset"), 10, 64)
	if err != nil {
		t.Fatalf("X-RateLimit-Reset = %q, want an integer unix timestamp", rec.Header().Get("X-RateLimit-Reset"))
	}
	wantDelta := int64(30)
	if gotDelta := reset - before.Unix(); gotDelta < wantDelta-1 || gotDelta > wantDelta+1 {
		t.Errorf("X-RateLimit-Reset delta = %ds, want ~%ds (30 tokens to refill at 60rpm)", gotDelta, wantDelta)
	}
}

func TestUserBucketIsCheckedBeforeAnyProjectWork(t *testing.T) {
	limiter := &scriptedLimiter{decisions: []limits.Decision{
		{Allowed: false, Limit: 150, RetryAfter: time.Second},
	}}
	router := httpapi.NewRouter(limitedDeps(limiter, stubPlans{plan: domain.Plan{RequestsPerMinute: 60, Burst: 30}}))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authed(http.MethodGet, "/v1/projects/"+uuid.New().String()+"/sandboxes"))

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", rec.Code)
	}
	if got := limiter.calls.Load(); got != 1 {
		t.Errorf("limiter called %d times, want 1: the project stage must be skipped", got)
	}
	if len(limiter.keys) > 0 && limiter.keys[0][:8] != "rl:user:" {
		t.Errorf("first key = %q, want an rl:user: key", limiter.keys[0])
	}
}

func TestProjectBucketUsesThePlanAndRunsAfterMembership(t *testing.T) {
	limiter := &scriptedLimiter{}
	plan := domain.Plan{ID: "pro", RequestsPerMinute: 600, Burst: 300}
	router := httpapi.NewRouter(limitedDeps(limiter, stubPlans{plan: plan}))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authed(http.MethodGet, "/v1/projects/"+uuid.New().String()+"/sandboxes"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
	if got := limiter.calls.Load(); got != 2 {
		t.Fatalf("limiter called %d times, want 2 (user then project)", got)
	}
	if limiter.keys[0][:8] != "rl:user:" {
		t.Errorf("first key = %q, want an rl:user: key", limiter.keys[0])
	}
	if limiter.keys[1][:8] != "rl:proj:" {
		t.Errorf("second key = %q, want an rl:proj: key", limiter.keys[1])
	}
	if limiter.rules[1] != (limits.Rule{Burst: 300, RequestsPerMinute: 600}) {
		t.Errorf("project rule = %+v, want the pro plan's shape", limiter.rules[1])
	}
}

func TestCreateSandboxCostsMoreThanAList(t *testing.T) {
	limiter := &scriptedLimiter{}
	deps := limitedDeps(limiter, stubPlans{plan: domain.Plan{RequestsPerMinute: 60, Burst: 30}})
	deps.Sandboxes = &stubSandboxes{created: domain.Sandbox{ID: uuid.New(), State: domain.SandboxRunning}}
	router := httpapi.NewRouter(deps)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authed(http.MethodPost, "/v1/projects/"+uuid.New().String()+"/sandboxes"))

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201, body = %s", rec.Code, rec.Body.String())
	}
	if len(limiter.costs) != 2 {
		t.Fatalf("limiter called %d times, want 2 (user then project)", len(limiter.costs))
	}
	for i, cost := range limiter.costs {
		if cost != 5 {
			t.Errorf("call %d charged %d tokens, want 5", i, cost)
		}
	}
}

func TestListSandboxesCostsTheDefaultNotTheWeightedAmount(t *testing.T) {
	limiter := &scriptedLimiter{}
	deps := limitedDeps(limiter, stubPlans{plan: domain.Plan{RequestsPerMinute: 60, Burst: 30}})
	router := httpapi.NewRouter(deps)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authed(http.MethodGet, "/v1/projects/"+uuid.New().String()+"/sandboxes"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
	if len(limiter.costs) != 2 {
		t.Fatalf("limiter called %d times, want 2 (user then project)", len(limiter.costs))
	}
	for i, cost := range limiter.costs {
		if cost != limits.DefaultCost {
			t.Errorf("call %d charged %d tokens, want the default cost %d", i, cost, limits.DefaultCost)
		}
	}
}

func TestRateLimitFailsOpenWhenRedisIsDown(t *testing.T) {
	silenceDefaultLogger(t)
	limiter := &scriptedLimiter{err: errors.New("dial tcp: connection refused")}
	router := httpapi.NewRouter(limitedDeps(limiter, stubPlans{plan: domain.Plan{RequestsPerMinute: 60, Burst: 30}}))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authed(http.MethodGet, "/v1/projects"))

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200: the limiter fails open", rec.Code)
	}
}

func TestAuthRoutesAreLimitedByIP(t *testing.T) {
	limiter := &scriptedLimiter{decisions: []limits.Decision{
		{Allowed: false, Limit: 10, RetryAfter: time.Second},
	}}
	deps := limitedDeps(limiter, stubPlans{})
	deps.Flow = &stubFlow{authorizeURL: "http://localhost:4444/oauth2/auth"}
	deps.Provisioner = stubProvisioner{}
	router := httpapi.NewRouter(deps)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/login", nil))

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", rec.Code)
	}
	if len(limiter.keys) == 0 || limiter.keys[0][:6] != "rl:ip:" {
		t.Errorf("key = %v, want an rl:ip: key: /auth has no identity yet", limiter.keys)
	}
}
func TestRateLimitProjectFailsOpenOnNonPositivePlanRule(t *testing.T) {
	silenceDefaultLogger(t)
	limiter := &scriptedLimiter{}
	router := httpapi.NewRouter(limitedDeps(limiter, stubPlans{plan: domain.Plan{
		ID: "broken", RequestsPerMinute: 0, Burst: 0,
	}}))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authed(http.MethodGet, "/v1/projects/"+uuid.New().String()+"/sandboxes"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: a bad plan row must fail open, body = %s", rec.Code, rec.Body.String())
	}
	if got := limiter.calls.Load(); got != 1 {
		t.Errorf("limiter called %d times, want 1 (identity only; the project stage must not call Allow with an invalid rule)", got)
	}
}
