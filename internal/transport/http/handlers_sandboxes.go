package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/debankole/sbx/internal/domain"
	"github.com/debankole/sbx/internal/transport/http/gen"
)

// SandboxService is the transport's view of sandbox use cases.
type SandboxService interface {
	Create(ctx context.Context, principal domain.Principal, projectID uuid.UUID, template string, metadata json.RawMessage) (domain.Sandbox, error)
	List(ctx context.Context, projectID uuid.UUID, state *domain.SandboxState, page domain.Page) ([]domain.Sandbox, error)
	Stop(ctx context.Context, principal domain.Principal, sandboxID uuid.UUID) (domain.Sandbox, error)
}

func toSandboxResponse(s domain.Sandbox) (gen.Sandbox, error) {
	metadata := s.Metadata
	if len(metadata) == 0 {
		metadata = json.RawMessage(`{}`)
	}
	dec := json.NewDecoder(bytes.NewReader(metadata))
	dec.UseNumber()
	var decoded map[string]interface{}
	if err := dec.Decode(&decoded); err != nil {
		return gen.Sandbox{}, fmt.Errorf("decode sandbox %s metadata: %w", s.ID, err)
	}
	return gen.Sandbox{
		Id:        s.ID,
		ProjectId: s.ProjectID,
		State:     gen.SandboxState(s.State),
		Template:  s.Template,
		Metadata:  decoded,
		StartedAt: s.StartedAt,
		StoppedAt: s.StoppedAt,
		CreatedAt: s.CreatedAt,
	}, nil
}

func (s *Server) handleCreateSandbox(w http.ResponseWriter, r *http.Request) {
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
		Template string          `json:"template"`
		Metadata json.RawMessage `json:"metadata"`
	}

	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		WriteError(w, r, fmt.Errorf("%w: malformed JSON body", domain.ErrInvalidArgument))
		return
	}

	created, err := s.deps.Sandboxes.Create(r.Context(), principal, projectID, body.Template, body.Metadata)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	resp, err := toSandboxResponse(created)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	WriteJSON(w, r, http.StatusCreated, resp)
}

func (s *Server) handleListSandboxes(w http.ResponseWriter, r *http.Request) {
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

	var state *domain.SandboxState
	if raw := r.URL.Query().Get("state"); raw != "" {
		parsed := domain.SandboxState(raw)
		state = &parsed
	}

	sandboxes, err := s.deps.Sandboxes.List(r.Context(), projectID, state, page)
	if err != nil {
		WriteError(w, r, err)
		return
	}

	data := make([]gen.Sandbox, 0, len(sandboxes))
	for _, sb := range sandboxes {
		resp, err := toSandboxResponse(sb)
		if err != nil {
			WriteError(w, r, err)
			return
		}
		data = append(data, resp)
	}
	var next *string
	if len(sandboxes) == int(page.Limit) {
		last := sandboxes[len(sandboxes)-1]
		token := domain.EncodeCursor(domain.Cursor{CreatedAt: last.CreatedAt, ID: last.ID})
		next = &token
	}
	WriteJSON(w, r, http.StatusOK, gen.SandboxList{Data: data, NextCursor: next})
}

// handleStopSandbox stops a sandbox.
func (s *Server) handleStopSandbox(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok {
		WriteError(w, r, domain.ErrUnauthenticated)
		return
	}
	sandboxID, err := uuid.Parse(chi.URLParam(r, "sandboxId"))
	if err != nil {
		WriteError(w, r, fmt.Errorf("%w: sandboxId must be a uuid", domain.ErrInvalidArgument))
		return
	}

	stopped, err := s.deps.Sandboxes.Stop(r.Context(), principal, sandboxID)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	resp, err := toSandboxResponse(stopped)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	WriteJSON(w, r, http.StatusOK, resp)
}
