package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/debankole/sbx/internal/domain"
	"github.com/debankole/sbx/internal/store/postgres"
	"github.com/debankole/sbx/internal/store/postgres/gen"
	"github.com/debankole/sbx/internal/testsupport"
)

func TestCreateProjectCreatesMembershipAndCounter(t *testing.T) {
	pool := testsupport.Postgres(t)
	testsupport.TruncateAll(t, pool)
	ctx := context.Background()
	store := postgres.NewStore(pool)

	owner, err := store.UpsertUser(ctx, "sub-owner", "owner@example.com")
	if err != nil {
		t.Fatalf("UpsertUser: %v", err)
	}

	proj, err := store.CreateProject(ctx, "demo", owner.ID)
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if proj.PlanID != "free" {
		t.Errorf("PlanID = %q, want free", proj.PlanID)
	}

	// The creator must be a member immediately, or their own project is
	// invisible to them.
	if _, err := store.ProjectForMember(ctx, proj.ID, owner.ID); err != nil {
		t.Errorf("creator is not a member: %v", err)
	}

	var count int
	if err := pool.QueryRow(ctx,
		`SELECT running_count FROM project_sandbox_counters WHERE project_id = $1`,
		proj.ID).Scan(&count); err != nil {
		t.Fatalf("counter row missing: %v", err)
	}
	if count != 0 {
		t.Errorf("running_count = %d, want 0", count)
	}
}

func TestListProjectsForUserPaginatesWithoutSkipping(t *testing.T) {
	pool := testsupport.Postgres(t)
	testsupport.TruncateAll(t, pool)
	ctx := context.Background()
	store := postgres.NewStore(pool)

	owner, err := store.UpsertUser(ctx, "sub-owner", "owner@example.com")
	if err != nil {
		t.Fatalf("UpsertUser: %v", err)
	}

	created := map[uuid.UUID]bool{}
	for range 5 {
		proj, err := store.CreateProject(ctx, "p", owner.ID)
		if err != nil {
			t.Fatalf("CreateProject: %v", err)
		}
		created[proj.ID] = true
	}

	seen := map[uuid.UUID]bool{}
	page := domain.Page{Limit: 2}
	for range 5 {
		batch, err := store.ListProjectsForUser(ctx, owner.ID, page)
		if err != nil {
			t.Fatalf("ListProjectsForUser: %v", err)
		}
		if len(batch) == 0 {
			break
		}
		for _, proj := range batch {
			if seen[proj.ID] {
				t.Errorf("project %v returned twice across pages", proj.ID)
			}
			seen[proj.ID] = true
		}
		last := batch[len(batch)-1]
		page.Cursor = &domain.Cursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}

	if len(seen) != len(created) {
		t.Errorf("paged through %d projects, want all %d", len(seen), len(created))
	}
}

func TestListProjectsForUserTiebreaksIdenticalTimestamps(t *testing.T) {
	pool := testsupport.Postgres(t)
	testsupport.TruncateAll(t, pool)
	ctx := context.Background()
	store := postgres.NewStore(pool)
	q := gen.New(pool)

	owner, err := store.UpsertUser(ctx, "sub-owner", "owner@example.com")
	if err != nil {
		t.Fatalf("UpsertUser: %v", err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	txq := q.WithTx(tx)
	ids := make([]uuid.UUID, 0, 2)
	for range 2 {
		id, err := uuid.NewV7()
		if err != nil {
			t.Fatalf("uuid: %v", err)
		}
		proj, err := txq.CreateProject(ctx, gen.CreateProjectParams{ID: id, Name: "tie", CreatedBy: owner.ID})
		if err != nil {
			t.Fatalf("CreateProject: %v", err)
		}
		if _, err := txq.AddProjectMember(ctx, gen.AddProjectMemberParams{ProjectID: proj.ID, UserID: owner.ID}); err != nil {
			t.Fatalf("AddProjectMember: %v", err)
		}
		ids = append(ids, proj.ID)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit: %v", err)
	}

	// Confirm the premise, or this test proves nothing.
	var t1, t2 time.Time
	if err := pool.QueryRow(ctx, `SELECT created_at FROM projects WHERE id = $1`, ids[0]).Scan(&t1); err != nil {
		t.Fatalf("query created_at[0]: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT created_at FROM projects WHERE id = $1`, ids[1]).Scan(&t2); err != nil {
		t.Fatalf("query created_at[1]: %v", err)
	}
	if !t1.Equal(t2) {
		t.Fatalf("premise failed: created_at differs (%v vs %v) — this run did not force a collision", t1, t2)
	}

	seen := map[uuid.UUID]bool{}
	page := domain.Page{Limit: 1}
	for range 3 {
		batch, err := store.ListProjectsForUser(ctx, owner.ID, page)
		if err != nil {
			t.Fatalf("ListProjectsForUser: %v", err)
		}
		if len(batch) == 0 {
			break
		}
		for _, proj := range batch {
			if seen[proj.ID] {
				t.Fatalf("project %v returned twice across pages", proj.ID)
			}
			seen[proj.ID] = true
		}
		last := batch[len(batch)-1]
		page.Cursor = &domain.Cursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}

	if len(seen) != 2 {
		t.Errorf("paged through %d of the 2 same-timestamp projects, want both", len(seen))
	}
}

func TestProjectForMemberIsNotFoundForStranger(t *testing.T) {
	pool := testsupport.Postgres(t)
	testsupport.TruncateAll(t, pool)
	ctx := context.Background()
	store := postgres.NewStore(pool)

	owner, err := store.UpsertUser(ctx, "sub-owner", "owner@example.com")
	if err != nil {
		t.Fatalf("UpsertUser: %v", err)
	}
	stranger, err := store.UpsertUser(ctx, "sub-stranger", "stranger@example.com")
	if err != nil {
		t.Fatalf("UpsertUser: %v", err)
	}
	proj, err := store.CreateProject(ctx, "demo", owner.ID)
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	_, err = store.ProjectForMember(ctx, proj.ID, stranger.ID)
	if !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("stranger got %v, want ErrNotFound — a 403 would confirm the project exists", err)
	}
}
