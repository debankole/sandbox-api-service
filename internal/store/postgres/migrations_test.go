package postgres_test

import (
	"context"
	"testing"

	"github.com/debankole/sbx/internal/testsupport"
)

func TestMigrationsCreateSchemaAndSeedPlans(t *testing.T) {
	pool := testsupport.Postgres(t)
	ctx := context.Background()

	for _, table := range []string{
		"plans", "users", "projects", "project_members",
		"sandboxes", "project_sandbox_counters",
	} {
		var exists bool
		err := pool.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM information_schema.tables
			                WHERE table_schema = 'public' AND table_name = $1)`, table).Scan(&exists)
		if err != nil {
			t.Fatalf("query for %s: %v", table, err)
		}
		if !exists {
			t.Errorf("table %s was not created", table)
		}
	}

	var free, pro int
	err := pool.QueryRow(ctx,
		`SELECT max_concurrent_sandboxes FROM plans WHERE id = 'free'`).Scan(&free)
	if err != nil {
		t.Fatalf("read free plan: %v", err)
	}
	if err := pool.QueryRow(ctx,
		`SELECT max_concurrent_sandboxes FROM plans WHERE id = 'pro'`).Scan(&pro); err != nil {
		t.Fatalf("read pro plan: %v", err)
	}
	if free != 3 {
		t.Errorf("free max_concurrent_sandboxes = %d, want 3", free)
	}
	if pro != 50 {
		t.Errorf("pro max_concurrent_sandboxes = %d, want 50", pro)
	}
}

func TestCounterCannotGoNegative(t *testing.T) {
	pool := testsupport.Postgres(t)
	testsupport.TruncateAll(t, pool)
	ctx := context.Background()

	// The check constraint is the last line of defence for the quota counter:
	// application bugs must not be able to persist a corrupt count.
	_, err := pool.Exec(ctx,
		`INSERT INTO users (id, external_id, email) VALUES (gen_random_uuid(), 'sub-1', 'a@b.c')`)
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
	_, err = pool.Exec(ctx,
		`INSERT INTO projects (id, name, created_by)
		 SELECT gen_random_uuid(), 'p', id FROM users WHERE external_id = 'sub-1'`)
	if err != nil {
		t.Fatalf("insert project: %v", err)
	}
	_, err = pool.Exec(ctx,
		`INSERT INTO project_sandbox_counters (project_id, running_count)
		 SELECT id, -1 FROM projects LIMIT 1`)
	if err == nil {
		t.Fatal("insert with running_count = -1 succeeded, want check constraint violation")
	}
}
