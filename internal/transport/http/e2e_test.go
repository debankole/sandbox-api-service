package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/debankole/sbx/internal/auth"
	"github.com/debankole/sbx/internal/domain"
	"github.com/debankole/sbx/internal/project"
	"github.com/debankole/sbx/internal/sandbox"
	"github.com/debankole/sbx/internal/store/postgres"
	redisstore "github.com/debankole/sbx/internal/store/redis"
	"github.com/debankole/sbx/internal/testsupport"
	httpapi "github.com/debankole/sbx/internal/transport/http"
)

type multiSubjectVerifier map[string]string

func (m multiSubjectVerifier) Verify(_ context.Context, raw string) (auth.Claims, error) {
	subject, ok := m[raw]
	if !ok {
		return auth.Claims{}, domain.ErrUnauthenticated
	}
	return auth.Claims{Subject: subject, Scopes: []string{"openid", "offline"}}, nil
}

type e2eEnv struct {
	router http.Handler
	store  *postgres.Store
}

// newE2E wires the real router against a real Postgres and a real Redis
func newE2E(t *testing.T, tokens map[string]string) e2eEnv {
	t.Helper()
	pool := testsupport.Postgres(t)
	testsupport.TruncateAll(t, pool)
	redisClient := testsupport.Redis(t)

	store := postgres.NewStore(pool)
	projectSvc := project.NewService(store)
	sandboxSvc := sandbox.NewService(store)

	router := httpapi.NewRouter(httpapi.Deps{
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		Pinger:     fakePinger{},
		Verifier:   multiSubjectVerifier(tokens),
		Resolver:   auth.NewResolver(store, time.Second, time.Now),
		Users:      store,
		Projects:   projectSvc,
		Members:    projectSvc,
		Membership: projectSvc,
		Sandboxes:  sandboxSvc,
		Limiter:    redisstore.NewLimiter(redisClient, time.Now),
		Plans:      store,
		RateLimits: httpapi.RateLimitConfig{
			UserRPM: 3000, UserBurst: 1500,
			IPRPM: 1000, IPBurst: 500,
			TrustedProxyHops: 0,
		},
	})
	return e2eEnv{router: router, store: store}
}

func (e e2eEnv) do(t *testing.T, method, target, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(encoded)
	}
	req := httptest.NewRequest(method, target, reader)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return rec
}

func decodeInto(t *testing.T, rec *httptest.ResponseRecorder, target any) {
	t.Helper()
	if err := json.NewDecoder(rec.Body).Decode(target); err != nil {
		t.Fatalf("decode body: %v", err)
	}
}

// TestFullFlow walks the checklist against the assembled service:
// a user creates a project, shares it, the new member operates on it with full
// access, a stranger sees nothing (both before and after the share), and the
// plan's quota is enforced.
func TestFullFlow(t *testing.T) {
	env := newE2E(t, map[string]string{
		"alice-token":    "sub-alice",
		"bob-token":      "sub-bob",
		"stranger-token": "sub-stranger",
	})
	ctx := context.Background()

	alice, err := env.store.UpsertUser(ctx, "sub-alice", "alice@example.com")
	if err != nil {
		t.Fatalf("provision alice: %v", err)
	}
	if _, err := env.store.UpsertUser(ctx, "sub-bob", "bob@example.com"); err != nil {
		t.Fatalf("provision bob: %v", err)
	}
	if _, err := env.store.UpsertUser(ctx, "sub-stranger", "stranger@example.com"); err != nil {
		t.Fatalf("provision stranger: %v", err)
	}

	t.Run("me returns the caller", func(t *testing.T) {
		rec := env.do(t, http.MethodGet, "/v1/me", "alice-token", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var body struct{ ID string }
		decodeInto(t, rec, &body)
		if body.ID != alice.ID.String() {
			t.Errorf("id = %q, want %q", body.ID, alice.ID)
		}
	})

	var projectID string
	t.Run("alice creates a project", func(t *testing.T) {
		rec := env.do(t, http.MethodPost, "/v1/projects", "alice-token",
			map[string]string{"name": "agents"})
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var body struct {
			ID     string `json:"id"`
			PlanID string `json:"plan_id"`
		}
		decodeInto(t, rec, &body)
		projectID = body.ID
		if body.PlanID != "free" {
			t.Errorf("plan_id = %q, want free", body.PlanID)
		}
	})

	projectUUID := uuid.MustParse(projectID)
	var freeQuota int32
	if err := env.store.Pool().QueryRow(ctx,
		`SELECT max_concurrent_sandboxes FROM plans WHERE id = 'free'`).Scan(&freeQuota); err != nil {
		t.Fatalf("read free plan quota: %v", err)
	}
	if freeQuota != 3 {
		t.Fatalf("free plan's max_concurrent_sandboxes = %d, want 3 — the assignment's checklist "+
			"and the quota subtest below both assume exactly 3; update db/migrations/00002_seed_plans.sql "+
			"or this test if that has legitimately changed", freeQuota)
	}
	if _, err := env.store.Pool().Exec(ctx,
		`INSERT INTO plans (id, name, max_concurrent_sandboxes, requests_per_minute, burst)
		 VALUES ('e2e-flow', 'E2E Flow', $1, 6000, 1000) ON CONFLICT (id) DO NOTHING`,
		freeQuota); err != nil {
		t.Fatalf("seed e2e-flow plan: %v", err)
	}
	if _, err := env.store.Pool().Exec(ctx,
		`UPDATE projects SET plan_id = 'e2e-flow' WHERE id = $1`, projectUUID); err != nil {
		t.Fatalf("assign e2e-flow plan: %v", err)
	}

	t.Run("stranger cannot see the project", func(t *testing.T) {
		rec := env.do(t, http.MethodGet, "/v1/projects/"+projectID, "stranger-token", nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 — a 403 would confirm the project exists", rec.Code)
		}
		var body struct{ Code string }
		decodeInto(t, rec, &body)
		if body.Code != "not_found" {
			t.Errorf("code = %q, want not_found", body.Code)
		}
	})

	t.Run("bob is not a member yet", func(t *testing.T) {
		rec := env.do(t, http.MethodGet, "/v1/projects/"+projectID+"/sandboxes", "bob-token", nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", rec.Code)
		}
		var body struct{ Code string }
		decodeInto(t, rec, &body)
		if body.Code != "not_found" {
			t.Errorf("code = %q, want not_found", body.Code)
		}
	})

	t.Run("alice shares the project with bob", func(t *testing.T) {
		rec := env.do(t, http.MethodPost, "/v1/projects/"+projectID+"/members", "alice-token",
			map[string]string{"email": "bob@example.com"})
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}

		rec = env.do(t, http.MethodPost, "/v1/projects/"+projectID+"/members", "alice-token",
			map[string]string{"email": "bob@example.com"})
		if rec.Code != http.StatusOK {
			t.Errorf("repeat add status = %d, want 200", rec.Code)
		}
	})

	t.Run("adding an unknown email is 404", func(t *testing.T) {
		rec := env.do(t, http.MethodPost, "/v1/projects/"+projectID+"/members", "alice-token",
			map[string]string{"email": "ghost@example.com"})
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", rec.Code)
		}
		var body struct{ Code string }
		decodeInto(t, rec, &body)
		if body.Code != "not_found" {
			t.Errorf("code = %q, want not_found", body.Code)
		}
	})

	var bobSandboxID string
	t.Run("after sharing, the project is bob's too", func(t *testing.T) {
		rec := env.do(t, http.MethodPost, "/v1/projects/"+projectID+"/sandboxes", "bob-token",
			map[string]any{"template": "python", "metadata": map[string]string{"run": "1"}})
		if rec.Code != http.StatusCreated {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var body struct {
			ID    string `json:"id"`
			State string `json:"state"`
		}
		decodeInto(t, rec, &body)
		bobSandboxID = body.ID
		if body.State != "running" {
			t.Errorf("state = %q, want running", body.State)
		}
	})

	t.Run("alice sees bob's sandbox in the project listing", func(t *testing.T) {
		rec := env.do(t, http.MethodGet, "/v1/projects/"+projectID+"/sandboxes?state=running", "alice-token", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Data []struct{ ID string } `json:"data"`
		}
		decodeInto(t, rec, &body)
		if len(body.Data) != 1 || body.Data[0].ID != bobSandboxID {
			t.Errorf("listing = %+v, want bob's sandbox %s", body.Data, bobSandboxID)
		}
	})

	t.Run("the free plan quota is enforced", func(t *testing.T) {
		for i := range 2 {
			rec := env.do(t, http.MethodPost, "/v1/projects/"+projectID+"/sandboxes", "alice-token", nil)
			if rec.Code != http.StatusCreated {
				t.Fatalf("create %d: status = %d, body = %s", i, rec.Code, rec.Body.String())
			}
		}

		rec := env.do(t, http.MethodPost, "/v1/projects/"+projectID+"/sandboxes", "alice-token", nil)
		if rec.Code != http.StatusConflict {
			t.Fatalf("status = %d, want 409, body = %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Code      string `json:"code"`
			RequestID string `json:"request_id"`
		}
		decodeInto(t, rec, &body)
		if body.Code != "sandbox_quota_exceeded" {
			t.Errorf("code = %q, want sandbox_quota_exceeded", body.Code)
		}
		if body.RequestID == "" {
			t.Error("request_id is empty: an error must be correlatable to a log line")
		}
	})

	t.Run("any member can stop any sandbox, idempotently", func(t *testing.T) {
		// Alice stops the sandbox Bob created — membership grants full access.
		rec := env.do(t, http.MethodDelete, "/v1/sandboxes/"+bobSandboxID, "alice-token", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var body struct{ State string }
		decodeInto(t, rec, &body)
		if body.State != "stopped" {
			t.Errorf("state = %q, want stopped", body.State)
		}

		rec = env.do(t, http.MethodDelete, "/v1/sandboxes/"+bobSandboxID, "alice-token", nil)
		if rec.Code != http.StatusOK {
			t.Errorf("repeat delete status = %d, want 200 — DELETE is idempotent", rec.Code)
		}
		var repeatBody struct{ State string }
		decodeInto(t, rec, &repeatBody)
		if repeatBody.State != "stopped" {
			t.Errorf("repeat delete state = %q, want stopped", repeatBody.State)
		}
	})

	t.Run("stopping frees a quota slot", func(t *testing.T) {
		rec := env.do(t, http.MethodPost, "/v1/projects/"+projectID+"/sandboxes", "alice-token", nil)
		if rec.Code != http.StatusCreated {
			t.Errorf("status = %d, want 201 after a slot was freed", rec.Code)
		}
	})

	t.Run("stranger cannot stop a sandbox", func(t *testing.T) {
		rec := env.do(t, http.MethodDelete, "/v1/sandboxes/"+bobSandboxID, "stranger-token", nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", rec.Code)
		}
		var body struct{ Code string }
		decodeInto(t, rec, &body)
		if body.Code != "not_found" {
			t.Errorf("code = %q, want not_found", body.Code)
		}
	})

	t.Run("unauthenticated requests are rejected", func(t *testing.T) {
		rec := env.do(t, http.MethodGet, "/v1/projects", "", nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
		var body struct{ Code string }
		decodeInto(t, rec, &body)
		if body.Code != "unauthenticated" {
			t.Errorf("code = %q, want unauthenticated", body.Code)
		}
	})
}

func TestRateLimitReturns429(t *testing.T) {
	env := newE2E(t, map[string]string{"alice-token": "sub-alice"})
	ctx := context.Background()

	alice, err := env.store.UpsertUser(ctx, "sub-alice", "alice@example.com")
	if err != nil {
		t.Fatalf("provision: %v", err)
	}
	proj, err := env.store.CreateProject(ctx, "tight", alice.ID)
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	if _, err := env.store.Pool().Exec(ctx,
		`INSERT INTO plans (id, name, max_concurrent_sandboxes, requests_per_minute, burst)
		 VALUES ('tiny', 'Tiny', 5, 60, 2) ON CONFLICT (id) DO NOTHING`); err != nil {
		t.Fatalf("seed plan: %v", err)
	}
	if _, err := env.store.Pool().Exec(ctx,
		`UPDATE projects SET plan_id = 'tiny' WHERE id = $1`, proj.ID); err != nil {
		t.Fatalf("assign plan: %v", err)
	}

	target := "/v1/projects/" + proj.ID.String() + "/sandboxes"
	var got429 bool
	for range 5 {
		rec := env.do(t, http.MethodGet, target, "alice-token", nil)
		if rec.Code == http.StatusTooManyRequests {
			got429 = true
			if rec.Header().Get("Retry-After") == "" {
				t.Error("Retry-After missing on a 429")
			}
			if rec.Header().Get("X-RateLimit-Limit") == "" {
				t.Error("X-RateLimit-Limit missing")
			}
			var body struct{ Code string }
			decodeInto(t, rec, &body)
			if body.Code != "rate_limited" {
				t.Errorf("code = %q, want rate_limited", body.Code)
			}
			break
		}
	}
	if !got429 {
		t.Fatal("no request was rate limited against a burst of 2: the limiter is not wired into the request path")
	}

	rec := env.do(t, http.MethodGet, "/v1/me", "alice-token", nil)
	if rec.Code != http.StatusOK {
		t.Errorf("GET /v1/me after the project's plan bucket was exhausted: status = %d, want 200 — "+
			"the identity bucket must still have headroom, or the 429 above proved nothing about "+
			"plan-based limiting", rec.Code)
	}
}

func TestSandboxListPaginationFollowsFullPageCursor(t *testing.T) {
	env := newE2E(t, map[string]string{"alice-token": "sub-alice"})
	ctx := context.Background()

	alice, err := env.store.UpsertUser(ctx, "sub-alice", "alice@example.com")
	if err != nil {
		t.Fatalf("provision alice: %v", err)
	}
	proj, err := env.store.CreateProject(ctx, "paged-sandboxes", alice.ID)
	if err != nil {
		t.Fatalf("create project: %v", err)
	}

	want := make(map[string]bool)
	for i := range 3 {
		rec := env.do(t, http.MethodPost, "/v1/projects/"+proj.ID.String()+"/sandboxes", "alice-token", nil)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create %d: status = %d, body = %s", i, rec.Code, rec.Body.String())
		}
		var body struct {
			ID string `json:"id"`
		}
		decodeInto(t, rec, &body)
		want[body.ID] = true
	}

	base := "/v1/projects/" + proj.ID.String() + "/sandboxes?limit=2"
	rec := env.do(t, http.MethodGet, base, "alice-token", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("page 1: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var page1 struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		NextCursor *string `json:"next_cursor"`
	}
	decodeInto(t, rec, &page1)
	if len(page1.Data) != 2 {
		t.Fatalf("page 1 length = %d, want 2", len(page1.Data))
	}
	if page1.NextCursor == nil || *page1.NextCursor == "" {
		t.Fatal("next_cursor is nil on a full page: a client has no way to fetch the remaining row")
	}

	page2Target := base + "&cursor=" + url.QueryEscape(*page1.NextCursor)
	rec = env.do(t, http.MethodGet, page2Target, "alice-token", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("page 2: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var page2 struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		NextCursor *string `json:"next_cursor"`
	}
	decodeInto(t, rec, &page2)
	if len(page2.Data) != 1 {
		t.Fatalf("page 2 length = %d, want 1", len(page2.Data))
	}
	if page2.NextCursor != nil {
		t.Errorf("page 2 next_cursor = %q, want nil on the short final page", *page2.NextCursor)
	}

	seen := make(map[string]int)
	for _, row := range page1.Data {
		seen[row.ID]++
	}
	for _, row := range page2.Data {
		seen[row.ID]++
	}
	if len(seen) != 3 {
		t.Errorf("union across pages has %d distinct ids, want 3: %v", len(seen), seen)
	}
	for id := range want {
		if seen[id] != 1 {
			t.Errorf("sandbox %s appeared %d times across both pages, want exactly 1", id, seen[id])
		}
	}
}

func TestProjectListPaginationFollowsFullPageCursor(t *testing.T) {
	env := newE2E(t, map[string]string{"alice-token": "sub-alice"})
	ctx := context.Background()

	if _, err := env.store.UpsertUser(ctx, "sub-alice", "alice@example.com"); err != nil {
		t.Fatalf("provision alice: %v", err)
	}

	want := make(map[string]bool)
	for _, name := range []string{"alpha", "bravo", "charlie"} {
		rec := env.do(t, http.MethodPost, "/v1/projects", "alice-token", map[string]string{"name": name})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create %q: status = %d, body = %s", name, rec.Code, rec.Body.String())
		}
		var body struct {
			ID string `json:"id"`
		}
		decodeInto(t, rec, &body)
		want[body.ID] = true
	}

	rec := env.do(t, http.MethodGet, "/v1/projects?limit=2", "alice-token", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("page 1: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var page1 struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		NextCursor *string `json:"next_cursor"`
	}
	decodeInto(t, rec, &page1)
	if len(page1.Data) != 2 {
		t.Fatalf("page 1 length = %d, want 2", len(page1.Data))
	}
	if page1.NextCursor == nil || *page1.NextCursor == "" {
		t.Fatal("next_cursor is nil on a full page: a client has no way to fetch the remaining row")
	}

	page2Target := "/v1/projects?limit=2&cursor=" + url.QueryEscape(*page1.NextCursor)
	rec = env.do(t, http.MethodGet, page2Target, "alice-token", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("page 2: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var page2 struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		NextCursor *string `json:"next_cursor"`
	}
	decodeInto(t, rec, &page2)
	if len(page2.Data) != 1 {
		t.Fatalf("page 2 length = %d, want 1", len(page2.Data))
	}
	if page2.NextCursor != nil {
		t.Errorf("page 2 next_cursor = %q, want nil on the short final page", *page2.NextCursor)
	}

	seen := make(map[string]int)
	for _, row := range page1.Data {
		seen[row.ID]++
	}
	for _, row := range page2.Data {
		seen[row.ID]++
	}
	if len(seen) != 3 {
		t.Errorf("union across pages has %d distinct ids, want 3: %v", len(seen), seen)
	}
	for id := range want {
		if seen[id] != 1 {
			t.Errorf("project %s appeared %d times across both pages, want exactly 1", id, seen[id])
		}
	}
}
