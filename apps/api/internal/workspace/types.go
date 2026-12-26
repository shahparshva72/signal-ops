package workspace

import (
	"encoding/json"
	"time"
)

type Workspace struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Slug        string    `json:"slug"`
	Description string    `json:"description"`
	Role        string    `json:"role,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type Owner struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Login string `json:"login"`
}

type Detail struct {
	Workspace
	MemberCount     int   `json:"member_count"`
	RepositoryCount int   `json:"repository_count"`
	Owner           Owner `json:"owner"`
}

type Member struct {
	UserID   string    `json:"user_id"`
	Name     string    `json:"name"`
	Login    string    `json:"login"`
	Role     string    `json:"role"`
	Active   bool      `json:"active"`
	JoinedAt time.Time `json:"joined_at"`
}

type Repository struct {
	ID             int64     `json:"id"`
	InstallationID int64     `json:"installation_id"`
	FullName       string    `json:"full_name"`
	Private        bool      `json:"private"`
	DefaultBranch  *string   `json:"default_branch"`
	Status         string    `json:"status"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type AuditActor struct {
	Name  string `json:"name"`
	Login string `json:"login"`
}

type AuditEvent struct {
	ID        int64           `json:"id"`
	EventType string          `json:"event_type"`
	Actor     *AuditActor     `json:"actor"`
	Metadata  json.RawMessage `json:"metadata"`
	CreatedAt time.Time       `json:"created_at"`
}

type membership struct {
	WorkspaceID string
	UserID      string
	Role        string
}
