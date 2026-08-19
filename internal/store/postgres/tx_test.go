package postgres_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/debankole/sbx/internal/store/postgres"
	"github.com/debankole/sbx/internal/store/postgres/gen"
	"github.com/debankole/sbx/internal/testsupport"
)

func TestWithTxRollsBackOnError(t *testing.T) {
	pool := testsupport.Postgres(t)
	testsupport.TruncateAll(t, pool)
	ctx := context.Background()
	store := postgres.NewStore(pool)

	sentinel := errors.New("deliberate failure")
	userID, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("uuid: %v", err)
	}

	err = store.WithTx(ctx, func(q *gen.Queries) error {
		if _, err := q.UpsertUserBySubject(ctx, gen.UpsertUserBySubjectParams{
			ID: userID, ExternalID: "sub-rollback", Email: "rollback@example.com",
		}); err != nil {
			return err
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("WithTx() error = %v, want %v", err, sentinel)
	}

	// The insert must not have survived: a partial write would leave the
	// sandbox counter and its project out of agreement.
	if _, err := store.Queries().GetUserBySubject(ctx, "sub-rollback"); err == nil {
		t.Fatal("user survived a rolled-back transaction")
	}
}

func TestWithTxCommitsOnSuccess(t *testing.T) {
	pool := testsupport.Postgres(t)
	testsupport.TruncateAll(t, pool)
	ctx := context.Background()
	store := postgres.NewStore(pool)

	userID, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("uuid: %v", err)
	}
	err = store.WithTx(ctx, func(q *gen.Queries) error {
		_, err := q.UpsertUserBySubject(ctx, gen.UpsertUserBySubjectParams{
			ID: userID, ExternalID: "sub-commit", Email: "commit@example.com",
		})
		return err
	})
	if err != nil {
		t.Fatalf("WithTx() error = %v", err)
	}

	row, err := store.Queries().GetUserBySubject(ctx, "sub-commit")
	if err != nil {
		t.Fatalf("GetUserBySubject: %v", err)
	}
	user := postgres.ToDomainUser(row)
	if user.Email != "commit@example.com" {
		t.Errorf("Email = %q, want %q", user.Email, "commit@example.com")
	}
	if user.ID != userID {
		t.Errorf("ID = %v, want %v", user.ID, userID)
	}
}

func TestIsUniqueViolationDetectsEmailClash(t *testing.T) {
	pool := testsupport.Postgres(t)
	testsupport.TruncateAll(t, pool)
	ctx := context.Background()
	q := gen.New(pool)

	first, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("uuid: %v", err)
	}
	second, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("uuid: %v", err)
	}
	if _, err := q.UpsertUserBySubject(ctx, gen.UpsertUserBySubjectParams{
		ID: first, ExternalID: "sub-a", Email: "shared@example.com",
	}); err != nil {
		t.Fatalf("first insert: %v", err)
	}

	// A different Hydra subject resolving to the same email must surface as a
	// recognisable conflict, not an opaque 500.
	_, err = q.UpsertUserBySubject(ctx, gen.UpsertUserBySubjectParams{
		ID: second, ExternalID: "sub-b", Email: "shared@example.com",
	})
	if err == nil {
		t.Fatal("second insert succeeded, want unique violation on users.email")
	}
	if !postgres.IsUniqueViolation(err, "users_email_key") {
		t.Errorf("IsUniqueViolation(err, users_email_key) = false, err = %v", err)
	}
}
