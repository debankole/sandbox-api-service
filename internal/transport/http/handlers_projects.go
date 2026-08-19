package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"github.com/debankole/sbx/internal/domain"
	"github.com/debankole/sbx/internal/transport/http/gen"
)

// ProjectService is the transport's view of project use cases.
type ProjectService interface {
	Create(ctx context.Context, principal domain.Principal, name string) (domain.Project, error)
	List(ctx context.Context, principal domain.Principal, page domain.Page) ([]domain.Project, error)
	Get(ctx context.Context, principal domain.Principal, projectID uuid.UUID) (domain.Project, domain.Plan, error)
}

func toProjectResponse(p domain.Project) gen.Project {
	return gen.Project{Id: p.ID, Name: p.Name, PlanId: p.PlanID, CreatedAt: p.CreatedAt}
}

func toPlanResponse(p domain.Plan) gen.PlanLimits {
	return gen.PlanLimits{
		Id:                     p.ID,
		Name:                   p.Name,
		MaxConcurrentSandboxes: p.MaxConcurrentSandboxes,
		RequestsPerMinute:      p.RequestsPerMinute,
		Burst:                  p.Burst,
	}
}

func toProjectDetailResponse(p domain.Project, plan domain.Plan) gen.ProjectDetail {
	return gen.ProjectDetail{
		Id:        p.ID,
		Name:      p.Name,
		PlanId:    p.PlanID,
		CreatedAt: p.CreatedAt,
		Plan:      toPlanResponse(plan),
	}
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok {
		WriteError(w, r, domain.ErrUnauthenticated)
		return
	}

	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		WriteError(w, r, fmt.Errorf("%w: malformed JSON body", domain.ErrInvalidArgument))
		return
	}

	proj, err := s.deps.Projects.Create(r.Context(), principal, body.Name)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	WriteJSON(w, r, http.StatusCreated, toProjectResponse(proj))
}

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok {
		WriteError(w, r, domain.ErrUnauthenticated)
		return
	}
	page, err := pageFromRequest(r)
	if err != nil {
		WriteError(w, r, err)
		return
	}

	projects, err := s.deps.Projects.List(r.Context(), principal, page)
	if err != nil {
		WriteError(w, r, err)
		return
	}

	data := make([]gen.Project, 0, len(projects))
	for _, proj := range projects {
		data = append(data, toProjectResponse(proj))
	}
	var next *string
	if len(projects) == int(page.Limit) {
		last := projects[len(projects)-1]
		token := domain.EncodeCursor(domain.Cursor{CreatedAt: last.CreatedAt, ID: last.ID})
		next = &token
	}
	WriteJSON(w, r, http.StatusOK, gen.ProjectList{Data: data, NextCursor: next})
}

// handleGetProject is mounted behind RequireProjectMember, so the project id
// arrives pre-authorized in the request context.
func (s *Server) handleGetProject(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok {
		WriteError(w, r, domain.ErrUnauthenticated)
		return
	}
	projectID, ok := ProjectIDFromContext(r.Context())
	if !ok {
		WriteError(w, r, fmt.Errorf("%w: project", domain.ErrNotFound))
		return
	}

	proj, plan, err := s.deps.Projects.Get(r.Context(), principal, projectID)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	WriteJSON(w, r, http.StatusOK, toProjectDetailResponse(proj, plan))
}

// pageFromRequest parses the shared cursor and limit parameters.
func pageFromRequest(r *http.Request) (domain.Page, error) {
	query := r.URL.Query()
	var limit *int32
	if raw := query.Get("limit"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 32)
		if err != nil {
			return domain.Page{}, fmt.Errorf("%w: limit must be an integer", domain.ErrInvalidArgument)
		}
		value := int32(parsed)
		limit = &value
	}
	return domain.NewPage(query.Get("cursor"), limit)
}

// ProjectMembers is the transport's view of membership use cases.
type ProjectMembers interface {
	AddMember(ctx context.Context, principal domain.Principal, projectID uuid.UUID, email string) (domain.User, bool, error)
	ListMembers(ctx context.Context, principal domain.Principal, projectID uuid.UUID, page domain.Page) ([]domain.ProjectMember, error)
}

func (s *Server) handleAddMember(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok {
		WriteError(w, r, domain.ErrUnauthenticated)
		return
	}
	projectID, ok := ProjectIDFromContext(r.Context())
	if !ok {
		WriteError(w, r, fmt.Errorf("%w: project", domain.ErrNotFound))
		return
	}

	var body struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		WriteError(w, r, fmt.Errorf("%w: malformed JSON body", domain.ErrInvalidArgument))
		return
	}

	user, created, err := s.deps.Members.AddMember(r.Context(), principal, projectID, body.Email)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	WriteJSON(w, r, status, toUserResponse(user))
}

func (s *Server) handleListMembers(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok {
		WriteError(w, r, domain.ErrUnauthenticated)
		return
	}
	projectID, ok := ProjectIDFromContext(r.Context())
	if !ok {
		WriteError(w, r, fmt.Errorf("%w: project", domain.ErrNotFound))
		return
	}
	page, err := pageFromRequest(r)
	if err != nil {
		WriteError(w, r, err)
		return
	}

	members, err := s.deps.Members.ListMembers(r.Context(), principal, projectID, page)
	if err != nil {
		WriteError(w, r, err)
		return
	}

	data := make([]gen.User, 0, len(members))
	for _, member := range members {
		data = append(data, toUserResponse(member.User))
	}
	var next *string
	if len(members) == int(page.Limit) {
		last := members[len(members)-1]
		token := domain.EncodeCursor(domain.Cursor{CreatedAt: last.JoinedAt, ID: last.User.ID})
		next = &token
	}
	WriteJSON(w, r, http.StatusOK, gen.UserList{Data: data, NextCursor: next})
}
