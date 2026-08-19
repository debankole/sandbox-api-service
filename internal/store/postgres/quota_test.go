package postgres_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/debankole/sbx/internal/domain"
	"github.com/debankole/sbx/internal/sandbox"
	"github.com/debankole/sbx/internal/store/postgres"
	"github.com/debankole/sbx/internal/testsupport"
)

func seedProject(t *testing.T, store *postgres.Store, planID string) (domain.User, domain.Project) {
	t.Helper()
	ctx := context.Background()

	owner, err := store.UpsertUser(ctx, "sub-"+uuid.NewString(), uuid.NewString()+"@example.com")
	if err != nil {
		t.Fatalf("UpsertUser: %v", err)
	}
	proj, err := store.CreateProject(ctx, "demo", owner.ID)
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if planID != "free" {
		if _, err := store.Pool().Exec(ctx,
			`UPDATE projects SET plan_id = $1 WHERE id = $2`, planID, proj.ID); err != nil {
			t.Fatalf("set plan: %v", err)
		}
		proj.PlanID = planID
	}
	return owner, proj
}

func TestQuotaAdmitsExactlyThePlanLimitUnderConcurrency(t *testing.T) {
	pool := testsupport.Postgres(t)
	testsupport.TruncateAll(t, pool)
	store := postgres.NewStore(pool)
	owner, proj := seedProject(t, store, "free") // free allows 3

	const attempts = 20
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		created  int
		rejected int
	)
	for range attempts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := store.CreateWithQuota(context.Background(), sandbox.CreateArg{
				ProjectID: proj.ID,
				CreatedBy: owner.ID,
				Template:  "base",
				Metadata:  json.RawMessage(`{}`),
			})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				created++
			case errors.Is(err, domain.ErrQuotaExceeded):
				rejected++
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()

	if created != 3 {
		t.Errorf("created = %d, want exactly 3 (the free plan limit)", created)
	}
	if rejected != attempts-3 {
		t.Errorf("rejected = %d, want %d", rejected, attempts-3)
	}

	running, err := store.CountRunningSandboxes(context.Background(), proj.ID)
	if err != nil {
		t.Fatalf("CountRunningSandboxes: %v", err)
	}
	if running != 3 {
		t.Errorf("running count = %d, want 3", running)
	}
}

func TestStopFreesQuotaAndKeepsCounterConsistent(t *testing.T) {
	pool := testsupport.Postgres(t)
	testsupport.TruncateAll(t, pool)
	ctx := context.Background()
	store := postgres.NewStore(pool)
	owner, proj := seedProject(t, store, "free")

	var ids []uuid.UUID
	for range 3 {
		sb, err := store.CreateWithQuota(ctx, sandbox.CreateArg{
			ProjectID: proj.ID, CreatedBy: owner.ID,
			Template: "base", Metadata: json.RawMessage(`{}`),
		})
		if err != nil {
			t.Fatalf("CreateWithQuota: %v", err)
		}
		ids = append(ids, sb.ID)
	}

	if _, err := store.CreateWithQuota(ctx, sandbox.CreateArg{
		ProjectID: proj.ID, CreatedBy: owner.ID,
		Template: "base", Metadata: json.RawMessage(`{}`),
	}); !errors.Is(err, domain.ErrQuotaExceeded) {
		t.Fatalf("fourth create = %v, want ErrQuotaExceeded", err)
	}

	stopped, err := store.Stop(ctx, ids[0], owner.ID)
	if err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if stopped.State != domain.SandboxStopped {
		t.Errorf("State = %q, want stopped", stopped.State)
	}
	if stopped.StoppedAt == nil {
		t.Error("StoppedAt is nil, want a timestamp")
	}

	// Releasing a slot must make room again: a quota recovers by releasing, not
	// by waiting.
	if _, err := store.CreateWithQuota(ctx, sandbox.CreateArg{
		ProjectID: proj.ID, CreatedBy: owner.ID,
		Template: "base", Metadata: json.RawMessage(`{}`),
	}); err != nil {
		t.Errorf("create after stop = %v, want success", err)
	}

	assertCounterMatchesReality(t, store, proj.ID)
}

func TestRepeatedStopIsIdempotentAndCannotCorruptTheCounter(t *testing.T) {
	pool := testsupport.Postgres(t)
	testsupport.TruncateAll(t, pool)
	ctx := context.Background()
	store := postgres.NewStore(pool)
	owner, proj := seedProject(t, store, "free")

	sb, err := store.CreateWithQuota(ctx, sandbox.CreateArg{
		ProjectID: proj.ID, CreatedBy: owner.ID,
		Template: "base", Metadata: json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("CreateWithQuota: %v", err)
	}

	first, err := store.Stop(ctx, sb.ID, owner.ID)
	if err != nil {
		t.Fatalf("first Stop: %v", err)
	}
	second, err := store.Stop(ctx, sb.ID, owner.ID)
	if err != nil {
		t.Fatalf("second Stop should be a no-op, got: %v", err)
	}
	if second.State != domain.SandboxStopped {
		t.Errorf("State = %q, want stopped", second.State)
	}
	if !second.StoppedAt.Equal(*first.StoppedAt) {
		t.Error("StoppedAt moved on the second stop, want the original timestamp preserved")
	}

	assertCounterMatchesReality(t, store, proj.ID)
}

func TestConcurrentStopIsIdempotentAndCannotCorruptTheCounter(t *testing.T) {
	pool := testsupport.Postgres(t)
	testsupport.TruncateAll(t, pool)
	ctx := context.Background()
	store := postgres.NewStore(pool)
	owner, proj := seedProject(t, store, "free")

	sb, err := store.CreateWithQuota(ctx, sandbox.CreateArg{
		ProjectID: proj.ID, CreatedBy: owner.ID,
		Template: "base", Metadata: json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("CreateWithQuota: %v", err)
	}

	var warm sync.WaitGroup
	for range 2 {
		warm.Add(1)
		go func() {
			defer warm.Done()
			_, _ = store.CountRunningSandboxes(context.Background(), proj.ID)
		}()
	}
	warm.Wait()

	const racers = 2
	results := make([]domain.Sandbox, racers)
	errs := make([]error, racers)
	var wg, ready sync.WaitGroup
	start := make(chan struct{})
	ready.Add(racers)
	for i := range racers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ready.Done()
			<-start
			results[i], errs[i] = store.Stop(context.Background(), sb.ID, owner.ID)
		}(i)
	}
	ready.Wait()
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("Stop[%d] = %v, want nil — a lost race must not surface as an error", i, err)
		}
	}
	for i, r := range results {
		if r.State != domain.SandboxStopped {
			t.Errorf("Stop[%d].State = %q, want stopped", i, r.State)
		}
	}
	if results[0].StoppedAt == nil || results[1].StoppedAt == nil {
		t.Fatal("StoppedAt is nil on at least one of the concurrent stops")
	}
	if !results[0].StoppedAt.Equal(*results[1].StoppedAt) {
		t.Errorf("StoppedAt diverged across concurrent stops: %v vs %v",
			results[0].StoppedAt, results[1].StoppedAt)
	}

	assertCounterMatchesReality(t, store, proj.ID)
}

func TestStopIsNotFoundForNonMembers(t *testing.T) {
	pool := testsupport.Postgres(t)
	testsupport.TruncateAll(t, pool)
	ctx := context.Background()
	store := postgres.NewStore(pool)
	owner, proj := seedProject(t, store, "free")
	stranger, err := store.UpsertUser(ctx, "sub-stranger", "stranger@example.com")
	if err != nil {
		t.Fatalf("UpsertUser: %v", err)
	}

	sb, err := store.CreateWithQuota(ctx, sandbox.CreateArg{
		ProjectID: proj.ID, CreatedBy: owner.ID,
		Template: "base", Metadata: json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("CreateWithQuota: %v", err)
	}

	if _, err := store.Stop(ctx, sb.ID, stranger.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Stop by stranger = %v, want ErrNotFound", err)
	}
}

func assertCounterMatchesReality(t *testing.T, store *postgres.Store, projectID uuid.UUID) {
	t.Helper()
	ctx := context.Background()

	counted, err := store.CountRunningSandboxes(ctx, projectID)
	if err != nil {
		t.Fatalf("CountRunningSandboxes: %v", err)
	}
	var stored int
	if err := store.Pool().QueryRow(ctx,
		`SELECT running_count FROM project_sandbox_counters WHERE project_id = $1`,
		projectID).Scan(&stored); err != nil {
		t.Fatalf("read counter: %v", err)
	}
	if stored != counted {
		t.Errorf("counter = %d but %d sandboxes are actually running", stored, counted)
	}
}
