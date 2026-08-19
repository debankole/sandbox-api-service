package httpapi_test

import (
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

// stubVerifier accepts one token value and rejects everything else, so handler
// tests need neither Hydra nor real signing keys.
type stubVerifier struct {
	token  string
	claims auth.Claims
}

func (s stubVerifier) Verify(_ context.Context, raw string) (auth.Claims, error) {
	if raw != s.token {
		return auth.Claims{}, domain.ErrUnauthenticated
	}
	return s.claims, nil
}

type stubResolver struct {
	principal domain.Principal
	err       error
}

func (s stubResolver) Resolve(context.Context, auth.Claims) (domain.Principal, error) {
	return s.principal, s.err
}

func TestAuthenticateRejectsMissingAndBadTokens(t *testing.T) {
	userID := uuid.New()
	deps := testDeps(fakePinger{})
	deps.Verifier = stubVerifier{token: "good-token", claims: auth.Claims{Subject: "sub-1"}}
	deps.Resolver = stubResolver{principal: domain.Principal{UserID: userID, Subject: "sub-1"}}
	deps.Users = stubUserReader{user: domain.User{ID: userID, Email: "foo@bar.com"}}
	router := httpapi.NewRouter(deps)

	cases := []struct {
		name   string
		header string
	}{
		{"no header", ""},
		{"wrong scheme", "Basic Z29vZC10b2tlbg=="},
		{"bearer with bad token", "Bearer nope"},
		{"bearer with empty token", "Bearer "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/v1/me", nil)
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != http.StatusUnauthorized {
				t.Errorf("status = %d, want 401", rec.Code)
			}
			var body struct{ Code string }
			if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if body.Code != "unauthenticated" {
				t.Errorf("code = %q, want unauthenticated", body.Code)
			}
		})
	}
}

func TestMeReturnsTheCaller(t *testing.T) {
	userID := uuid.New()
	deps := testDeps(fakePinger{})
	deps.Verifier = stubVerifier{token: "good-token", claims: auth.Claims{Subject: "sub-1"}}
	deps.Resolver = stubResolver{principal: domain.Principal{UserID: userID, Subject: "sub-1"}}
	deps.Users = stubUserReader{user: domain.User{ID: userID, Email: "foo@bar.com"}}
	router := httpapi.NewRouter(deps)

	req := httptest.NewRequest(http.MethodGet, "/v1/me", nil)
	req.Header.Set("Authorization", "Bearer good-token")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
	var body struct {
		ID    string `json:"id"`
		Email string `json:"email"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.ID != userID.String() {
		t.Errorf("id = %q, want %q", body.ID, userID)
	}
	if body.Email != "foo@bar.com" {
		t.Errorf("email = %q", body.Email)
	}
}

type stubUserReader struct {
	user domain.User
	err  error
}

func (s stubUserReader) UserByID(context.Context, uuid.UUID) (domain.User, error) {
	return s.user, s.err
}
