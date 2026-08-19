package auth

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/debankole/sbx/internal/domain"
)

// UserProvisioner writes the user row.
type UserProvisioner interface {
	UpsertUser(ctx context.Context, subject, email string) (domain.User, error)
}

// ProvisioningService turns a fresh token set into a provisioned user.
type ProvisioningService struct {
	verifier *Verifier
	users    UserProvisioner
}

func NewProvisioningService(verifier *Verifier, users UserProvisioner) *ProvisioningService {
	return &ProvisioningService{verifier: verifier, users: users}
}

// ProvisionFromTokens verifies the tokens and upserts the user keyed on the
// Hydra subject.
func (s *ProvisioningService) ProvisionFromTokens(ctx context.Context, tokens TokenSet) (domain.User, error) {
	accessClaims, err := s.verifier.Verify(ctx, tokens.AccessToken)
	if err != nil {
		slog.ErrorContext(ctx, "provisioning: access token failed verification", "error", err)
		return domain.User{}, fmt.Errorf("%w: access token failed verification", domain.ErrUnauthenticated)
	}

	var idClaims Claims
	if tokens.IDToken != "" {
		if verified, err := s.verifier.Verify(ctx, tokens.IDToken); err == nil {
			idClaims = verified
		} else {
			slog.DebugContext(ctx, "provisioning: id_token failed verification, using access-token claims only",
				"error", err)
		}
	}

	email := ResolveEmail(accessClaims, idClaims, accessClaims.Subject)
	user, err := s.users.UpsertUser(ctx, accessClaims.Subject, email)
	if err != nil {
		return domain.User{}, err
	}
	return user, nil
}

// ResolveEmail picks the best available address for a user. The chain exists
// because users.email is NOT NULL UNIQUE and is the key used to add members,
// while the identity provider may not supply one.
func ResolveEmail(accessClaims, idClaims Claims, subject string) string {
	if email := strings.TrimSpace(idClaims.Email); email != "" {
		return strings.ToLower(email)
	}
	if email := strings.TrimSpace(accessClaims.Email); email != "" {
		return strings.ToLower(email)
	}
	if strings.Contains(subject, "@") {
		return strings.ToLower(subject)
	}
	return strings.ToLower(subject) + "@users.noreply.local"
}
