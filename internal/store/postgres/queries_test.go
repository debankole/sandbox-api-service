package postgres_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/debankole/sbx/internal/domain"
	"github.com/debankole/sbx/internal/store/postgres"
	"github.com/debankole/sbx/internal/store/postgres/gen"
	"github.com/debankole/sbx/internal/testsupport"
)

func newUser(t *testing.T, q *gen.Queries, subject, email string) gen.User {
	t.Helper()
	id, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("uuid: %v", err)
	}
	user, err := q.UpsertUserBySubject(context.Background(), gen.UpsertUserBySubjectParams{
		ID:         id,
		ExternalID: subject,
		Email:      email,
	})
	if err != nil {
		t.Fatalf("UpsertUserBySubject: %v", err)
	}
	return user
}

func TestUpsertUserBySubjectIsIdempotent(t *testing.T) {
	pool := testsupport.Postgres(t)
	testsupport.TruncateAll(t, pool)
	q := gen.New(pool)

	first := newUser(t, q, "sub-1", "one@example.com")
	// A second login with the same subject must reuse the row and refresh the
	// email rather than creating a duplicate user.
	second := newUser(t, q, "sub-1", "renamed@example.com")

	if first.ID != second.ID {
		t.Errorf("ID changed across upsert: %v then %v", first.ID, second.ID)
	}
	if second.Email != "renamed@example.com" {
		t.Errorf("Email = %q, want %q", second.Email, "renamed@example.com")
	}
}

func TestUpsertUserMapsEmailUniqueViolation(t *testing.T) {
	pool := testsupport.Postgres(t)
	testsupport.TruncateAll(t, pool)
	ctx := context.Background()
	store := postgres.NewStore(pool)

	if _, err := store.UpsertUser(ctx, "sub-first", "shared@example.com"); err != nil {
		t.Fatalf("first UpsertUser: %v", err)
	}

	_, err := store.UpsertUser(ctx, "sub-second", "shared@example.com")
	if !errors.Is(err, domain.ErrEmailTaken) {
		t.Errorf("UpsertUser second subject = %v, want ErrEmailTaken", err)
	}
}

func TestGetProjectForMemberHidesNonMembers(t *testing.T) {
	pool := testsupport.Postgres(t)
	testsupport.TruncateAll(t, pool)
	ctx := context.Background()
	q := gen.New(pool)

	owner := newUser(t, q, "sub-owner", "owner@example.com")
	stranger := newUser(t, q, "sub-stranger", "stranger@example.com")

	projectID, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("uuid: %v", err)
	}
	project, err := q.CreateProject(ctx, gen.CreateProjectParams{
		ID:        projectID,
		Name:      "demo",
		CreatedBy: owner.ID,
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if project.PlanID != "free" {
		t.Errorf("PlanID = %q, want %q — new projects must default to free", project.PlanID, "free")
	}
	if _, err := q.AddProjectMember(ctx, gen.AddProjectMemberParams{
		ProjectID: project.ID,
		UserID:    owner.ID,
	}); err != nil {
		t.Fatalf("AddProjectMember: %v", err)
	}

	if _, err := q.GetProjectForMember(ctx, gen.GetProjectForMemberParams{
		ID:     project.ID,
		UserID: owner.ID,
	}); err != nil {
		t.Fatalf("member cannot read own project: %v", err)
	}

	_, err = q.GetProjectForMember(ctx, gen.GetProjectForMemberParams{
		ID:     project.ID,
		UserID: stranger.ID,
	})
	if err == nil {
		t.Fatal("non-member read the project, want no rows")
	}
}

func TestAddProjectMemberIsIdempotent(t *testing.T) {
	pool := testsupport.Postgres(t)
	testsupport.TruncateAll(t, pool)
	ctx := context.Background()
	q := gen.New(pool)

	owner := newUser(t, q, "sub-owner", "owner@example.com")
	projectID, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("uuid: %v", err)
	}
	if _, err := q.CreateProject(ctx, gen.CreateProjectParams{
		ID: projectID, Name: "demo", CreatedBy: owner.ID,
	}); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	rows, err := q.AddProjectMember(ctx, gen.AddProjectMemberParams{ProjectID: projectID, UserID: owner.ID})
	if err != nil {
		t.Fatalf("first AddProjectMember: %v", err)
	}
	if rows != 1 {
		t.Errorf("first insert affected %d rows, want 1", rows)
	}

	rows, err = q.AddProjectMember(ctx, gen.AddProjectMemberParams{ProjectID: projectID, UserID: owner.ID})
	if err != nil {
		t.Fatalf("repeat AddProjectMember: %v", err)
	}
	if rows != 0 {
		t.Errorf("repeat insert affected %d rows, want 0 so the service can answer 200", rows)
	}
}

func TestGetProjectPlanReturnsSeededLimits(t *testing.T) {
	pool := testsupport.Postgres(t)
	testsupport.TruncateAll(t, pool)
	ctx := context.Background()
	q := gen.New(pool)

	owner := newUser(t, q, "sub-owner", "owner@example.com")
	projectID, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("uuid: %v", err)
	}
	if _, err := q.CreateProject(ctx, gen.CreateProjectParams{
		ID: projectID, Name: "demo", CreatedBy: owner.ID,
	}); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	plan, err := q.GetProjectPlan(ctx, projectID)
	if err != nil {
		t.Fatalf("GetProjectPlan: %v", err)
	}
	if plan.ID != "free" || plan.MaxConcurrentSandboxes != 3 || plan.RequestsPerMinute != 60 {
		t.Errorf("plan = %+v, want free/3/60", plan)
	}
}
