// Package sandbox holds sandbox use cases, including quota enforcement.
package sandbox

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/debankole/sbx/internal/domain"
)

const maxTemplateLen = 200

type CreateArg struct {
	ProjectID uuid.UUID
	CreatedBy uuid.UUID
	Template  string
	Metadata  json.RawMessage
}

type ListArg struct {
	ProjectID uuid.UUID
	State     *domain.SandboxState
	Page      domain.Page
}

// Store is the persistence this package needs.
type Store interface {
	CreateWithQuota(ctx context.Context, arg CreateArg) (domain.Sandbox, error)
	ListByProject(ctx context.Context, arg ListArg) ([]domain.Sandbox, error)
	Stop(ctx context.Context, sandboxID, userID uuid.UUID) (domain.Sandbox, error)
}

type Service struct {
	store Store
}

func NewService(store Store) *Service {
	return &Service{store: store}
}

// Create records a running sandbox. Membership has already been proven by the
// middleware; this validates input and delegates the quota-guarded write.
func (s *Service) Create(ctx context.Context, principal domain.Principal, projectID uuid.UUID, template string, metadata json.RawMessage) (domain.Sandbox, error) {
	template = strings.TrimSpace(template)
	if template == "" {
		template = domain.DefaultTemplate
	}
	if len(template) > maxTemplateLen {
		return domain.Sandbox{}, fmt.Errorf("%w: template must be at most %d characters",
			domain.ErrInvalidArgument, maxTemplateLen)
	}

	if err := domain.ValidateMetadata(metadata); err != nil {
		return domain.Sandbox{}, err
	}
	if len(metadata) == 0 {
		metadata = json.RawMessage(`{}`)
	}

	return s.store.CreateWithQuota(ctx, CreateArg{
		ProjectID: projectID,
		CreatedBy: principal.UserID,
		Template:  template,
		Metadata:  metadata,
	})
}

func (s *Service) List(ctx context.Context, projectID uuid.UUID, state *domain.SandboxState, page domain.Page) ([]domain.Sandbox, error) {
	if state != nil && *state != domain.SandboxRunning && *state != domain.SandboxStopped {
		return nil, fmt.Errorf("%w: state must be running or stopped", domain.ErrInvalidArgument)
	}
	return s.store.ListByProject(ctx, ListArg{ProjectID: projectID, State: state, Page: page})
}

// Stop transitions a sandbox to stopped. Idempotent.
func (s *Service) Stop(ctx context.Context, principal domain.Principal, sandboxID uuid.UUID) (domain.Sandbox, error) {
	return s.store.Stop(ctx, sandboxID, principal.UserID)
}
