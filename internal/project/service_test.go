package project_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/debankole/sbx/internal/domain"
	"github.com/debankole/sbx/internal/project"
)

type fakeStore struct {
	created     domain.Project
	createdName string
	creator     uuid.UUID
	createErr   error

	listed    []domain.Project
	listedFor uuid.UUID

	got    domain.Project
	getErr error
	plan   domain.Plan
}

func (f *fakeStore) CreateProject(_ context.Context, name string, creator uuid.UUID) (domain.Project, error) {
	f.createdName, f.creator = name, creator
	return f.created, f.createErr
}

func (f *fakeStore) ListProjectsForUser(_ context.Context, userID uuid.UUID, _ domain.Page) ([]domain.Project, error) {
	f.listedFor = userID
	return f.listed, nil
}

func (f *fakeStore) ProjectForMember(context.Context, uuid.UUID, uuid.UUID) (domain.Project, error) {
	return f.got, f.getErr
}

func (f *fakeStore) PlanForProject(context.Context, uuid.UUID) (domain.Plan, error) {
	return f.plan, nil
}

func (f *fakeStore) UserByEmail(context.Context, string) (domain.User, error) {
	return domain.User{}, nil
}

func (f *fakeStore) AddMember(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return false, nil
}

func (f *fakeStore) ListMembers(context.Context, uuid.UUID, domain.Page) ([]domain.ProjectMember, error) {
	return nil, nil
}

func (f *fakeStore) IsMember(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return false, nil
}

func (f *fakeStore) ProjectForSandbox(context.Context, uuid.UUID, uuid.UUID) (uuid.UUID, error) {
	return uuid.Nil, nil
}

func TestCreateTrimsAndValidatesName(t *testing.T) {
	store := &fakeStore{created: domain.Project{ID: uuid.New(), Name: "demo"}}
	svc := project.NewService(store)
	principal := domain.Principal{UserID: uuid.New()}

	if _, err := svc.Create(context.Background(), principal, "  demo  "); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if store.createdName != "demo" {
		t.Errorf("name = %q, want trimmed %q", store.createdName, "demo")
	}
	if store.creator != principal.UserID {
		t.Errorf("creator = %v, want the caller %v", store.creator, principal.UserID)
	}

	for _, name := range []string{"", "   ", strings.Repeat("x", 201)} {
		if _, err := svc.Create(context.Background(), principal, name); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("Create(%q) = %v, want ErrInvalidArgument", name, err)
		}
	}
}

func TestListScopesToTheCaller(t *testing.T) {
	store := &fakeStore{listed: []domain.Project{{ID: uuid.New()}}}
	svc := project.NewService(store)
	principal := domain.Principal{UserID: uuid.New()}

	got, err := svc.List(context.Background(), principal, domain.Page{Limit: 50})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 {
		t.Errorf("len = %d, want 1", len(got))
	}
	// A listing must never be able to return another user's projects.
	if store.listedFor != principal.UserID {
		t.Errorf("listed for %v, want %v", store.listedFor, principal.UserID)
	}
}

func TestGetPropagatesNotFoundForNonMembers(t *testing.T) {
	store := &fakeStore{getErr: domain.ErrNotFound}
	svc := project.NewService(store)

	_, _, err := svc.Get(context.Background(), domain.Principal{UserID: uuid.New()}, uuid.New())
	if !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Get = %v, want ErrNotFound", err)
	}
}

func TestGetReturnsProjectWithItsPlan(t *testing.T) {
	wantPlan := domain.Plan{ID: "free", MaxConcurrentSandboxes: 3, RequestsPerMinute: 60, Burst: 30}
	store := &fakeStore{
		got:  domain.Project{ID: uuid.New(), PlanID: "free"},
		plan: wantPlan,
	}
	svc := project.NewService(store)

	_, plan, err := svc.Get(context.Background(), domain.Principal{UserID: uuid.New()}, uuid.New())
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if plan != wantPlan {
		t.Errorf("plan = %+v, want %+v", plan, wantPlan)
	}
}
