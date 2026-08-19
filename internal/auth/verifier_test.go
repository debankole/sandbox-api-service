package auth_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v3/jws"

	"github.com/debankole/sbx/internal/auth"
	"github.com/debankole/sbx/internal/domain"
	"github.com/debankole/sbx/internal/testsupport"
)

func newVerifier(t *testing.T) (*auth.Verifier, *testsupport.JWKSServer) {
	t.Helper()
	jwks := testsupport.NewJWKSServer(t)
	// t.Context(), not context.Background(): this ctx owns the JWKS cache's
	// background refresh goroutines, and t.Context() is cancelled before the
	// cleanup that closes the httptest server they poll.
	verifier, err := auth.NewVerifier(t.Context(), jwks.URL, jwks.Issuer)
	if err != nil {
		t.Fatalf("NewVerifier: %v", err)
	}
	return verifier, jwks
}

func TestVerifyAcceptsValidToken(t *testing.T) {
	verifier, jwks := newVerifier(t)

	raw := jwks.Mint(t, map[string]any{
		"sub":   "hydra-subject-1",
		"email": "foo@bar.com",
		"scp":   []string{"openid", "offline"},
	})

	claims, err := verifier.Verify(t.Context(), raw)
	if err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if claims.Subject != "hydra-subject-1" {
		t.Errorf("Subject = %q, want %q", claims.Subject, "hydra-subject-1")
	}
	if claims.Email != "foo@bar.com" {
		t.Errorf("Email = %q, want %q", claims.Email, "foo@bar.com")
	}
	if len(claims.Scopes) != 2 {
		t.Errorf("Scopes = %v, want two entries", claims.Scopes)
	}
}

func TestVerifyRejectsHS256SignedWithPublicMaterial(t *testing.T) {
	verifier, jwks := newVerifier(t)

	// The core algorithm-confusion attack. A verifier that reads `alg` from the
	// token instead of pinning RS256 would accept this.
	raw := jwks.MintHS256(t, map[string]any{"sub": "attacker"})
	legit := jwks.Mint(t, map[string]any{"sub": "attacker"})

	// Guard on the fixture, not on the verifier: the forgery must differ from a
	// legitimate token *only* in `alg`. If it also lacked a `kid`, key
	// resolution would bail before any algorithm comparison and this test would
	// pass for the wrong reason — it would prove "a token with no kid is
	// rejected", which says nothing about the RS256 pin.
	forgedKID, legitKID := protectedKeyID(t, raw), protectedKeyID(t, legit)
	if forgedKID == "" || forgedKID != legitKID {
		t.Fatalf("forged token kid = %q, want the legitimate token's kid %q: the forgery "+
			"must differ from a real token only in `alg`", forgedKID, legitKID)
	}
	if alg := protectedAlgorithm(t, raw); alg != "HS256" {
		t.Fatalf("forged token alg = %q, want HS256", alg)
	}

	_, err := verifier.Verify(t.Context(), raw)
	assertUnauthenticated(t, err,
		"Verify() accepted an HS256 token, want rejection: only RS256 is trusted")
}

// protectedKeyID and protectedAlgorithm read a compact JWS's protected header,
// so tests can assert on what was actually minted.
func protectedKeyID(t *testing.T, raw string) string {
	t.Helper()
	kid, _ := protectedHeaders(t, raw).KeyID()
	return kid
}

func protectedAlgorithm(t *testing.T, raw string) string {
	t.Helper()
	alg, ok := protectedHeaders(t, raw).Algorithm()
	if !ok {
		return ""
	}
	return alg.String()
}

func protectedHeaders(t *testing.T, raw string) jws.Headers {
	t.Helper()
	msg, err := jws.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("jws.Parse: %v", err)
	}
	sigs := msg.Signatures()
	if len(sigs) != 1 {
		t.Fatalf("got %d signatures, want 1", len(sigs))
	}
	return sigs[0].ProtectedHeaders()
}

// assertUnauthenticated asserts a Verify call failed *and* that the failure
// carries domain.ErrUnauthenticated. The sentinel is the entire contract the
// HTTP middleware keys on to answer 401 rather than 500, so asserting only
// `err != nil` would let a refactor that returns a bare fmt.Errorf keep every
// test green while turning every 401 into a 500.
func assertUnauthenticated(t *testing.T, err error, msg string) {
	t.Helper()
	if err == nil {
		t.Error(msg)
		return
	}
	if !errors.Is(err, domain.ErrUnauthenticated) {
		t.Errorf("errors.Is(err, domain.ErrUnauthenticated) = false, err = %v", err)
	}
}

func TestVerifyRejectsWrongIssuer(t *testing.T) {
	verifier, jwks := newVerifier(t)

	raw := jwks.Mint(t, map[string]any{"iss": "http://evil.example.com/"})

	_, err := verifier.Verify(t.Context(), raw)
	assertUnauthenticated(t, err, "Verify() accepted a token from another issuer, want rejection")
}

func TestVerifyRejectsIssuerTrailingSlashMismatch(t *testing.T) {
	verifier, jwks := newVerifier(t)

	// `iss` is matched exactly, so the near-miss that matters is not a different
	// host but the same one written differently. Inside Docker the API reaches
	// Hydra on an internal hostname while Hydra issues tokens under its public
	// URL, and the two spellings usually differ by exactly this trailing slash.
	nearMiss := strings.TrimSuffix(jwks.Issuer, "/")
	if nearMiss == jwks.Issuer {
		t.Fatalf("fixture issuer %q has no trailing slash to trim", jwks.Issuer)
	}
	raw := jwks.Mint(t, map[string]any{"iss": nearMiss})

	_, err := verifier.Verify(t.Context(), raw)
	assertUnauthenticated(t, err,
		"Verify() accepted an issuer differing only by a trailing slash, want rejection: iss is matched exactly")
}

func TestVerifyRejectsExpiredToken(t *testing.T) {
	verifier, jwks := newVerifier(t)

	raw := jwks.Mint(t, map[string]any{
		"exp": time.Now().Add(-2 * time.Hour).Unix(),
		"iat": time.Now().Add(-3 * time.Hour).Unix(),
	})

	_, err := verifier.Verify(t.Context(), raw)
	assertUnauthenticated(t, err, "Verify() accepted an expired token, want rejection")
}

func TestVerifyRejectsNotYetValidToken(t *testing.T) {
	verifier, jwks := newVerifier(t)

	// `nbf` well outside the 30s skew leeway, so this tests the claim and not
	// the tolerance.
	raw := jwks.Mint(t, map[string]any{
		"nbf": time.Now().Add(time.Hour).Unix(),
		"exp": time.Now().Add(2 * time.Hour).Unix(),
	})

	_, err := verifier.Verify(t.Context(), raw)
	assertUnauthenticated(t, err, "Verify() accepted a not-yet-valid token, want rejection")
}

func TestVerifyRejectsMissingSubject(t *testing.T) {
	verifier, jwks := newVerifier(t)

	raw := jwks.Mint(t, map[string]any{"sub": ""})

	// Without a subject there is no identity to resolve to a user row.
	_, err := verifier.Verify(t.Context(), raw)
	assertUnauthenticated(t, err, "Verify() accepted a token with no subject, want rejection")
}

func TestVerifyRejectsGarbage(t *testing.T) {
	verifier, _ := newVerifier(t)

	for _, raw := range []string{"", "not.a.jwt", "a.b.c"} {
		_, err := verifier.Verify(t.Context(), raw)
		assertUnauthenticated(t, err,
			fmt.Sprintf("Verify(%q) accepted malformed input, want rejection", raw))
	}
}

func TestNewVerifierFailsOnUnreachableJWKS(t *testing.T) {
	// The whole point of the eager fetch in NewVerifier: a misconfigured JWKS URL
	// must take the process down at boot, not turn every request into a 500.
	// Port 1 is reserved and nothing listens on it.
	verifier, err := auth.NewVerifier(t.Context(), "http://127.0.0.1:1/nope", "http://127.0.0.1:1/")
	if err == nil {
		t.Fatal("NewVerifier() succeeded against an unreachable JWKS URL, want an error at boot")
	}
	if verifier != nil {
		t.Errorf("NewVerifier() returned a non-nil Verifier alongside an error: %v", verifier)
	}
}

func TestVerifyRefetchesJWKSOnUnknownKeyID(t *testing.T) {
	verifier, jwks := newVerifier(t)

	// Baseline: the verifier has the original key cached and accepts it. This
	// must not consume the refetch budget — the kid resolves, so no refetch is
	// attempted.
	if _, err := verifier.Verify(t.Context(), jwks.Mint(t, nil)); err != nil {
		t.Fatalf("Verify() before rotation: %v", err)
	}

	// Hydra restarts with DSN=memory and comes back with a brand-new key under a
	// new kid. The verifier's cached set knows nothing about it, and the next
	// periodic background refresh is up to MaxInterval away.
	jwks.Rotate(t)
	raw := jwks.Mint(t, map[string]any{"sub": "after-rotation"})
	if got, want := protectedKeyID(t, raw), jwks.KeyID(t); got != want {
		t.Fatalf("rotated token kid = %q, want %q", got, want)
	}

	claims, err := verifier.Verify(t.Context(), raw)
	if err != nil {
		t.Fatalf("Verify() after key rotation = %v; want success: an unknown kid must "+
			"trigger an on-demand JWKS refetch rather than wait for the periodic refresh", err)
	}
	if claims.Subject != "after-rotation" {
		t.Errorf("Subject = %q, want %q", claims.Subject, "after-rotation")
	}
}

func TestVerifyRateLimitsJWKSRefetch(t *testing.T) {
	verifier, jwks := newVerifier(t)

	// Spend the refetch budget on a real rotation.
	jwks.Rotate(t)
	if _, err := verifier.Verify(t.Context(), jwks.Mint(t, nil)); err != nil {
		t.Fatalf("Verify() after first rotation: %v", err)
	}

	// A second unknown kid inside the same minute must NOT reach the JWKS again:
	// `kid` is attacker-controlled, so an unbounded refetch would let any caller
	// drive load onto Hydra. The cost is that a second rotation within the
	// window is not picked up until the guard expires.
	jwks.Rotate(t)
	_, err := verifier.Verify(t.Context(), jwks.Mint(t, nil))
	assertUnauthenticated(t, err,
		"Verify() refetched the JWKS twice inside minRefetchInterval, want the second refetch rate limited")
}
