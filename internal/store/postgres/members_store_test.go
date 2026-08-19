package postgres_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/debankole/sbx/internal/auth"
	"github.com/debankole/sbx/internal/domain"
	"github.com/debankole/sbx/internal/project"
	"github.com/debankole/sbx/internal/store/postgres"
	"github.com/debankole/sbx/internal/testsupport"
)

func TestMembershipAdaptersRoundTrip(t *testing.T) {
	pool := testsupport.Postgres(t)
	testsupport.TruncateAll(t, pool)
	ctx := context.Background()
	store := postgres.NewStore(pool)

	invitee, err := store.UpsertUser(ctx, "sub-invitee", "invitee@example.com")
	if err != nil {
		t.Fatalf("UpsertUser(invitee): %v", err)
	}
	owner, err := store.UpsertUser(ctx, "sub-owner", "owner@example.com")
	if err != nil {
		t.Fatalf("UpsertUser(owner): %v", err)
	}

	proj, err := store.CreateProject(ctx, "demo", owner.ID)
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	// --- UserByEmail: known and unknown addresses ---
	got, err := store.UserByEmail(ctx, "invitee@example.com")
	if err != nil {
		t.Fatalf("UserByEmail(known): %v", err)
	}
	if got.ID != invitee.ID {
		t.Errorf("UserByEmail(known) = %v, want %v", got.ID, invitee.ID)
	}
	if _, err := store.UserByEmail(ctx, "ghost@example.com"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("UserByEmail(unknown) = %v, want ErrNotFound", err)
	}

	// --- IsMember: false before joining ---
	if member, err := store.IsMember(ctx, proj.ID, invitee.ID); err != nil || member {
		t.Errorf("IsMember before AddMember = (%v, %v), want (false, nil)", member, err)
	}

	// --- AddMember: true when new, false on repeat (idempotent) ---
	created, err := store.AddMember(ctx, proj.ID, invitee.ID)
	if err != nil {
		t.Fatalf("AddMember (first): %v", err)
	}
	if !created {
		t.Error("AddMember (first) = false, want true for a brand new membership")
	}
	created, err = store.AddMember(ctx, proj.ID, invitee.ID)
	if err != nil {
		t.Fatalf("AddMember (repeat): %v", err)
	}
	if created {
		t.Error("AddMember (repeat) = true, want false — re-adding must be idempotent")
	}

	// --- IsMember: true after joining ---
	if member, err := store.IsMember(ctx, proj.ID, invitee.ID); err != nil || !member {
		t.Errorf("IsMember after AddMember = (%v, %v), want (true, nil)", member, err)
	}

	seen := map[uuid.UUID]bool{}
	page := domain.Page{Limit: 1}
	for range 3 {
		batch, err := store.ListMembers(ctx, proj.ID, page)
		if err != nil {
			t.Fatalf("ListMembers: %v", err)
		}
		if len(batch) == 0 {
			break
		}
		for _, m := range batch {
			if seen[m.User.ID] {
				t.Fatalf("member %v returned twice across pages", m.User.ID)
			}
			seen[m.User.ID] = true
		}
		last := batch[len(batch)-1]
		page.Cursor = &domain.Cursor{CreatedAt: last.JoinedAt, ID: last.User.ID}
	}
	if len(seen) != 2 {
		t.Errorf("paged through %d of 2 members, want both — a cursor built from the wrong column "+
			"would silently drop the owner here since their join time is later than the invitee's "+
			"(inverted) signup time", len(seen))
	}
	if !seen[owner.ID] || !seen[invitee.ID] {
		t.Errorf("seen = %v, want both %v and %v", seen, owner.ID, invitee.ID)
	}

	stranger, err := store.UpsertUser(ctx, "sub-stranger", "stranger@example.com")
	if err != nil {
		t.Fatalf("UpsertUser(stranger): %v", err)
	}
	sandboxID, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("uuid: %v", err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO sandboxes (id, project_id, created_by, state, template) VALUES ($1, $2, $3, 'running', 'base')`,
		sandboxID, proj.ID, owner.ID); err != nil {
		t.Fatalf("insert sandbox: %v", err)
	}

	resolved, err := store.ProjectForSandbox(ctx, sandboxID, invitee.ID)
	if err != nil {
		t.Fatalf("ProjectForSandbox(member): %v", err)
	}
	if resolved != proj.ID {
		t.Errorf("ProjectForSandbox(member) = %v, want %v", resolved, proj.ID)
	}

	if _, err := store.ProjectForSandbox(ctx, sandboxID, stranger.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("ProjectForSandbox(stranger) = %v, want ErrNotFound", err)
	}
}

func TestAddMemberFindsUserProvisionedWithMixedCaseEmail(t *testing.T) {
	pool := testsupport.Postgres(t)
	testsupport.TruncateAll(t, pool)
	ctx := context.Background()
	store := postgres.NewStore(pool)
	svc := project.NewService(store)

	owner, err := store.UpsertUser(ctx, "sub-owner", "owner@example.com")
	if err != nil {
		t.Fatalf("UpsertUser(owner): %v", err)
	}
	proj, err := svc.Create(ctx, domain.Principal{UserID: owner.ID}, "demo")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	provisioned := auth.ResolveEmail(auth.Claims{Email: "Mixed@Case.com"}, auth.Claims{}, "sub-mixed")
	if provisioned != "mixed@case.com" {
		t.Fatalf("ResolveEmail = %q, want lowercased before it ever reaches UpsertUser", provisioned)
	}
	invitee, err := store.UpsertUser(ctx, "sub-mixed", provisioned)
	if err != nil {
		t.Fatalf("UpsertUser(invitee): %v", err)
	}

	for _, casing := range []string{"Mixed@Case.com", "MIXED@CASE.COM", "mixed@case.com", "  Mixed@Case.com  "} {
		got, created, err := svc.AddMember(ctx, domain.Principal{UserID: owner.ID}, proj.ID, casing)
		if err != nil {
			t.Fatalf("AddMember(%q): %v — a provisioned user should never be indistinguishable "+
				"from the no-invite-flow 404 just because of casing", casing, err)
		}
		if got.ID != invitee.ID {
			t.Errorf("AddMember(%q) = %v, want %v", casing, got.ID, invitee.ID)
		}
		_ = created // idempotent by design; not the point of this test
	}
}
