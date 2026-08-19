package project_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/debankole/sbx/internal/domain"
	"github.com/debankole/sbx/internal/project"
)

type memberStore struct {
	fakeStore

	byEmail    domain.User
	byEmailErr error

	addedProject uuid.UUID
	addedUser    uuid.UUID
	addedNew     bool

	members []domain.ProjectMember
}

func (m *memberStore) UserByEmail(context.Context, string) (domain.User, error) {
	return m.byEmail, m.byEmailErr
}

func (m *memberStore) AddMember(_ context.Context, projectID, userID uuid.UUID) (bool, error) {
	m.addedProject, m.addedUser = projectID, userID
	return m.addedNew, nil
}

func (m *memberStore) ListMembers(context.Context, uuid.UUID, domain.Page) ([]domain.ProjectMember, error) {
	return m.members, nil
}

func (m *memberStore) IsMember(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return true, nil
}

func (m *memberStore) ProjectForSandbox(context.Context, uuid.UUID, uuid.UUID) (uuid.UUID, error) {
	return uuid.Nil, nil
}

func TestAddMemberRequiresCallerToBeAMember(t *testing.T) {
	store := &memberStore{}
	store.getErr = domain.ErrNotFound // caller is not a member of the project
	svc := project.NewService(store)

	_, _, err := svc.AddMember(context.Background(),
		domain.Principal{UserID: uuid.New()}, uuid.New(), "new@example.com")
	if !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("AddMember = %v, want ErrNotFound for a non-member caller", err)
	}
}

func TestAddMemberRequiresAnExistingUser(t *testing.T) {
	store := &memberStore{byEmailErr: domain.ErrNotFound}
	store.got = domain.Project{ID: uuid.New()}
	svc := project.NewService(store)

	// There is no invite flow: the invitee must already have signed in once.
	_, _, err := svc.AddMember(context.Background(),
		domain.Principal{UserID: uuid.New()}, uuid.New(), "ghost@example.com")
	if !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("AddMember = %v, want ErrNotFound for an unknown email", err)
	}
}

func TestAddMemberReportsWhetherItWasNew(t *testing.T) {
	invitee := domain.User{ID: uuid.New(), Email: "new@example.com"}
	projectID := uuid.New()
	store := &memberStore{byEmail: invitee, addedNew: true}
	store.got = domain.Project{ID: projectID}
	svc := project.NewService(store)

	user, created, err := svc.AddMember(context.Background(),
		domain.Principal{UserID: uuid.New()}, projectID, "new@example.com")
	if err != nil {
		t.Fatalf("AddMember: %v", err)
	}
	if !created {
		t.Error("created = false, want true so the handler answers 201")
	}
	if user.ID != invitee.ID {
		t.Errorf("user = %v, want the invitee %v", user.ID, invitee.ID)
	}
	if store.addedProject != projectID || store.addedUser != invitee.ID {
		t.Errorf("added %v to %v, want %v to %v", store.addedUser, store.addedProject, invitee.ID, projectID)
	}

	// Re-adding must be idempotent, reported as 200 rather than an error: a
	// client retrying a share should not see a failure.
	store.addedNew = false
	_, created, err = svc.AddMember(context.Background(),
		domain.Principal{UserID: uuid.New()}, projectID, "new@example.com")
	if err != nil {
		t.Fatalf("repeat AddMember: %v", err)
	}
	if created {
		t.Error("created = true on repeat, want false")
	}
}

func TestAddMemberValidatesEmail(t *testing.T) {
	store := &memberStore{}
	store.got = domain.Project{ID: uuid.New()}
	svc := project.NewService(store)

	for _, email := range []string{"", "   ", "not-an-email"} {
		if _, _, err := svc.AddMember(context.Background(),
			domain.Principal{UserID: uuid.New()}, uuid.New(), email); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("AddMember(%q) = %v, want ErrInvalidArgument", email, err)
		}
	}
}
