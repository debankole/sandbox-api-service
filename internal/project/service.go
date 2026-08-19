// Package project holds project and membership use cases.
package project

import (
	"context"
	"fmt"
	"net/mail"
	"strings"

	"github.com/google/uuid"

	"github.com/debankole/sbx/internal/domain"
)

const maxProjectNameLen = 200

// Store is the persistence this package needs.
type Store interface {
	CreateProject(ctx context.Context, name string, creator uuid.UUID) (domain.Project, error)
	ListProjectsForUser(ctx context.Context, userID uuid.UUID, page domain.Page) ([]domain.Project, error)
	ProjectForMember(ctx context.Context, projectID, userID uuid.UUID) (domain.Project, error)
	PlanForProject(ctx context.Context, projectID uuid.UUID) (domain.Plan, error)

	UserByEmail(ctx context.Context, email string) (domain.User, error)
	AddMember(ctx context.Context, projectID, userID uuid.UUID) (bool, error)
	ListMembers(ctx context.Context, projectID uuid.UUID, page domain.Page) ([]domain.ProjectMember, error)
	IsMember(ctx context.Context, projectID, userID uuid.UUID) (bool, error)
	ProjectForSandbox(ctx context.Context, sandboxID, userID uuid.UUID) (uuid.UUID, error)
}

type Service struct {
	store Store
}

func NewService(store Store) *Service {
	return &Service{store: store}
}

// Create makes a project with the caller as its first member.
func (s *Service) Create(ctx context.Context, principal domain.Principal, name string) (domain.Project, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return domain.Project{}, fmt.Errorf("%w: name is required", domain.ErrInvalidArgument)
	}
	if len(name) > maxProjectNameLen {
		return domain.Project{}, fmt.Errorf("%w: name must be at most %d characters",
			domain.ErrInvalidArgument, maxProjectNameLen)
	}
	return s.store.CreateProject(ctx, name, principal.UserID)
}

func (s *Service) List(ctx context.Context, principal domain.Principal, page domain.Page) ([]domain.Project, error) {
	return s.store.ListProjectsForUser(ctx, principal.UserID, page)
}

// Get returns a project and its effective limits. Membership is enforced by the
// query, so a non-member is indistinguishable from a missing project.
func (s *Service) Get(ctx context.Context, principal domain.Principal, projectID uuid.UUID) (domain.Project, domain.Plan, error) {
	proj, err := s.store.ProjectForMember(ctx, projectID, principal.UserID)
	if err != nil {
		return domain.Project{}, domain.Plan{}, err
	}
	plan, err := s.store.PlanForProject(ctx, projectID)
	if err != nil {
		return domain.Project{}, domain.Plan{}, err
	}
	return proj, plan, nil
}

// AddMember grants another user full access to the project.
func (s *Service) AddMember(ctx context.Context, principal domain.Principal, projectID uuid.UUID, email string) (domain.User, bool, error) {
	email = strings.TrimSpace(strings.ToLower(email))
	if email == "" {
		return domain.User{}, false, fmt.Errorf("%w: email is required", domain.ErrInvalidArgument)
	}
	if _, err := mail.ParseAddress(email); err != nil {
		return domain.User{}, false, fmt.Errorf("%w: email is not a valid address", domain.ErrInvalidArgument)
	}

	if _, err := s.store.ProjectForMember(ctx, projectID, principal.UserID); err != nil {
		return domain.User{}, false, err
	}

	invitee, err := s.store.UserByEmail(ctx, email)
	if err != nil {
		return domain.User{}, false, err
	}

	created, err := s.store.AddMember(ctx, projectID, invitee.ID)
	if err != nil {
		return domain.User{}, false, err
	}
	return invitee, created, nil
}

func (s *Service) ListMembers(ctx context.Context, principal domain.Principal, projectID uuid.UUID, page domain.Page) ([]domain.ProjectMember, error) {
	if _, err := s.store.ProjectForMember(ctx, projectID, principal.UserID); err != nil {
		return nil, err
	}
	return s.store.ListMembers(ctx, projectID, page)
}

func (s *Service) IsMember(ctx context.Context, projectID, userID uuid.UUID) (bool, error) {
	return s.store.IsMember(ctx, projectID, userID)
}

func (s *Service) ProjectForSandbox(ctx context.Context, sandboxID, userID uuid.UUID) (uuid.UUID, error) {
	return s.store.ProjectForSandbox(ctx, sandboxID, userID)
}
