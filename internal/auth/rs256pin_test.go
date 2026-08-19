package auth

// These tests exercise assertRS256 — the *second*, independent RS256 pin — in
// isolation, directly, without going through Verify.
//
// Why in isolation: through Verify the first pin (jwt.WithKeySet, which takes
// the signing algorithm from the JWKS key rather than from the token's `alg`
// header) already rejects every non-RS256 token, so no end-to-end test can ever
// fail because assertRS256 is broken. That is exactly how the layer went
// unexercised: gutting its body to `return nil` left the whole suite green.
// Calling it directly is the only way a test can hold it to its contract.

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/lestrrat-go/jwx/v3/jws"

	"github.com/debankole/sbx/internal/domain"
)

const pinTestKeyID = "pin-test-key"

// pinTestKeys returns an RSA signing key and an octet key, both carrying the
// same `kid`, so tokens signed with them differ only in `alg`.
func pinTestKeys(t *testing.T) (rsaKey, octetKey jwk.Key) {
	t.Helper()

	rawRSA, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	rsaKey, err = jwk.Import(rawRSA)
	if err != nil {
		t.Fatalf("import rsa key: %v", err)
	}
	if err := rsaKey.Set(jwk.KeyIDKey, pinTestKeyID); err != nil {
		t.Fatalf("set kid: %v", err)
	}

	octetKey, err = jwk.Import([]byte("public-material-as-hmac-secret"))
	if err != nil {
		t.Fatalf("import octet key: %v", err)
	}
	if err := octetKey.Set(jwk.KeyIDKey, pinTestKeyID); err != nil {
		t.Fatalf("set kid: %v", err)
	}
	return rsaKey, octetKey
}

func TestAssertRS256AcceptsRS256(t *testing.T) {
	rsaKey, _ := pinTestKeys(t)

	signed, err := jws.Sign([]byte(`{"sub":"someone"}`), jws.WithKey(jwa.RS256(), rsaKey))
	if err != nil {
		t.Fatalf("sign rs256: %v", err)
	}
	if err := assertRS256(string(signed)); err != nil {
		t.Fatalf("assertRS256 rejected a legitimate RS256 token: %v", err)
	}
}

func TestAssertRS256RejectsHS256(t *testing.T) {
	_, octetKey := pinTestKeys(t)

	signed, err := jws.Sign([]byte(`{"sub":"attacker"}`), jws.WithKey(jwa.HS256(), octetKey))
	if err != nil {
		t.Fatalf("sign hs256: %v", err)
	}
	// Sanity check on the fixture itself: the forgery must carry a `kid`, or
	// this test would be proving "no kid is rejected" instead of "not RS256 is
	// rejected".
	if kid := signedKeyID(t, string(signed)); kid != pinTestKeyID {
		t.Fatalf("forged token kid = %q, want %q", kid, pinTestKeyID)
	}

	err = assertRS256(string(signed))
	if err == nil {
		t.Fatal("assertRS256 accepted an HS256 token, want rejection: only RS256 is trusted")
	}
	if !errors.Is(err, domain.ErrUnauthenticated) {
		t.Errorf("errors.Is(err, domain.ErrUnauthenticated) = false, err = %v", err)
	}
}

func TestAssertRS256RejectsAlgNone(t *testing.T) {
	// jws.Sign refuses to produce `alg: none`, so hand-build it: a `kid`-bearing
	// header, a payload, and an empty signature.
	enc := base64.RawURLEncoding.EncodeToString
	raw := strings.Join([]string{
		enc([]byte(`{"alg":"none","typ":"JWT","kid":"` + pinTestKeyID + `"}`)),
		enc([]byte(`{"sub":"attacker"}`)),
		"",
	}, ".")

	err := assertRS256(raw)
	if err == nil {
		t.Fatal("assertRS256 accepted an alg:none token, want rejection")
	}
	if !errors.Is(err, domain.ErrUnauthenticated) {
		t.Errorf("errors.Is(err, domain.ErrUnauthenticated) = false, err = %v", err)
	}
}

func TestAssertRS256RejectsMalformed(t *testing.T) {
	for _, raw := range []string{"", "not.a.jwt", "a.b.c"} {
		err := assertRS256(raw)
		if err == nil {
			t.Errorf("assertRS256(%q) accepted malformed input, want rejection", raw)
			continue
		}
		if !errors.Is(err, domain.ErrUnauthenticated) {
			t.Errorf("assertRS256(%q): errors.Is(err, domain.ErrUnauthenticated) = false, err = %v", raw, err)
		}
	}
}

// signedKeyID reads the `kid` out of a compact JWS's protected header.
func signedKeyID(t *testing.T, raw string) string {
	t.Helper()

	msg, err := jws.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("jws.Parse: %v", err)
	}
	sigs := msg.Signatures()
	if len(sigs) != 1 {
		t.Fatalf("got %d signatures, want 1", len(sigs))
	}
	kid, ok := sigs[0].ProtectedHeaders().KeyID()
	if !ok {
		return ""
	}
	return kid
}
