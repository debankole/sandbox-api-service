package auth_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/debankole/sbx/internal/auth"
	"github.com/debankole/sbx/internal/domain"
)

type memoryStates struct {
	mu   sync.Mutex
	data map[string]string
}

func newMemoryStates() *memoryStates {
	return &memoryStates{data: map[string]string{}}
}

func (m *memoryStates) Put(_ context.Context, state, verifier string, _ time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[state] = verifier
	return nil
}

func (m *memoryStates) Take(_ context.Context, state string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	verifier, ok := m.data[state]
	if !ok {
		return "", domain.ErrInvalidArgument
	}
	delete(m.data, state)
	return verifier, nil
}

type tokenEndpoint struct {
	server *httptest.Server

	mu       sync.Mutex
	form     url.Values
	username string
	password string
}

func newTokenEndpoint(t *testing.T) *tokenEndpoint {
	t.Helper()
	te := &tokenEndpoint{}
	te.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		user, pass, _ := r.BasicAuth()

		te.mu.Lock()
		te.form = r.Form
		te.username, te.password = user, pass
		te.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "access-token-value",
			"refresh_token": "refresh-token-value",
			"id_token":      "id-token-value",
			"token_type":    "bearer",
			"expires_in":    3600,
		}); err != nil {
			t.Errorf("encode token response: %v", err)
		}
	}))
	t.Cleanup(te.server.Close)
	return te
}

func newFlow(t *testing.T, tokenURL string, states auth.StateStore) *auth.Flow {
	t.Helper()
	return auth.NewFlow(auth.FlowConfig{
		AuthorizeURL: "http://localhost:4444/oauth2/auth",
		TokenURL:     tokenURL,
		ClientID:     "e2b-assignment",
		ClientSecret: "e2b-assignment-secret",
		RedirectURL:  "http://localhost:8080/auth/callback",
	}, states, nil)
}

func TestAuthorizeURLCarriesStateAndPKCE(t *testing.T) {
	states := newMemoryStates()
	flow := newFlow(t, "http://unused", states)

	raw, err := flow.AuthorizeURL(context.Background())
	if err != nil {
		t.Fatalf("AuthorizeURL: %v", err)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse redirect: %v", err)
	}
	q := parsed.Query()

	if got := q.Get("response_type"); got != "code" {
		t.Errorf("response_type = %q, want code", got)
	}
	if got := q.Get("client_id"); got != "e2b-assignment" {
		t.Errorf("client_id = %q", got)
	}
	if got := q.Get("scope"); got != "openid offline" {
		t.Errorf("scope = %q, want %q", got, "openid offline")
	}
	if got := q.Get("code_challenge_method"); got != "S256" {
		t.Errorf("code_challenge_method = %q, want S256: `plain` would send the verifier itself", got)
	}
	if q.Get("code_challenge") == "" {
		t.Error("code_challenge is empty")
	}
	state := q.Get("state")
	if len(state) < 20 {
		t.Errorf("state = %q, want a high-entropy value", state)
	}
	// The verifier must be parked server-side, keyed by the state.
	if _, err := states.Take(context.Background(), state); err != nil {
		t.Errorf("state %q was not stored: %v", state, err)
	}
}

func TestAuthorizeURLIssuesDistinctStates(t *testing.T) {
	states := newMemoryStates()
	flow := newFlow(t, "http://unused", states)

	seen := map[string]bool{}
	for range 5 {
		raw, err := flow.AuthorizeURL(context.Background())
		if err != nil {
			t.Fatalf("AuthorizeURL: %v", err)
		}
		parsed, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		state := parsed.Query().Get("state")
		if seen[state] {
			t.Fatalf("state %q reissued: states must be unique per flow", state)
		}
		seen[state] = true
	}
}

func TestExchangeSendsVerifierAndClientSecret(t *testing.T) {
	states := newMemoryStates()
	te := newTokenEndpoint(t)
	flow := newFlow(t, te.server.URL, states)
	ctx := context.Background()

	raw, err := flow.AuthorizeURL(ctx)
	if err != nil {
		t.Fatalf("AuthorizeURL: %v", err)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	state := parsed.Query().Get("state")

	tokens, err := flow.Exchange(ctx, "auth-code-1", state)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if tokens.AccessToken != "access-token-value" {
		t.Errorf("AccessToken = %q", tokens.AccessToken)
	}
	if tokens.RefreshToken != "refresh-token-value" {
		t.Errorf("RefreshToken = %q", tokens.RefreshToken)
	}

	te.mu.Lock()
	defer te.mu.Unlock()
	if got := te.form.Get("grant_type"); got != "authorization_code" {
		t.Errorf("grant_type = %q", got)
	}
	if got := te.form.Get("code"); got != "auth-code-1" {
		t.Errorf("code = %q", got)
	}
	if te.form.Get("code_verifier") == "" {
		t.Error("code_verifier absent: the exchange must prove it started the flow")
	}
	if te.username != "e2b-assignment" || te.password != "e2b-assignment-secret" {
		t.Errorf("basic auth = %q/%q, want the registered client credentials", te.username, te.password)
	}
	if got := te.form.Get("redirect_uri"); got != "http://localhost:8080/auth/callback" {
		t.Errorf("redirect_uri = %q", got)
	}
}

func TestExchangeRejectsUnknownState(t *testing.T) {
	te := newTokenEndpoint(t)
	flow := newFlow(t, te.server.URL, newMemoryStates())

	// A code arriving with a state we never issued is the login-CSRF case: an
	// attacker's code planted in the victim's browser.
	_, err := flow.Exchange(context.Background(), "code", "forged-state")
	if !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Exchange(forged state) = %v, want ErrInvalidArgument", err)
	}
}

func TestExchangeRejectsReplayedState(t *testing.T) {
	states := newMemoryStates()
	te := newTokenEndpoint(t)
	flow := newFlow(t, te.server.URL, states)
	ctx := context.Background()

	raw, err := flow.AuthorizeURL(ctx)
	if err != nil {
		t.Fatalf("AuthorizeURL: %v", err)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	state := parsed.Query().Get("state")

	if _, err := flow.Exchange(ctx, "code-1", state); err != nil {
		t.Fatalf("first Exchange: %v", err)
	}
	if _, err := flow.Exchange(ctx, "code-1", state); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("replayed Exchange = %v, want ErrInvalidArgument", err)
	}
}

func TestExchangeSurfacesProviderError(t *testing.T) {
	states := newMemoryStates()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		if _, err := w.Write([]byte(`{"error":"invalid_grant","error_description":"code expired"}`)); err != nil {
			return
		}
	}))
	t.Cleanup(server.Close)

	flow := newFlow(t, server.URL, states)
	ctx := context.Background()
	raw, err := flow.AuthorizeURL(ctx)
	if err != nil {
		t.Fatalf("AuthorizeURL: %v", err)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	_, err = flow.Exchange(ctx, "expired-code", parsed.Query().Get("state"))
	if err == nil {
		t.Fatal("Exchange() error = nil, want the provider's invalid_grant surfaced")
	}
	if !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Exchange() = %v, want ErrInvalidArgument so the handler answers 400", err)
	}
}

// TestExchangeMapsNonStandard4xxToInvalidArgument covers a token endpoint that
// answers a 4xx with a body carrying no parseable `error` JSON field — an HTML
// error page from a fronting proxy, for example. Before this fix that fell
// through to a plain, unwrapped error and surfaced as a 500; a 4xx from the
// provider is the caller's problem, so it must map to ErrInvalidArgument
// regardless of the body's shape.
func TestExchangeMapsNonStandard4xxToInvalidArgument(t *testing.T) {
	states := newMemoryStates()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte("<html>not json</html>"))
	}))
	t.Cleanup(server.Close)

	flow := newFlow(t, server.URL, states)
	ctx := context.Background()
	raw, err := flow.AuthorizeURL(ctx)
	if err != nil {
		t.Fatalf("AuthorizeURL: %v", err)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	_, err = flow.Exchange(ctx, "code", parsed.Query().Get("state"))
	if err == nil {
		t.Fatal("Exchange() error = nil, want a 4xx from the token endpoint surfaced")
	}
	if !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Exchange() = %v, want ErrInvalidArgument even though the body was not JSON", err)
	}
}

// TestExchangeLeaves5xxUnwrapped ensures the defensive 4xx fallback does not
// overreach: a 5xx from the token endpoint is this service's or Hydra's
// problem, not the caller's, and must keep surfacing as an internal error
// (mapped to a 500 by the transport), not a 400.
func TestExchangeLeaves5xxUnwrapped(t *testing.T) {
	states := newMemoryStates()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("<html>upstream error</html>"))
	}))
	t.Cleanup(server.Close)

	flow := newFlow(t, server.URL, states)
	ctx := context.Background()
	raw, err := flow.AuthorizeURL(ctx)
	if err != nil {
		t.Fatalf("AuthorizeURL: %v", err)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	_, err = flow.Exchange(ctx, "code", parsed.Query().Get("state"))
	if err == nil {
		t.Fatal("Exchange() error = nil, want the 500 from the token endpoint surfaced")
	}
	if errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Exchange() = %v, want a 5xx to stay unwrapped (internal), not ErrInvalidArgument", err)
	}
}

func TestRefreshRejectsEmptyToken(t *testing.T) {
	flow := newFlow(t, "http://unused", newMemoryStates())

	_, err := flow.Refresh(context.Background(), "")
	if !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Refresh(\"\") = %v, want ErrInvalidArgument", err)
	}
}

func TestRefreshSendsGrantTypeAndToken(t *testing.T) {
	te := newTokenEndpoint(t)
	flow := newFlow(t, te.server.URL, newMemoryStates())

	tokens, err := flow.Refresh(context.Background(), "refresh-token-1")
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if tokens.AccessToken != "access-token-value" {
		t.Errorf("AccessToken = %q", tokens.AccessToken)
	}
	if tokens.RefreshToken != "refresh-token-value" {
		t.Errorf("RefreshToken = %q", tokens.RefreshToken)
	}
	if tokens.IDToken != "id-token-value" {
		t.Errorf("IDToken = %q", tokens.IDToken)
	}
	if tokens.TokenType != "bearer" {
		t.Errorf("TokenType = %q", tokens.TokenType)
	}
	if tokens.ExpiresIn != 3600 {
		t.Errorf("ExpiresIn = %d", tokens.ExpiresIn)
	}

	te.mu.Lock()
	defer te.mu.Unlock()
	if got := te.form.Get("grant_type"); got != "refresh_token" {
		t.Errorf("grant_type = %q, want refresh_token", got)
	}
	if got := te.form.Get("refresh_token"); got != "refresh-token-1" {
		t.Errorf("refresh_token = %q, want refresh-token-1", got)
	}
	if te.username != "e2b-assignment" || te.password != "e2b-assignment-secret" {
		t.Errorf("basic auth = %q/%q, want the registered client credentials", te.username, te.password)
	}
}

func TestRefreshSurfacesProviderError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		if _, err := w.Write([]byte(`{"error":"invalid_grant","error_description":"refresh token revoked"}`)); err != nil {
			return
		}
	}))
	t.Cleanup(server.Close)

	flow := newFlow(t, server.URL, newMemoryStates())
	_, err := flow.Refresh(context.Background(), "revoked-refresh-token")
	if !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Refresh() = %v, want ErrInvalidArgument", err)
	}
}
