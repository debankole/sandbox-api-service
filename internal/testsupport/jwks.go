package testsupport

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/lestrrat-go/jwx/v3/jwt"
)

// JWKSServer mints RSA-signed tokens and serves the matching public key set, so
// token verification can be tested without Hydra running.
type JWKSServer struct {
	URL    string
	Issuer string

	server *httptest.Server

	mu      sync.RWMutex
	private jwk.Key
	public  jwk.Key
	set     jwk.Set
	keySeq  int
}

func NewJWKSServer(t *testing.T) *JWKSServer {
	t.Helper()

	js := &JWKSServer{}
	private, public := newSigningKey(t, 1)
	set := jwk.NewSet()
	if err := set.AddKey(public); err != nil {
		t.Fatalf("add key to set: %v", err)
	}
	js.private, js.public, js.set, js.keySeq = private, public, set, 1

	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/jwks.json", func(w http.ResponseWriter, _ *http.Request) {
		js.mu.RLock()
		current := js.set
		js.mu.RUnlock()

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(current); err != nil {
			t.Errorf("encode jwks: %v", err)
		}
	})
	server := httptest.NewServer(mux)

	js.server = server
	js.URL = server.URL + "/.well-known/jwks.json"
	js.Issuer = server.URL + "/"
	t.Cleanup(js.Close)
	return js
}

func newSigningKey(t *testing.T, seq int) (private, public jwk.Key) {
	t.Helper()

	raw, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	private, err = jwk.Import(raw)
	if err != nil {
		t.Fatalf("import private key: %v", err)
	}
	if err := private.Set(jwk.KeyIDKey, fmt.Sprintf("test-key-%d", seq)); err != nil {
		t.Fatalf("set kid: %v", err)
	}
	if err := private.Set(jwk.AlgorithmKey, jwa.RS256()); err != nil {
		t.Fatalf("set alg: %v", err)
	}
	public, err = jwk.PublicKeyOf(private)
	if err != nil {
		t.Fatalf("derive public key: %v", err)
	}
	return private, public
}

// Rotate replaces the served key set with a freshly generated.
func (j *JWKSServer) Rotate(t *testing.T) {
	t.Helper()

	j.mu.Lock()
	defer j.mu.Unlock()

	j.keySeq++
	private, public := newSigningKey(t, j.keySeq)
	set := jwk.NewSet()
	if err := set.AddKey(public); err != nil {
		t.Fatalf("add key to set: %v", err)
	}
	j.private, j.public, j.set = private, public, set
}

// KeyID returns the `kid` of the key currently used for signing.
func (j *JWKSServer) KeyID(t *testing.T) string {
	t.Helper()

	j.mu.RLock()
	defer j.mu.RUnlock()

	kid, ok := j.private.KeyID()
	if !ok {
		t.Fatal("signing key has no kid")
	}
	return kid
}

func (j *JWKSServer) Close() { j.server.Close() }

// Mint signs a token with the server's RSA key.
func (j *JWKSServer) Mint(t *testing.T, claims map[string]any) string {
	t.Helper()

	builder := jwt.NewBuilder().
		Issuer(j.Issuer).
		Subject("test-subject").
		IssuedAt(time.Now()).
		Expiration(time.Now().Add(time.Hour))

	token, err := builder.Build()
	if err != nil {
		t.Fatalf("build token: %v", err)
	}
	for key, value := range claims {
		if err := token.Set(key, value); err != nil {
			t.Fatalf("set claim %s: %v", key, err)
		}
	}

	j.mu.RLock()
	signingKey := j.private
	j.mu.RUnlock()

	signed, err := jwt.Sign(token, jwt.WithKey(jwa.RS256(), signingKey))
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return string(signed)
}

// MintHS256 mints the algorithm-confusion forgery.
func (j *JWKSServer) MintHS256(t *testing.T, claims map[string]any) string {
	t.Helper()

	builder := jwt.NewBuilder().
		Issuer(j.Issuer).
		Subject("attacker").
		IssuedAt(time.Now()).
		Expiration(time.Now().Add(time.Hour))
	token, err := builder.Build()
	if err != nil {
		t.Fatalf("build token: %v", err)
	}
	for key, value := range claims {
		if err := token.Set(key, value); err != nil {
			t.Fatalf("set claim %s: %v", key, err)
		}
	}

	signed, err := jwt.Sign(token, jwt.WithKey(jwa.HS256(), j.hmacKeyFromPublicMaterial(t)))
	if err != nil {
		t.Fatalf("sign hs256 token: %v", err)
	}
	return string(signed)
}

func (j *JWKSServer) hmacKeyFromPublicMaterial(t *testing.T) jwk.Key {
	t.Helper()

	j.mu.RLock()
	publicKey := j.public
	j.mu.RUnlock()

	var pub rsa.PublicKey
	if err := jwk.Export(publicKey, &pub); err != nil {
		t.Fatalf("export public key: %v", err)
	}
	der, err := x509.MarshalPKIXPublicKey(&pub)
	if err != nil {
		t.Fatalf("marshal public key: %v", err)
	}
	secret, err := jwk.Import(der)
	if err != nil {
		t.Fatalf("import hmac secret: %v", err)
	}
	kid, ok := publicKey.KeyID()
	if !ok {
		t.Fatal("public key has no kid")
	}
	if err := secret.Set(jwk.KeyIDKey, kid); err != nil {
		t.Fatalf("set kid on hmac secret: %v", err)
	}
	return secret
}
