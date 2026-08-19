package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/debankole/sbx/internal/domain"
)

const stateTTL = 10 * time.Minute

// StateStore parks the PKCE verifier for an in-flight flow, keyed by the state
// parameter. Take must be single-use.
type StateStore interface {
	Put(ctx context.Context, state, verifier string, ttl time.Duration) error
	Take(ctx context.Context, state string) (string, error)
}

type FlowConfig struct {
	AuthorizeURL string
	TokenURL     string
	ClientID     string
	ClientSecret string
	RedirectURL  string
}

type TokenSet struct {
	AccessToken  string
	RefreshToken string
	IDToken      string
	TokenType    string
	ExpiresIn    int
}

type Flow struct {
	cfg    FlowConfig
	states StateStore
	client *http.Client
}

func NewFlow(cfg FlowConfig, states StateStore, client *http.Client) *Flow {
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	return &Flow{cfg: cfg, states: states, client: client}
}

// AuthorizeURL mints a state and PKCE pair, parks the verifier, and returns the
// URL to redirect the browser to.
func (f *Flow) AuthorizeURL(ctx context.Context) (string, error) {
	state, err := randomToken(32)
	if err != nil {
		return "", fmt.Errorf("generate state: %w", err)
	}
	verifier, err := randomToken(64)
	if err != nil {
		return "", fmt.Errorf("generate pkce verifier: %w", err)
	}
	if err := f.states.Put(ctx, state, verifier, stateTTL); err != nil {
		return "", err
	}

	digest := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(digest[:])

	params := url.Values{
		"response_type":         {"code"},
		"client_id":             {f.cfg.ClientID},
		"redirect_uri":          {f.cfg.RedirectURL},
		"scope":                 {"openid offline"},
		"state":                 {state},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
	}

	separator := "?"
	if strings.Contains(f.cfg.AuthorizeURL, "?") {
		separator = "&"
	}
	return f.cfg.AuthorizeURL + separator + params.Encode(), nil
}

// Exchange consumes the state, then trades the code for tokens.
func (f *Flow) Exchange(ctx context.Context, code, state string) (TokenSet, error) {
	verifier, err := f.states.Take(ctx, state)
	if err != nil {
		return TokenSet{}, err
	}
	return f.postToken(ctx, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {f.cfg.RedirectURL},
		"code_verifier": {verifier},
	})
}

// Refresh trades a refresh token for a new pair.
func (f *Flow) Refresh(ctx context.Context, refreshToken string) (TokenSet, error) {
	if strings.TrimSpace(refreshToken) == "" {
		return TokenSet{}, fmt.Errorf("%w: refresh_token is required", domain.ErrInvalidArgument)
	}
	return f.postToken(ctx, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
	})
}

func (f *Flow) postToken(ctx context.Context, form url.Values) (TokenSet, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.cfg.TokenURL,
		strings.NewReader(form.Encode()))
	if err != nil {
		return TokenSet{}, fmt.Errorf("build token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(f.cfg.ClientID, f.cfg.ClientSecret)

	resp, err := f.client.Do(req)
	if err != nil {
		return TokenSet{}, fmt.Errorf("call token endpoint: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return TokenSet{}, fmt.Errorf("read token response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		var oauthErr struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
		}
		if err := json.Unmarshal(body, &oauthErr); err == nil && oauthErr.Error != "" {
			return TokenSet{}, fmt.Errorf("%w: token endpoint returned %s: %s",
				domain.ErrInvalidArgument, oauthErr.Error, oauthErr.Description)
		}
		if resp.StatusCode >= 400 && resp.StatusCode < 500 {
			return TokenSet{}, fmt.Errorf("%w: token endpoint returned status %d",
				domain.ErrInvalidArgument, resp.StatusCode)
		}
		return TokenSet{}, fmt.Errorf("token endpoint returned status %d", resp.StatusCode)
	}

	var payload struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		IDToken      string `json:"id_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return TokenSet{}, fmt.Errorf("decode token response: %w", err)
	}
	if payload.AccessToken == "" {
		return TokenSet{}, fmt.Errorf("token endpoint returned no access_token")
	}

	return TokenSet{
		AccessToken:  payload.AccessToken,
		RefreshToken: payload.RefreshToken,
		IDToken:      payload.IDToken,
		TokenType:    payload.TokenType,
		ExpiresIn:    payload.ExpiresIn,
	}, nil
}

func randomToken(byteLen int) (string, error) {
	buf := make([]byte, byteLen)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
