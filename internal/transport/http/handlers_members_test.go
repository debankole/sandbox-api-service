package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/debankole/sbx/internal/auth"
	"github.com/debankole/sbx/internal/domain"
	httpapi "github.com/debankole/sbx/internal/transport/http"
)

// fakeProjectMembers is the handler tests' stand-in for project.Service's
// membership methods.
type fakeProjectMembers struct {
	added   domain.User
	created bool
	err     error

	listed []domain.ProjectMember
}

func (f *fakeProjectMembers) AddMember(context.Context, domain.Principal, uuid.UUID, string) (domain.User, bool, error) {
	return f.added, f.created, f.err
}

func (f *fakeProjectMembers) ListMembers(context.Context, domain.Principal, uuid.UUID, domain.Page) ([]domain.ProjectMember, error) {
	return f.listed, f.err
}

func memberHandlerDeps(members *fakeProjectMembers) httpapi.Deps {
	userID := uuid.New()
	deps := testDeps(fakePinger{})
	deps.Verifier = stubVerifier{token: "good-token", claims: auth.Claims{Subject: "sub-1"}}
	deps.Resolver = stubResolver{principal: domain.Principal{UserID: userID, Subject: "sub-1"}}
	deps.Users = stubUserReader{user: domain.User{ID: userID}}
	deps.Membership = stubMembership{member: true}
	deps.Members = members
	return deps
}

func TestHandleAddMemberMapsNewVsExistingToStatusCode(t *testing.T) {
	invitee := domain.User{ID: uuid.New(), Email: "new@example.com"}
	body, _ := json.Marshal(map[string]string{"email": "new@example.com"})

	newMemberRouter := httpapi.NewRouter(memberHandlerDeps(&fakeProjectMembers{added: invitee, created: true}))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/projects/"+uuid.New().String()+"/members", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer good-token")
	req.Header.Set("Content-Type", "application/json")
	newMemberRouter.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Errorf("new member: status = %d, want 201, body = %s", rec.Code, rec.Body.String())
	}

	existingMemberRouter := httpapi.NewRouter(memberHandlerDeps(&fakeProjectMembers{added: invitee, created: false}))
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/v1/projects/"+uuid.New().String()+"/members", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer good-token")
	req.Header.Set("Content-Type", "application/json")
	existingMemberRouter.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("already a member: status = %d, want 200 — a client retrying a share must not see a failure, body = %s",
			rec.Code, rec.Body.String())
	}
}

func TestHandleListMembersCursorUsesJoinedAtNotSignupTime(t *testing.T) {
	joinedAt := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	signupAt := time.Date(2019, 1, 1, 0, 0, 0, 0, time.UTC)
	member := domain.ProjectMember{
		User:     domain.User{ID: uuid.New(), Email: "m@example.com", CreatedAt: signupAt},
		JoinedAt: joinedAt,
	}
	router := httpapi.NewRouter(memberHandlerDeps(&fakeProjectMembers{listed: []domain.ProjectMember{member}}))

	req := httptest.NewRequest(http.MethodGet, "/v1/projects/"+uuid.New().String()+"/members?limit=1", nil)
	req.Header.Set("Authorization", "Bearer good-token")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
	var respBody struct {
		NextCursor *string `json:"next_cursor"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&respBody); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if respBody.NextCursor == nil {
		t.Fatal("next_cursor = nil, want a cursor: the page returned exactly page.Limit rows")
	}
	cursor, err := domain.DecodeCursor(*respBody.NextCursor)
	if err != nil {
		t.Fatalf("DecodeCursor: %v", err)
	}
	if !cursor.CreatedAt.Equal(joinedAt) {
		t.Errorf("cursor.CreatedAt = %v, want JoinedAt %v (not the user's signup time %v) — "+
			"a cursor keyed on the wrong column silently skips or repeats members whose join time "+
			"differs from their signup time",
			cursor.CreatedAt, joinedAt, signupAt)
	}
}
