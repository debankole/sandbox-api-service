package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/debankole/sbx/internal/domain"
	"github.com/debankole/sbx/internal/sandbox"
	"github.com/debankole/sbx/internal/store/postgres/gen"
)

func (s *Store) Pool() *pgxpool.Pool { return s.pool }

// CreateWithQuota enforces the plan's concurrent-sandbox limit inside the same
// transaction as the insert.
func (s *Store) CreateWithQuota(ctx context.Context, arg sandbox.CreateArg) (domain.Sandbox, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return domain.Sandbox{}, fmt.Errorf("generate sandbox id: %w", err)
	}

	var created gen.Sandbox
	err = s.WithTx(ctx, func(q *gen.Queries) error {
		plan, err := q.GetProjectPlan(ctx, arg.ProjectID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("%w: project", domain.ErrNotFound)
			}
			return fmt.Errorf("read project plan: %w", err)
		}

		running, err := q.LockSandboxCounter(ctx, arg.ProjectID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("%w: project", domain.ErrNotFound)
			}
			return fmt.Errorf("lock sandbox counter: %w", err)
		}
		if int(running) >= int(plan.MaxConcurrentSandboxes) {
			return fmt.Errorf("%w: project has reached its plan limit of %d running sandboxes",
				domain.ErrQuotaExceeded, plan.MaxConcurrentSandboxes)
		}

		created, err = q.InsertSandbox(ctx, gen.InsertSandboxParams{
			ID:        id,
			ProjectID: arg.ProjectID,
			CreatedBy: arg.CreatedBy,
			Template:  arg.Template,
			Metadata:  arg.Metadata,
		})
		if err != nil {
			return fmt.Errorf("insert sandbox: %w", err)
		}
		if err := q.IncrementSandboxCounter(ctx, arg.ProjectID); err != nil {
			return fmt.Errorf("increment sandbox counter: %w", err)
		}
		return nil
	})
	if err != nil {
		return domain.Sandbox{}, err
	}
	return ToDomainSandbox(created), nil
}

func (s *Store) ListByProject(ctx context.Context, arg sandbox.ListArg) ([]domain.Sandbox, error) {
	params := gen.ListSandboxesByProjectParams{
		ProjectID: arg.ProjectID,
		PageLimit: arg.Page.Limit,
	}
	if arg.State != nil {
		state := string(*arg.State)
		params.State = &state
	}
	if arg.Page.Cursor != nil {
		params.CursorCreatedAt = pgtype.Timestamptz{Time: arg.Page.Cursor.CreatedAt, Valid: true}
		params.CursorID = arg.Page.Cursor.ID
	}

	rows, err := s.queries.ListSandboxesByProject(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list sandboxes: %w", err)
	}
	return ToDomainSandboxes(rows), nil
}

// Stop transitions a running sandbox to stopped and releases its quota slot.
func (s *Store) Stop(ctx context.Context, sandboxID, userID uuid.UUID) (domain.Sandbox, error) {
	var result gen.Sandbox
	err := s.WithTx(ctx, func(q *gen.Queries) error {
		current, err := q.GetSandboxForMember(ctx, gen.GetSandboxForMemberParams{
			ID: sandboxID, UserID: userID,
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("%w: sandbox", domain.ErrNotFound)
			}
			return fmt.Errorf("get sandbox: %w", err)
		}
		if current.State == string(domain.SandboxStopped) {
			result = current
			return nil
		}

		stopped, err := q.MarkSandboxStopped(ctx, sandboxID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				current, err = q.GetSandboxForMember(ctx, gen.GetSandboxForMemberParams{
					ID: sandboxID, UserID: userID,
				})
				if err != nil {
					if errors.Is(err, pgx.ErrNoRows) {
						return fmt.Errorf("%w: sandbox", domain.ErrNotFound)
					}
					return fmt.Errorf("re-read sandbox: %w", err)
				}
				result = current
				return nil
			}
			return fmt.Errorf("mark sandbox stopped: %w", err)
		}
		if err := q.DecrementSandboxCounter(ctx, stopped.ProjectID); err != nil {
			return fmt.Errorf("decrement sandbox counter: %w", err)
		}
		result = stopped
		return nil
	})
	if err != nil {
		return domain.Sandbox{}, err
	}
	return ToDomainSandbox(result), nil
}

// CountRunningSandboxes recomputes the truth the counter caches.
func (s *Store) CountRunningSandboxes(ctx context.Context, projectID uuid.UUID) (int, error) {
	count, err := s.queries.CountRunningSandboxes(ctx, projectID)
	if err != nil {
		return 0, fmt.Errorf("count running sandboxes: %w", err)
	}
	return int(count), nil
}
