package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/debankole/sbx/internal/auth"
	"github.com/debankole/sbx/internal/domain"
	httpapi "github.com/debankole/sbx/internal/transport/http"
)

type stubMembership struct {
	member     bool
	sandboxErr error
	projectID  uuid.UUID
}

func (s stubMembership) IsMember(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return s.member, nil
}

func (s stubMembership) ProjectForSandbox(context.Context, uuid.UUID, uuid.UUID) (uuid.UUID, error) {
	if s.sandboxErr != nil {
		return uuid.Nil, s.sandboxErr
	}
	return s.projectID, nil
}

func memberDeps(membership httpapi.MembershipChecker) httpapi.Deps {
	userID := uuid.New()
	deps := testDeps(fakePinger{})
	deps.Verifier = stubVerifier{token: "good-token", claims: auth.Claims{Subject: "sub-1"}}
	deps.Resolver = stubResolver{principal: domain.Principal{UserID: userID, Subject: "sub-1"}}
	deps.Users = stubUserReader{user: domain.User{ID: userID}}
	deps.Membership = membership
	return deps
}

func authed(method, target string) *http.Request {
	req := httptest.NewRequest(method, target, nil)
	req.Header.Set("Authorization", "Bearer good-token")
	return req
}

func TestNonMemberGetsNotFoundNotForbidden(t *testing.T) {
	router := httpapi.NewRouter(memberDeps(stubMembership{member: false}))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authed(http.MethodGet, "/v1/projects/"+uuid.New().String()+"/members"))

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode error body: %v", err)
	}
	if body.Code != "not_found" {
		t.Errorf("code = %q, want %q", body.Code, "not_found")
	}
}

func TestMalformedProjectIDIsRejected(t *testing.T) {
	router := httpapi.NewRouter(memberDeps(stubMembership{member: true}))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authed(http.MethodGet, "/v1/projects/not-a-uuid/members"))

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode error body: %v", err)
	}
	if body.Code != "invalid_request" {
		t.Errorf("code = %q, want %q", body.Code, "invalid_request")
	}
}

func projectRouter(checker httpapi.MembershipChecker, principal domain.Principal) http.Handler {
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(httpapi.ContextWithPrincipal(r.Context(), principal)))
		})
	})
	r.Route("/v1/projects/{projectId}", func(p chi.Router) {
		p.Use(httpapi.RequireProjectMember(checker))
		p.Get("/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	})
	return r
}

func TestRequireProjectMemberRejectsMalformedProjectID(t *testing.T) {
	router := projectRouter(stubMembership{member: true}, domain.Principal{UserID: uuid.New()})

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/projects/not-a-uuid", nil))

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400, body = %s", rec.Code, rec.Body.String())
	}
}

func TestProjectIDFromContextRoundTrips(t *testing.T) {
	id := uuid.New()
	ctx := httpapi.ContextWithProjectID(context.Background(), id)

	got, ok := httpapi.ProjectIDFromContext(ctx)
	if !ok || got != id {
		t.Errorf("ProjectIDFromContext = (%v, %v), want (%v, true)", got, ok, id)
	}
	if _, ok := httpapi.ProjectIDFromContext(context.Background()); ok {
		t.Error("ProjectIDFromContext on a context with no project id = ok, want false")
	}
}

func sandboxRouter(checker httpapi.MembershipChecker, principal domain.Principal, probe func(ctx context.Context)) http.Handler {
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(httpapi.ContextWithPrincipal(r.Context(), principal)))
		})
	})
	r.Route("/v1/sandboxes/{sandboxId}", func(sb chi.Router) {
		sb.Use(httpapi.RequireSandboxMember(checker))
		sb.Get("/", func(w http.ResponseWriter, r *http.Request) {
			if probe != nil {
				probe(r.Context())
			}
			w.WriteHeader(http.StatusOK)
		})
	})
	return r
}

func TestRequireSandboxMemberPublishesTheResolvedProjectID(t *testing.T) {
	wantProjectID := uuid.New()
	principal := domain.Principal{UserID: uuid.New()}
	var gotProjectID uuid.UUID
	var gotOK bool

	router := sandboxRouter(stubMembership{projectID: wantProjectID}, principal, func(ctx context.Context) {
		gotProjectID, gotOK = httpapi.ProjectIDFromContext(ctx)
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/sandboxes/"+uuid.New().String(), nil)
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
	if !gotOK {
		t.Fatal("ProjectIDFromContext ok = false downstream of RequireSandboxMember, want true")
	}
	if gotProjectID != wantProjectID {
		t.Errorf("downstream project id = %v, want the resolved %v", gotProjectID, wantProjectID)
	}
}

func TestRequireSandboxMemberNonMemberGetsNotFound(t *testing.T) {
	principal := domain.Principal{UserID: uuid.New()}
	router := sandboxRouter(stubMembership{sandboxErr: domain.ErrNotFound}, principal, nil)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/sandboxes/"+uuid.New().String(), nil)
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
}

func TestRequireSandboxMemberRejectsMalformedSandboxID(t *testing.T) {
	principal := domain.Principal{UserID: uuid.New()}
	router := sandboxRouter(stubMembership{projectID: uuid.New()}, principal, nil)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/sandboxes/not-a-uuid", nil)
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400, body = %s", rec.Code, rec.Body.String())
	}
}
