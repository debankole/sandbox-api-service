// Package domain holds the service's entities and error vocabulary. It has no
// dependencies on storage, transport, or generated code — everything else
// depends on it, never the reverse.
package domain

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

type User struct {
	ID         uuid.UUID
	ExternalID string // Hydra's `sub` claim
	Email      string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// ProjectMember pairs a user with when they joined a particular project.
type ProjectMember struct {
	User     User
	JoinedAt time.Time
}

// Plan carries a project's limits.
type Plan struct {
	ID                     string
	Name                   string
	MaxConcurrentSandboxes int
	RequestsPerMinute      int
	Burst                  int
}

type Project struct {
	ID        uuid.UUID
	Name      string
	PlanID    string
	CreatedBy uuid.UUID
	CreatedAt time.Time
	UpdatedAt time.Time
}

type SandboxState string

const (
	SandboxRunning SandboxState = "running"
	SandboxStopped SandboxState = "stopped"
)

type Sandbox struct {
	ID        uuid.UUID
	ProjectID uuid.UUID
	CreatedBy uuid.UUID
	State     SandboxState
	Template  string
	Metadata  json.RawMessage
	StartedAt time.Time
	StoppedAt *time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Principal is the authenticated caller, resolved from a verified JWT.
type Principal struct {
	UserID  uuid.UUID
	Subject string
	Scopes  []string
}

// DefaultTemplate is recorded when a client does not name one.
const DefaultTemplate = "base"
