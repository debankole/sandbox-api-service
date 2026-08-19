package auth_test

import (
	"context"
	"errors"
	"testing"

	"github.com/debankole/sbx/internal/auth"
	"github.com/debankole/sbx/internal/domain"
	"github.com/debankole/sbx/internal/testsupport"
)

// fakeUserProvisioner is an in-memory auth.UserProvisioner: cheap to assert
// against without a real database.
type fakeUserProvisioner struct {
	gotSubject, gotEmail string
	user                 domain.User
	err                  error
}

func (f *fakeUserProvisioner) UpsertUser(_ context.Context, subject, email string) (domain.User, error) {
	f.gotSubject, f.gotEmail = subject, email
	return f.user, f.err
}

func TestResolveEmailPrefersIDTokenClaim(t *testing.T) {
	got := auth.ResolveEmail(
		auth.Claims{Subject: "sub-1"},
		auth.Claims{Email: "id-token@example.com"},
		"sub-1",
	)
	if got != "id-token@example.com" {
		t.Errorf("ResolveEmail = %q, want the id_token claim", got)
	}
}

func TestResolveEmailFallsBackToAccessTokenThenSubject(t *testing.T) {
	got := auth.ResolveEmail(
		auth.Claims{Subject: "sub-1", Email: "access@example.com"},
		auth.Claims{},
		"sub-1",
	)
	if got != "access@example.com" {
		t.Errorf("ResolveEmail = %q, want the access token claim", got)
	}

	// Hydra's demo consent app is not guaranteed to emit an email claim, but
	// users.email is NOT NULL UNIQUE — so a deterministic fallback is required
	// or login breaks entirely.
	got = auth.ResolveEmail(auth.Claims{}, auth.Claims{}, "foo@bar.com")
	if got != "foo@bar.com" {
		t.Errorf("ResolveEmail = %q, want the subject when it is an address", got)
	}

	got = auth.ResolveEmail(auth.Claims{}, auth.Claims{}, "opaque-subject-id")
	if got != "opaque-subject-id@users.noreply.local" {
		t.Errorf("ResolveEmail = %q, want a synthesised address", got)
	}
}

// TestResolveEmailLowercasesEveryBranch proves ResolveEmail normalizes case
// on every path, not just the ones the pre-existing tests above happen to
// exercise with already-lowercase input. This is the fix for a provisioned
// user whose IdP email has any uppercase character being unable to be added
// as a project member: AddMember's lookup is an exact match on a plain text
// column, so the stored row must already be lowercase.
func TestResolveEmailLowercasesEveryBranch(t *testing.T) {
	cases := []struct {
		name    string
		access  auth.Claims
		id      auth.Claims
		subject string
		want    string
	}{
		{"id token claim", auth.Claims{}, auth.Claims{Email: "Mixed@Case.com"}, "sub-1", "mixed@case.com"},
		{"access token claim", auth.Claims{Email: "Mixed@Case.com"}, auth.Claims{}, "sub-1", "mixed@case.com"},
		{"subject used as address", auth.Claims{}, auth.Claims{}, "Mixed@Case.com", "mixed@case.com"},
		{"synthesised address", auth.Claims{}, auth.Claims{}, "Mixed-Subject", "mixed-subject@users.noreply.local"},
	}
	for _, c := range cases {
		if got := auth.ResolveEmail(c.access, c.id, c.subject); got != c.want {
			t.Errorf("%s: ResolveEmail = %q, want %q", c.name, got, c.want)
		}
	}
}

// TestProvisionFromTokensLowercasesEmail is the end-to-end version of the
// same fix: a real access token with a mixed-case email claim must reach
// UpsertUser already normalized, since ResolveEmail — not the store — is
// where provisioning's only write of this value happens.
func TestProvisionFromTokensLowercasesEmail(t *testing.T) {
	jwks := testsupport.NewJWKSServer(t)
	verifier := newProvisionVerifier(t, jwks)
	users := &fakeUserProvisioner{}
	svc := auth.NewProvisioningService(verifier, users)

	access := jwks.Mint(t, map[string]any{"sub": "hydra-subject-1", "email": "Mixed@Case.com"})

	if _, err := svc.ProvisionFromTokens(context.Background(), auth.TokenSet{AccessToken: access}); err != nil {
		t.Fatalf("ProvisionFromTokens: %v", err)
	}
	if users.gotEmail != "mixed@case.com" {
		t.Errorf("UpsertUser got email=%q, want lowercased %q", users.gotEmail, "mixed@case.com")
	}
}

func TestProvisionFromTokensUpsertsUserFromAccessTokenClaims(t *testing.T) {
	jwks := testsupport.NewJWKSServer(t)
	verifier := newProvisionVerifier(t, jwks)
	users := &fakeUserProvisioner{user: domain.User{Email: "foo@bar.com"}}
	svc := auth.NewProvisioningService(verifier, users)

	access := jwks.Mint(t, map[string]any{"sub": "hydra-subject-1", "email": "foo@bar.com"})

	user, err := svc.ProvisionFromTokens(context.Background(), auth.TokenSet{AccessToken: access})
	if err != nil {
		t.Fatalf("ProvisionFromTokens: %v", err)
	}
	if users.gotSubject != "hydra-subject-1" || users.gotEmail != "foo@bar.com" {
		t.Errorf("UpsertUser got subject=%q email=%q", users.gotSubject, users.gotEmail)
	}
	if user.Email != "foo@bar.com" {
		t.Errorf("returned user = %+v", user)
	}
}

func TestProvisionFromTokensPrefersIDTokenEmail(t *testing.T) {
	jwks := testsupport.NewJWKSServer(t)
	verifier := newProvisionVerifier(t, jwks)
	users := &fakeUserProvisioner{}
	svc := auth.NewProvisioningService(verifier, users)

	access := jwks.Mint(t, map[string]any{"sub": "hydra-subject-1", "email": "access@example.com"})
	idToken := jwks.Mint(t, map[string]any{"sub": "hydra-subject-1", "email": "id-token@example.com"})

	if _, err := svc.ProvisionFromTokens(context.Background(), auth.TokenSet{
		AccessToken: access, IDToken: idToken,
	}); err != nil {
		t.Fatalf("ProvisionFromTokens: %v", err)
	}
	if users.gotEmail != "id-token@example.com" {
		t.Errorf("UpsertUser got email=%q, want the id_token claim", users.gotEmail)
	}
}

func TestProvisionFromTokensToleratesMalformedIDToken(t *testing.T) {
	jwks := testsupport.NewJWKSServer(t)
	verifier := newProvisionVerifier(t, jwks)
	users := &fakeUserProvisioner{}
	svc := auth.NewProvisioningService(verifier, users)

	access := jwks.Mint(t, map[string]any{"sub": "hydra-subject-1", "email": "access@example.com"})

	// The access token already established identity; a garbage id_token must
	// not fail the whole provisioning step.
	if _, err := svc.ProvisionFromTokens(context.Background(), auth.TokenSet{
		AccessToken: access, IDToken: "not-a-jwt",
	}); err != nil {
		t.Fatalf("ProvisionFromTokens: %v", err)
	}
	if users.gotEmail != "access@example.com" {
		t.Errorf("UpsertUser got email=%q, want the access token claim", users.gotEmail)
	}
}

// TestProvisionFromTokensRejectsInvalidAccessTokenSafely covers constraint 5
// (both tokens verified, a malformed access token is fatal) and constraint 6
// (a 4xx-mapped error's message reaches the client verbatim via WriteError, so
// it must never carry the verifier's diagnostic detail — see Verifier.Verify's
// doc comment on why that detail is unsafe to show a caller).
func TestProvisionFromTokensRejectsInvalidAccessTokenSafely(t *testing.T) {
	jwks := testsupport.NewJWKSServer(t)
	verifier := newProvisionVerifier(t, jwks)
	users := &fakeUserProvisioner{}
	svc := auth.NewProvisioningService(verifier, users)

	_, err := svc.ProvisionFromTokens(context.Background(), auth.TokenSet{AccessToken: "not-a-jwt"})
	if err == nil {
		t.Fatal("ProvisionFromTokens() error = nil, want a malformed access token rejected")
	}
	if !errors.Is(err, domain.ErrUnauthenticated) {
		t.Errorf("ProvisionFromTokens() = %v, want ErrUnauthenticated", err)
	}
	if users.gotSubject != "" {
		t.Error("UpsertUser was called with an unverified access token's claims")
	}
	// WriteError renders err.Error() verbatim for a non-500 status (see
	// errors.go), so the message reaching this point IS the client-facing
	// text. The verifier's own diagnostic ("jwt.Parse: failed to parse
	// token...", "failed to find key with key ID ...") must not appear in it.
	const safe = "access token failed verification"
	if err.Error() != domain.ErrUnauthenticated.Error()+": "+safe {
		t.Errorf("ProvisionFromTokens() error = %q, want a client-safe message ending in %q with no verifier diagnostic detail",
			err.Error(), safe)
	}
}

func newProvisionVerifier(t *testing.T, jwks *testsupport.JWKSServer) *auth.Verifier {
	t.Helper()
	verifier, err := auth.NewVerifier(t.Context(), jwks.URL, jwks.Issuer)
	if err != nil {
		t.Fatalf("NewVerifier: %v", err)
	}
	return verifier
}
