package httpapi

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"github.com/debankole/sbx/internal/domain"
	"github.com/debankole/sbx/internal/transport/http/gen"
)

// UserReader is the transport layer's view of user reads.
type UserReader interface {
	UserByID(ctx context.Context, id uuid.UUID) (domain.User, error)
}

func toUserResponse(u domain.User) gen.User {
	return gen.User{Id: u.ID, Email: u.Email, CreatedAt: u.CreatedAt}
}

func (s *Server) handleGetMe(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok {
		WriteError(w, r, domain.ErrUnauthenticated)
		return
	}
	user, err := s.deps.Users.UserByID(r.Context(), principal.UserID)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	WriteJSON(w, r, http.StatusOK, toUserResponse(user))
}
