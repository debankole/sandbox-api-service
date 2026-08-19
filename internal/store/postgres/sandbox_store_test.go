package postgres_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/debankole/sbx/internal/domain"
	"github.com/debankole/sbx/internal/sandbox"
	"github.com/debankole/sbx/internal/store/postgres"
	"github.com/debankole/sbx/internal/store/postgres/gen"
	"github.com/debankole/sbx/internal/testsupport"
)

func TestListByProjectPagesThroughAllSandboxesExactlyOnce(t *testing.T) {
	pool := testsupport.Postgres(t)
	testsupport.TruncateAll(t, pool)
	ctx := context.Background()
	store := postgres.NewStore(pool)
	owner, proj := seedProject(t, store, "free")

	const total = 7
	want := make(map[uuid.UUID]bool, total)
	err := store.WithTx(ctx, func(q *gen.Queries) error {
		for range total {
			id, err := uuid.NewV7()
			if err != nil {
				return err
			}
			if _, err := q.InsertSandbox(ctx, gen.InsertSandboxParams{
				ID:        id,
				ProjectID: proj.ID,
				CreatedBy: owner.ID,
				Template:  "base",
				Metadata:  json.RawMessage(`{}`),
			}); err != nil {
				return err
			}
			want[id] = true
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seed sandboxes: %v", err)
	}

	seen := map[uuid.UUID]bool{}
	page := domain.Page{Limit: 2}
	for range total + 2 {
		batch, err := store.ListByProject(ctx, sandbox.ListArg{ProjectID: proj.ID, Page: page})
		if err != nil {
			t.Fatalf("ListByProject: %v", err)
		}
		if len(batch) == 0 {
			break
		}
		for _, sb := range batch {
			if !want[sb.ID] {
				t.Fatalf("ListByProject returned unexpected sandbox %v", sb.ID)
			}
			if seen[sb.ID] {
				t.Fatalf("sandbox %v returned twice across pages — the created_at collision "+
					"exposed a query or tiebreaker that doesn't fall back to id", sb.ID)
			}
			seen[sb.ID] = true
		}
		last := batch[len(batch)-1]
		page.Cursor = &domain.Cursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}

	if len(seen) != total {
		t.Errorf("paged through %d of %d sandboxes, want all seen exactly once", len(seen), total)
	}
}

func TestListByProjectDiscriminatesCursorColumn(t *testing.T) {
	pool := testsupport.Postgres(t)
	testsupport.TruncateAll(t, pool)
	ctx := context.Background()
	store := postgres.NewStore(pool)
	owner, proj := seedProject(t, store, "free")

	const total = 5
	ids := make([]uuid.UUID, 0, total)
	for range total {
		id, err := uuid.NewV7()
		if err != nil {
			t.Fatalf("uuid: %v", err)
		}
		err = store.WithTx(ctx, func(q *gen.Queries) error {
			_, err := q.InsertSandbox(ctx, gen.InsertSandboxParams{
				ID:        id,
				ProjectID: proj.ID,
				CreatedBy: owner.ID,
				Template:  "base",
				Metadata:  json.RawMessage(`{}`),
			})
			return err
		})
		if err != nil {
			t.Fatalf("insert sandbox: %v", err)
		}
		ids = append(ids, id)
		time.Sleep(2 * time.Millisecond)
	}
	want := make(map[uuid.UUID]bool, total)
	for _, id := range ids {
		want[id] = true
	}

	if _, err := store.Stop(ctx, ids[3], owner.ID); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	seen := map[uuid.UUID]bool{}
	page := domain.Page{Limit: 2}
	for range total + 2 {
		batch, err := store.ListByProject(ctx, sandbox.ListArg{ProjectID: proj.ID, Page: page})
		if err != nil {
			t.Fatalf("ListByProject: %v", err)
		}
		if len(batch) == 0 {
			break
		}
		for _, sb := range batch {
			if !want[sb.ID] {
				t.Fatalf("ListByProject returned unexpected sandbox %v", sb.ID)
			}
			if seen[sb.ID] {
				t.Fatalf("sandbox %v returned twice across pages — a cursor built from the "+
					"wrong timestamp column would reproduce exactly this symptom", sb.ID)
			}
			seen[sb.ID] = true
		}
		last := batch[len(batch)-1]
		page.Cursor = &domain.Cursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}

	if len(seen) != total {
		t.Errorf("paged through %d of %d sandboxes, want all seen exactly once", len(seen), total)
	}
}
