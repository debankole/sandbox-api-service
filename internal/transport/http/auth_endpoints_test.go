package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/debankole/sbx/internal/auth"
	"github.com/debankole/sbx/internal/domain"
	httpapi "github.com/debankole/sbx/internal/transport/http"
)

type stubFlow struct {
	authorizeURL string
	tokens       auth.TokenSet
	exchangeErr  error
	refreshErr   error

	gotCode  string
	gotState string
}

func (s *stubFlow) AuthorizeURL(context.Context) (string, error) {
	return s.authorizeURL, nil
}

func (s *stubFlow) Exchange(_ context.Context, code, state string) (auth.TokenSet, error) {
	s.gotCode, s.gotState = code, state
	return s.tokens, s.exchangeErr
}

func (s *stubFlow) Refresh(context.Context, string) (auth.TokenSet, error) {
	return s.tokens, s.refreshErr
}

type stubProvisioner struct {
	user domain.User
	err  error
}

func (s stubProvisioner) ProvisionFromTokens(context.Context, auth.TokenSet) (domain.User, error) {
	return s.user, s.err
}

func authDeps(flow httpapi.AuthFlow, prov httpapi.Provisioner) httpapi.Deps {
	deps := testDeps(fakePinger{})
	deps.Flow = flow
	deps.Provisioner = prov
	return deps
}

func TestAuthLoginRedirectsToProvider(t *testing.T) {
	flow := &stubFlow{authorizeURL: "http://localhost:4444/oauth2/auth?state=abc"}
	router := httpapi.NewRouter(authDeps(flow, stubProvisioner{}))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/login", nil))

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", rec.Code)
	}
	if got := rec.Header().Get("Location"); got != flow.authorizeURL {
		t.Errorf("Location = %q, want %q", got, flow.authorizeURL)
	}
}

func TestAuthCallbackReturnsTokensAndUser(t *testing.T) {
	userID := uuid.New()
	flow := &stubFlow{tokens: auth.TokenSet{
		AccessToken: "at", RefreshToken: "rt", TokenType: "bearer", ExpiresIn: 3600,
	}}
	prov := stubProvisioner{user: domain.User{ID: userID, Email: "foo@bar.com"}}
	router := httpapi.NewRouter(authDeps(flow, prov))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
		"/auth/callback?code=the-code&state=the-state", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
	if flow.gotCode != "the-code" || flow.gotState != "the-state" {
		t.Errorf("exchange got %q/%q, want the-code/the-state", flow.gotCode, flow.gotState)
	}

	var body struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
		User         struct {
			ID    string `json:"id"`
			Email string `json:"email"`
		} `json:"user"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.AccessToken != "at" || body.RefreshToken != "rt" || body.ExpiresIn != 3600 {
		t.Errorf("token payload = %+v", body)
	}
	if body.User.ID != userID.String() || body.User.Email != "foo@bar.com" {
		t.Errorf("user = %+v", body.User)
	}
}

func TestAuthCallbackSurfacesProviderError(t *testing.T) {
	router := httpapi.NewRouter(authDeps(&stubFlow{}, stubProvisioner{}))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
		"/auth/callback?error=access_denied&error_description=user+refused", nil))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "access_denied") {
		t.Errorf("body %s does not mention the provider error", rec.Body.String())
	}
}

func TestAuthCallbackRequiresCodeAndState(t *testing.T) {
	router := httpapi.NewRouter(authDeps(&stubFlow{}, stubProvisioner{}))

	for _, target := range []string{"/auth/callback", "/auth/callback?code=c", "/auth/callback?state=s"} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", target, rec.Code)
		}
	}
}

func TestAuthRefreshRequiresToken(t *testing.T) {
	router := httpapi.NewRouter(authDeps(&stubFlow{}, stubProvisioner{}))

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/auth/refresh", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}
