package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/debankole/sbx/internal/domain"
	"github.com/debankole/sbx/internal/store/postgres/gen"
)

func ToDomainUser(row gen.User) domain.User {
	return domain.User{
		ID:         row.ID,
		ExternalID: row.ExternalID,
		Email:      row.Email,
		CreatedAt:  row.CreatedAt.Time,
		UpdatedAt:  row.UpdatedAt.Time,
	}
}

func ToDomainProject(row gen.Project) domain.Project {
	return domain.Project{
		ID:        row.ID,
		Name:      row.Name,
		PlanID:    row.PlanID,
		CreatedBy: row.CreatedBy,
		CreatedAt: row.CreatedAt.Time,
		UpdatedAt: row.UpdatedAt.Time,
	}
}

func ToDomainProjects(rows []gen.Project) []domain.Project {
	out := make([]domain.Project, 0, len(rows))
	for _, row := range rows {
		out = append(out, ToDomainProject(row))
	}
	return out
}

func ToDomainPlan(row gen.Plan) domain.Plan {
	return domain.Plan{
		ID:                     row.ID,
		Name:                   row.Name,
		MaxConcurrentSandboxes: int(row.MaxConcurrentSandboxes),
		RequestsPerMinute:      int(row.RequestsPerMinute),
		Burst:                  int(row.Burst),
	}
}

func ToDomainSandbox(row gen.Sandbox) domain.Sandbox {
	sandbox := domain.Sandbox{
		ID:        row.ID,
		ProjectID: row.ProjectID,
		CreatedBy: row.CreatedBy,
		State:     domain.SandboxState(row.State),
		Template:  row.Template,
		Metadata:  json.RawMessage(row.Metadata),
		StartedAt: row.StartedAt.Time,
		CreatedAt: row.CreatedAt.Time,
		UpdatedAt: row.UpdatedAt.Time,
	}

	if row.StoppedAt.Valid {
		stoppedAt := row.StoppedAt.Time
		sandbox.StoppedAt = &stoppedAt
	}
	return sandbox
}

func ToDomainSandboxes(rows []gen.Sandbox) []domain.Sandbox {
	out := make([]domain.Sandbox, 0, len(rows))
	for _, row := range rows {
		out = append(out, ToDomainSandbox(row))
	}
	return out
}

// UserBySubject satisfies auth.UserLookup.
func (s *Store) UserBySubject(ctx context.Context, subject string) (domain.User, error) {
	row, err := s.queries.GetUserBySubject(ctx, subject)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.User{}, fmt.Errorf("%w: no user for subject", domain.ErrNotFound)
		}
		return domain.User{}, fmt.Errorf("get user by subject: %w", err)
	}
	return ToDomainUser(row), nil
}

// UserByID satisfies httpapi.UserReader.
func (s *Store) UserByID(ctx context.Context, id uuid.UUID) (domain.User, error) {
	row, err := s.queries.GetUserByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.User{}, fmt.Errorf("%w: user", domain.ErrNotFound)
		}
		return domain.User{}, fmt.Errorf("get user by id: %w", err)
	}
	return ToDomainUser(row), nil
}

// UpsertUser satisfies auth.UserProvisioner. A unique violation on email means
// two subjects claim the same address — a 409, not a 500.
func (s *Store) UpsertUser(ctx context.Context, subject, email string) (domain.User, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return domain.User{}, fmt.Errorf("generate user id: %w", err)
	}
	row, err := s.queries.UpsertUserBySubject(ctx, gen.UpsertUserBySubjectParams{
		ID:         id,
		ExternalID: subject,
		Email:      email,
	})
	if err != nil {
		if IsUniqueViolation(err, "users_email_key") {
			return domain.User{}, fmt.Errorf("%w: %s", domain.ErrEmailTaken, email)
		}
		return domain.User{}, fmt.Errorf("upsert user: %w", err)
	}
	return ToDomainUser(row), nil
}

// CreateProject inserts the project, its creator's membership, and its sandbox
// counter in one transaction.
func (s *Store) CreateProject(ctx context.Context, name string, creator uuid.UUID) (domain.Project, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return domain.Project{}, fmt.Errorf("generate project id: %w", err)
	}

	var created gen.Project
	err = s.WithTx(ctx, func(q *gen.Queries) error {
		var txErr error
		created, txErr = q.CreateProject(ctx, gen.CreateProjectParams{
			ID: id, Name: name, CreatedBy: creator,
		})
		if txErr != nil {
			return fmt.Errorf("insert project: %w", txErr)
		}
		if _, err := q.AddProjectMember(ctx, gen.AddProjectMemberParams{
			ProjectID: id, UserID: creator,
		}); err != nil {
			return fmt.Errorf("insert creator membership: %w", err)
		}
		if err := q.CreateSandboxCounter(ctx, id); err != nil {
			return fmt.Errorf("insert sandbox counter: %w", err)
		}
		return nil
	})
	if err != nil {
		return domain.Project{}, err
	}
	return ToDomainProject(created), nil
}

func (s *Store) ListProjectsForUser(ctx context.Context, userID uuid.UUID, page domain.Page) ([]domain.Project, error) {
	params := gen.ListProjectsForUserParams{UserID: userID, PageLimit: page.Limit}
	if page.Cursor != nil {
		params.CursorCreatedAt = pgtype.Timestamptz{Time: page.Cursor.CreatedAt, Valid: true}
		params.CursorID = page.Cursor.ID
	}
	rows, err := s.queries.ListProjectsForUser(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	return ToDomainProjects(rows), nil
}

func (s *Store) ProjectForMember(ctx context.Context, projectID, userID uuid.UUID) (domain.Project, error) {
	row, err := s.queries.GetProjectForMember(ctx, gen.GetProjectForMemberParams{
		ID: projectID, UserID: userID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Project{}, fmt.Errorf("%w: project", domain.ErrNotFound)
		}
		return domain.Project{}, fmt.Errorf("get project for member: %w", err)
	}
	return ToDomainProject(row), nil
}

func (s *Store) PlanForProject(ctx context.Context, projectID uuid.UUID) (domain.Plan, error) {
	row, err := s.queries.GetProjectPlan(ctx, projectID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Plan{}, fmt.Errorf("%w: plan for project", domain.ErrNotFound)
		}
		return domain.Plan{}, fmt.Errorf("get project plan: %w", err)
	}
	return ToDomainPlan(row), nil
}

func (s *Store) UserByEmail(ctx context.Context, email string) (domain.User, error) {
	row, err := s.queries.GetUserByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.User{}, fmt.Errorf("%w: no user with that email", domain.ErrNotFound)
		}
		return domain.User{}, fmt.Errorf("get user by email: %w", err)
	}
	return ToDomainUser(row), nil
}

// AddMember reports true when a new membership row was written and false when
// the user was already a member.
func (s *Store) AddMember(ctx context.Context, projectID, userID uuid.UUID) (bool, error) {
	rows, err := s.queries.AddProjectMember(ctx, gen.AddProjectMemberParams{
		ProjectID: projectID, UserID: userID,
	})
	if err != nil {
		return false, fmt.Errorf("add project member: %w", err)
	}
	return rows > 0, nil
}

func (s *Store) ListMembers(ctx context.Context, projectID uuid.UUID, page domain.Page) ([]domain.ProjectMember, error) {
	params := gen.ListProjectMembersParams{ProjectID: projectID, PageLimit: page.Limit}
	if page.Cursor != nil {
		params.CursorCreatedAt = pgtype.Timestamptz{Time: page.Cursor.CreatedAt, Valid: true}
		params.CursorID = page.Cursor.ID
	}
	rows, err := s.queries.ListProjectMembers(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list project members: %w", err)
	}
	out := make([]domain.ProjectMember, 0, len(rows))
	for _, row := range rows {
		out = append(out, domain.ProjectMember{
			User: domain.User{
				ID:         row.ID,
				ExternalID: row.ExternalID,
				Email:      row.Email,
				CreatedAt:  row.CreatedAt.Time,
				UpdatedAt:  row.UpdatedAt.Time,
			},
			JoinedAt: row.JoinedAt.Time,
		})
	}
	return out, nil
}

func (s *Store) IsMember(ctx context.Context, projectID, userID uuid.UUID) (bool, error) {
	ok, err := s.queries.IsProjectMember(ctx, gen.IsProjectMemberParams{
		ProjectID: projectID, UserID: userID,
	})
	if err != nil {
		return false, fmt.Errorf("check membership: %w", err)
	}
	return ok, nil
}

// ProjectForSandbox resolves a sandbox to its project.
func (s *Store) ProjectForSandbox(ctx context.Context, sandboxID, userID uuid.UUID) (uuid.UUID, error) {
	projectID, err := s.queries.ProjectForSandboxMember(ctx, gen.ProjectForSandboxMemberParams{
		ID: sandboxID, UserID: userID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, fmt.Errorf("%w: sandbox", domain.ErrNotFound)
		}
		return uuid.Nil, fmt.Errorf("resolve sandbox project: %w", err)
	}
	return projectID, nil
}
