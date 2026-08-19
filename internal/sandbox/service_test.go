package sandbox_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/debankole/sbx/internal/domain"
	"github.com/debankole/sbx/internal/sandbox"
)

type fakeStore struct {
	createArg sandbox.CreateArg
	created   domain.Sandbox
	createErr error

	listArg sandbox.ListArg
	listed  []domain.Sandbox

	stopped domain.Sandbox
	stopErr error
}

func (f *fakeStore) CreateWithQuota(_ context.Context, arg sandbox.CreateArg) (domain.Sandbox, error) {
	f.createArg = arg
	return f.created, f.createErr
}

func (f *fakeStore) ListByProject(_ context.Context, arg sandbox.ListArg) ([]domain.Sandbox, error) {
	f.listArg = arg
	return f.listed, nil
}

func (f *fakeStore) Stop(context.Context, uuid.UUID, uuid.UUID) (domain.Sandbox, error) {
	return f.stopped, f.stopErr
}

func TestCreateDefaultsTemplateAndMetadata(t *testing.T) {
	store := &fakeStore{created: domain.Sandbox{ID: uuid.New()}}
	svc := sandbox.NewService(store)
	principal := domain.Principal{UserID: uuid.New()}
	projectID := uuid.New()

	if _, err := svc.Create(context.Background(), principal, projectID, "", nil); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if store.createArg.Template != domain.DefaultTemplate {
		t.Errorf("Template = %q, want %q", store.createArg.Template, domain.DefaultTemplate)
	}
	if string(store.createArg.Metadata) != "{}" {
		t.Errorf("Metadata = %s, want {}", store.createArg.Metadata)
	}
	if store.createArg.CreatedBy != principal.UserID {
		t.Errorf("CreatedBy = %v, want %v", store.createArg.CreatedBy, principal.UserID)
	}
	if store.createArg.ProjectID != projectID {
		t.Errorf("ProjectID = %v, want %v", store.createArg.ProjectID, projectID)
	}
}

func TestCreateRejectsOversizeMetadata(t *testing.T) {
	store := &fakeStore{created: domain.Sandbox{ID: uuid.New()}}
	svc := sandbox.NewService(store)

	oversize, err := json.Marshal(map[string]string{"k": strings.Repeat("x", 5000)})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	_, err = svc.Create(context.Background(), domain.Principal{UserID: uuid.New()}, uuid.New(), "", oversize)
	if !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Create(oversize metadata) = %v, want ErrInvalidArgument", err)
	}
}

func TestCreateRejectsOverlongTemplate(t *testing.T) {
	svc := sandbox.NewService(&fakeStore{})

	_, err := svc.Create(context.Background(), domain.Principal{UserID: uuid.New()},
		uuid.New(), strings.Repeat("t", 300), nil)
	if !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Create(long template) = %v, want ErrInvalidArgument", err)
	}
}

func TestCreatePropagatesQuotaExhaustion(t *testing.T) {
	store := &fakeStore{createErr: domain.ErrQuotaExceeded}
	svc := sandbox.NewService(store)

	_, err := svc.Create(context.Background(), domain.Principal{UserID: uuid.New()}, uuid.New(), "", nil)
	if !errors.Is(err, domain.ErrQuotaExceeded) {
		t.Errorf("Create = %v, want ErrQuotaExceeded", err)
	}
}

func TestListPassesStateFilterThrough(t *testing.T) {
	store := &fakeStore{}
	svc := sandbox.NewService(store)
	running := domain.SandboxRunning

	if _, err := svc.List(context.Background(), uuid.New(), &running, domain.Page{Limit: 10}); err != nil {
		t.Fatalf("List: %v", err)
	}
	if store.listArg.State == nil || *store.listArg.State != domain.SandboxRunning {
		t.Errorf("State = %v, want running", store.listArg.State)
	}
}

func TestListRejectsUnknownState(t *testing.T) {
	svc := sandbox.NewService(&fakeStore{})
	bogus := domain.SandboxState("exploded")

	_, err := svc.List(context.Background(), uuid.New(), &bogus, domain.Page{Limit: 10})
	if !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("List(bogus state) = %v, want ErrInvalidArgument", err)
	}
}
