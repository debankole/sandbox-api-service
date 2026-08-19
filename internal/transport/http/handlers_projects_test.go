package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/debankole/sbx/internal/auth"
	"github.com/debankole/sbx/internal/domain"
	httpapi "github.com/debankole/sbx/internal/transport/http"
)

// fakeProjectService is the handler tests' stand-in for project.Service, so
// the router and its OpenAPI validation can be exercised without a database.
type fakeProjectService struct {
	created domain.Project
	listed  []domain.Project
	got     domain.Project
	plan    domain.Plan
	err     error
}

func (f *fakeProjectService) Create(context.Context, domain.Principal, string) (domain.Project, error) {
	return f.created, f.err
}

func (f *fakeProjectService) List(context.Context, domain.Principal, domain.Page) ([]domain.Project, error) {
	return f.listed, f.err
}

func (f *fakeProjectService) Get(context.Context, domain.Principal, uuid.UUID) (domain.Project, domain.Plan, error) {
	return f.got, f.plan, f.err
}

func authedProjectDeps(projects *fakeProjectService) httpapi.Deps {
	userID := uuid.New()
	deps := testDeps(fakePinger{})
	deps.Verifier = stubVerifier{token: "good-token", claims: auth.Claims{Subject: "sub-1"}}
	deps.Resolver = stubResolver{principal: domain.Principal{UserID: userID, Subject: "sub-1"}}
	deps.Users = stubUserReader{user: domain.User{ID: userID, Email: "foo@bar.com"}}
	deps.Projects = projects
	deps.Membership = stubMembership{member: true}
	return deps
}

func TestCreateProjectReturns201WithBody(t *testing.T) {
	created := domain.Project{ID: uuid.New(), Name: "demo", PlanID: "free"}
	router := httpapi.NewRouter(authedProjectDeps(&fakeProjectService{created: created}))

	body, _ := json.Marshal(map[string]string{"name": "demo"})
	req := httptest.NewRequest(http.MethodPost, "/v1/projects", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer good-token")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201, body = %s", rec.Code, rec.Body.String())
	}
	var got struct {
		ID     string `json:"id"`
		PlanID string `json:"plan_id"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.ID != created.ID.String() || got.PlanID != "free" {
		t.Errorf("body = %+v", got)
	}
}

func TestCreateProjectRejectsMissingNameViaSpec(t *testing.T) {
	router := httpapi.NewRouter(authedProjectDeps(&fakeProjectService{}))

	req := httptest.NewRequest(http.MethodPost, "/v1/projects", bytes.NewReader([]byte(`{}`)))
	req.Header.Set("Authorization", "Bearer good-token")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400, body = %s", rec.Code, rec.Body.String())
	}
}

func TestListProjectsReturnsEnvelope(t *testing.T) {
	listed := []domain.Project{{ID: uuid.New(), Name: "a"}, {ID: uuid.New(), Name: "b"}}
	router := httpapi.NewRouter(authedProjectDeps(&fakeProjectService{listed: listed}))

	req := httptest.NewRequest(http.MethodGet, "/v1/projects", nil)
	req.Header.Set("Authorization", "Bearer good-token")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Data       []json.RawMessage `json:"data"`
		NextCursor *string           `json:"next_cursor"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Data) != 2 {
		t.Errorf("len(data) = %d, want 2", len(body.Data))
	}
	if body.NextCursor != nil {
		t.Errorf("next_cursor = %v, want nil when the page is short of the limit", *body.NextCursor)
	}
}

func TestGetProjectReturnsDetailWithPlan(t *testing.T) {
	projectID := uuid.New()
	got := domain.Project{ID: projectID, Name: "demo", PlanID: "free"}
	plan := domain.Plan{ID: "free", Name: "Free", MaxConcurrentSandboxes: 3, RequestsPerMinute: 60, Burst: 30}
	router := httpapi.NewRouter(authedProjectDeps(&fakeProjectService{got: got, plan: plan}))

	req := httptest.NewRequest(http.MethodGet, "/v1/projects/"+projectID.String(), nil)
	req.Header.Set("Authorization", "Bearer good-token")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
	var body struct {
		ID   string `json:"id"`
		Plan struct {
			ID                     string `json:"id"`
			MaxConcurrentSandboxes int    `json:"max_concurrent_sandboxes"`
		} `json:"plan"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.ID != projectID.String() || body.Plan.ID != "free" || body.Plan.MaxConcurrentSandboxes != 3 {
		t.Errorf("body = %+v", body)
	}
}

func TestGetProjectReturns404NotFoundForNonMember(t *testing.T) {
	router := httpapi.NewRouter(authedProjectDeps(&fakeProjectService{err: domain.ErrNotFound}))

	req := httptest.NewRequest(http.MethodGet, "/v1/projects/"+uuid.New().String(), nil)
	req.Header.Set("Authorization", "Bearer good-token")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
}

func TestGetProjectRejectsMalformedID(t *testing.T) {
	router := httpapi.NewRouter(authedProjectDeps(&fakeProjectService{}))

	req := httptest.NewRequest(http.MethodGet, "/v1/projects/not-a-uuid", nil)
	req.Header.Set("Authorization", "Bearer good-token")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400, body = %s", rec.Code, rec.Body.String())
	}
}
