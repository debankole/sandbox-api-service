// Package auth implements the client side of the OAuth2 authorization-code flow
// and validates Hydra-issued access tokens.
package auth

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/lestrrat-go/httprc/v3"
	"github.com/lestrrat-go/httprc/v3/errsink"
	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/lestrrat-go/jwx/v3/jws"
	"github.com/lestrrat-go/jwx/v3/jwt"

	"github.com/debankole/sbx/internal/domain"
)

const minRefetchInterval = time.Minute

const bootFetchTimeout = 10 * time.Second

// Claims is the subset of a verified token this service acts on.
type Claims struct {
	Subject string
	Email   string
	Scopes  []string
}

// Verifier validates RS256 tokens against a cached, auto-refreshing JWKS.
// Verification is local.
type Verifier struct {
	cache   *jwk.Cache
	jwksURL string
	issuer  string

	refetchMu   sync.Mutex
	lastRefetch time.Time
}

// NewVerifier fetches the key set once so a misconfigured JWKS URL fails at
// boot rather than on the first request.
func NewVerifier(ctx context.Context, jwksURL, issuer string) (*Verifier, error) {
	cache, err := jwk.NewCache(ctx, httprc.NewClient(
		httprc.WithErrorSink(errsink.NewSlog(slog.Default())),
	))
	if err != nil {
		return nil, fmt.Errorf("create jwk cache: %w", err)
	}
	if err := cache.Register(ctx, jwksURL,
		jwk.WithMinInterval(minRefetchInterval),
		jwk.WithMaxInterval(15*time.Minute),
		jwk.WithWaitReady(false),
	); err != nil {
		return nil, fmt.Errorf("register jwks url: %w", err)
	}
	bootCtx, cancel := context.WithTimeout(ctx, bootFetchTimeout)
	defer cancel()
	if _, err := cache.Refresh(bootCtx, jwksURL); err != nil {
		_ = cache.Unregister(ctx, jwksURL)
		return nil, fmt.Errorf("fetch jwks from %s: %w", jwksURL, err)
	}
	return &Verifier{cache: cache, jwksURL: jwksURL, issuer: issuer}, nil
}

// Verify parses and validates raw as a Hydra-issued access token.
func (v *Verifier) Verify(ctx context.Context, raw string) (Claims, error) {
	if strings.TrimSpace(raw) == "" {
		return Claims{}, fmt.Errorf("%w: empty token", domain.ErrUnauthenticated)
	}

	set, err := v.cache.Lookup(ctx, v.jwksURL)
	if err != nil {
		return Claims{}, fmt.Errorf("lookup jwks: %w", err)
	}

	token, err := v.parse(set, raw)
	if err != nil {
		if fresh, ok := v.refetchForUnknownKeyID(ctx, raw, set); ok {
			token, err = v.parse(fresh, raw)
		}
	}
	if err != nil {
		return Claims{}, fmt.Errorf("%w: %s", domain.ErrUnauthenticated, err.Error())
	}
	if err := assertRS256(raw); err != nil {
		return Claims{}, err
	}

	var subject string
	if err := token.Get("sub", &subject); err != nil || strings.TrimSpace(subject) == "" {
		return Claims{}, fmt.Errorf("%w: token has no subject", domain.ErrUnauthenticated)
	}

	claims := Claims{Subject: subject}
	var email string
	if err := token.Get("email", &email); err == nil {
		claims.Email = email
	}
	claims.Scopes = extractScopes(token)
	return claims, nil
}

// parse verifies raw's signature against set and validates its claims.
func (v *Verifier) parse(set jwk.Set, raw string) (jwt.Token, error) {
	return jwt.Parse([]byte(raw),
		jwt.WithKeySet(set, jws.WithInferAlgorithmFromKey(false), jws.WithUseDefault(false)),
		jwt.WithVerify(true),
		jwt.WithValidate(true),
		jwt.WithIssuer(v.issuer),
		jwt.WithAcceptableSkew(30*time.Second),
	)
}

func (v *Verifier) refetchForUnknownKeyID(ctx context.Context, raw string, set jwk.Set) (jwk.Set, bool) {
	kid, ok := keyIDOf(raw)
	if !ok || kid == "" {
		return nil, false
	}
	if _, found := set.LookupKeyID(kid); found {
		return nil, false
	}

	v.refetchMu.Lock()
	defer v.refetchMu.Unlock()
	if time.Since(v.lastRefetch) < minRefetchInterval {
		return nil, false
	}
	v.lastRefetch = time.Now()

	fresh, err := v.cache.Refresh(ctx, v.jwksURL)
	if err != nil {
		slog.Default().WarnContext(ctx, "jwks refetch after unknown key id failed",
			"jwks_url", v.jwksURL, "kid", kid, "error", err)
		return nil, false
	}
	return fresh, true
}

func keyIDOf(raw string) (string, bool) {
	msg, err := jws.Parse([]byte(raw))
	if err != nil {
		return "", false
	}
	for _, sig := range msg.Signatures() {
		if kid, ok := sig.ProtectedHeaders().KeyID(); ok {
			return kid, true
		}
	}
	return "", false
}

func assertRS256(raw string) error {
	msg, err := jws.Parse([]byte(raw))
	if err != nil {
		return fmt.Errorf("%w: malformed token", domain.ErrUnauthenticated)
	}
	for _, sig := range msg.Signatures() {
		alg, ok := sig.ProtectedHeaders().Algorithm()
		if !ok || alg != jwa.RS256() {
			return fmt.Errorf("%w: unsupported signing algorithm", domain.ErrUnauthenticated)
		}
	}
	return nil
}

func extractScopes(token jwt.Token) []string {
	var raw any
	if err := token.Get("scp", &raw); err == nil {
		if items, ok := raw.([]any); ok {
			scopes := make([]string, 0, len(items))
			for _, item := range items {
				if s, ok := item.(string); ok && s != "" {
					scopes = append(scopes, s)
				}
			}
			if len(scopes) > 0 {
				return scopes
			}
		}
	}
	return nil
}
