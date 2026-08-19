package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/debankole/sbx/internal/auth"
	"github.com/debankole/sbx/internal/domain"
	"github.com/debankole/sbx/internal/transport/http/gen"
)

// AuthFlow is the transport's view of the OAuth client.
type AuthFlow interface {
	AuthorizeURL(ctx context.Context) (string, error)
	Exchange(ctx context.Context, code, state string) (auth.TokenSet, error)
	Refresh(ctx context.Context, refreshToken string) (auth.TokenSet, error)
}

// Provisioner verifies a token set and returns the corresponding user.
type Provisioner interface {
	ProvisionFromTokens(ctx context.Context, tokens auth.TokenSet) (domain.User, error)
}

func toTokenResponse(tokens auth.TokenSet, user domain.User) gen.TokenResponse {
	var refreshToken *string
	if tokens.RefreshToken != "" {
		refreshToken = &tokens.RefreshToken
	}
	return gen.TokenResponse{
		AccessToken:  tokens.AccessToken,
		TokenType:    tokens.TokenType,
		ExpiresIn:    tokens.ExpiresIn,
		RefreshToken: refreshToken,
		User:         toUserResponse(user),
	}
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	target, err := s.deps.Flow.AuthorizeURL(r.Context())
	if err != nil {
		WriteError(w, r, err)
		return
	}
	http.Redirect(w, r, target, http.StatusFound)
}

func (s *Server) handleAuthCallback(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()

	if providerErr := query.Get("error"); providerErr != "" {
		WriteError(w, r, fmt.Errorf("%w: authorization failed: %s: %s",
			domain.ErrInvalidArgument, providerErr, query.Get("error_description")))
		return
	}

	code, state := query.Get("code"), query.Get("state")
	if code == "" || state == "" {
		WriteError(w, r, fmt.Errorf("%w: code and state are required", domain.ErrInvalidArgument))
		return
	}

	tokens, err := s.deps.Flow.Exchange(r.Context(), code, state)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	user, err := s.deps.Provisioner.ProvisionFromTokens(r.Context(), tokens)
	if err != nil {
		WriteError(w, r, err)
		return
	}

	// JSON rather than a cookie redirect: a reviewer can paste the token
	// straight into curl, which is the point of this endpoint in a demo.
	WriteJSON(w, r, http.StatusOK, toTokenResponse(tokens, user))
}

func (s *Server) handleAuthRefresh(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		WriteError(w, r, fmt.Errorf("%w: malformed JSON body", domain.ErrInvalidArgument))
		return
	}
	if body.RefreshToken == "" {
		WriteError(w, r, fmt.Errorf("%w: refresh_token is required", domain.ErrInvalidArgument))
		return
	}

	tokens, err := s.deps.Flow.Refresh(r.Context(), body.RefreshToken)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	user, err := s.deps.Provisioner.ProvisionFromTokens(r.Context(), tokens)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	WriteJSON(w, r, http.StatusOK, toTokenResponse(tokens, user))
}
