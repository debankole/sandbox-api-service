package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/debankole/sbx/internal/domain"
	httpapi "github.com/debankole/sbx/internal/transport/http"
)

type stubSandboxes struct {
	created   domain.Sandbox
	createErr error
	listed    []domain.Sandbox
	listErr   error
	stopped   domain.Sandbox
	stopErr   error

	gotTemplate string
	gotMetadata string
	gotState    *domain.SandboxState
}

func (s *stubSandboxes) Create(_ context.Context, _ domain.Principal, _ uuid.UUID, template string, metadata json.RawMessage) (domain.Sandbox, error) {
	s.gotTemplate = template
	s.gotMetadata = string(metadata)
	return s.created, s.createErr
}

func (s *stubSandboxes) List(_ context.Context, _ uuid.UUID, state *domain.SandboxState, _ domain.Page) ([]domain.Sandbox, error) {
	s.gotState = state
	return s.listed, s.listErr
}

func (s *stubSandboxes) Stop(context.Context, domain.Principal, uuid.UUID) (domain.Sandbox, error) {
	return s.stopped, s.stopErr
}

func sandboxDeps(sandboxes httpapi.SandboxService) httpapi.Deps {
	deps := memberDeps(stubMembership{member: true, projectID: uuid.New()})
	deps.Sandboxes = sandboxes
	return deps
}

func TestCreateSandboxReturns201(t *testing.T) {
	projectID := uuid.New()
	stub := &stubSandboxes{created: domain.Sandbox{
		ID: uuid.New(), ProjectID: projectID,
		State: domain.SandboxRunning, Template: "base",
		Metadata: json.RawMessage(`{"run":"1"}`),
	}}
	router := httpapi.NewRouter(sandboxDeps(stub))

	req := httptest.NewRequest(http.MethodPost,
		"/v1/projects/"+projectID.String()+"/sandboxes",
		strings.NewReader(`{"template":"python","metadata":{"run":"1"}}`))
	req.Header.Set("Authorization", "Bearer good-token")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201, body = %s", rec.Code, rec.Body.String())
	}
	if stub.gotTemplate != "python" {
		t.Errorf("template = %q, want python", stub.gotTemplate)
	}
	var body struct {
		State    string          `json:"state"`
		Metadata json.RawMessage `json:"metadata"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.State != "running" {
		t.Errorf("state = %q, want running", body.State)
	}
}

func TestCreateSandboxAcceptsEmptyBody(t *testing.T) {
	projectID := uuid.New()
	stub := &stubSandboxes{created: domain.Sandbox{
		ID: uuid.New(), ProjectID: projectID, State: domain.SandboxRunning,
		Template: "base", Metadata: json.RawMessage(`{}`),
	}}
	router := httpapi.NewRouter(sandboxDeps(stub))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authed(http.MethodPost, "/v1/projects/"+projectID.String()+"/sandboxes"))

	// Every field is optional, so a bodyless POST must work rather than 400.
	if rec.Code != http.StatusCreated {
		t.Errorf("status = %d, want 201, body = %s", rec.Code, rec.Body.String())
	}
}

func TestCreateSandboxSurfacesQuotaAs409(t *testing.T) {
	projectID := uuid.New()
	stub := &stubSandboxes{createErr: domain.ErrQuotaExceeded}
	router := httpapi.NewRouter(sandboxDeps(stub))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authed(http.MethodPost, "/v1/projects/"+projectID.String()+"/sandboxes"))

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", rec.Code)
	}
	var body struct{ Code string }
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Code != "sandbox_quota_exceeded" {
		t.Errorf("code = %q, want sandbox_quota_exceeded", body.Code)
	}
}

func TestListSandboxesPassesStateFilter(t *testing.T) {
	projectID := uuid.New()
	stub := &stubSandboxes{listed: []domain.Sandbox{{
		ID: uuid.New(), ProjectID: projectID, State: domain.SandboxRunning,
		Template: "base", Metadata: json.RawMessage(`{}`),
	}}}
	router := httpapi.NewRouter(sandboxDeps(stub))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authed(http.MethodGet,
		"/v1/projects/"+projectID.String()+"/sandboxes?state=running&limit=10"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
	if stub.gotState == nil || *stub.gotState != domain.SandboxRunning {
		t.Errorf("state filter = %v, want running", stub.gotState)
	}
	var body struct {
		Data       []json.RawMessage `json:"data"`
		NextCursor *string           `json:"next_cursor"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Data) != 1 {
		t.Errorf("len(data) = %d, want 1", len(body.Data))
	}
	// Fewer results than the limit means there is no further page.
	if body.NextCursor != nil {
		t.Errorf("next_cursor = %v, want null", *body.NextCursor)
	}
}

func TestListSandboxesRejectsBadCursor(t *testing.T) {
	projectID := uuid.New()
	router := httpapi.NewRouter(sandboxDeps(&stubSandboxes{}))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authed(http.MethodGet,
		"/v1/projects/"+projectID.String()+"/sandboxes?cursor=%21%21not-base64"))

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}

func TestStopSandboxReturns200WithResource(t *testing.T) {
	stub := &stubSandboxes{stopped: domain.Sandbox{
		ID: uuid.New(), ProjectID: uuid.New(), State: domain.SandboxStopped,
		Template: "base", Metadata: json.RawMessage(`{}`),
	}}
	router := httpapi.NewRouter(sandboxDeps(stub))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authed(http.MethodDelete, "/v1/sandboxes/"+uuid.New().String()))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
	var body struct{ State string }
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.State != "stopped" {
		t.Errorf("state = %q, want stopped", body.State)
	}
}

func TestStopSandboxIsNotFoundForNonMember(t *testing.T) {
	deps := memberDeps(stubMembership{sandboxErr: domain.ErrNotFound})
	deps.Sandboxes = &stubSandboxes{}
	router := httpapi.NewRouter(deps)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, authed(http.MethodDelete, "/v1/sandboxes/"+uuid.New().String()))

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}
