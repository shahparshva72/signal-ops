package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/shahparshva72/signal-ops/apps/api/internal/respond"
)

// Old deployments can still resolve named profiles until reconnected in the UI.
type mcpProfile struct {
	Domains []string `json:"domains,omitempty"`
	URL     string   `json:"url,omitempty"`
	Command string   `json:"command,omitempty"`
	Args    []string `json:"args,omitempty"`
	Tools   []string `json:"tools"`
}

func profiles() map[string]mcpProfile {
	var result map[string]mcpProfile
	if !mcpEnabled() || json.Unmarshal([]byte(os.Getenv("MCP_PROFILES")), &result) != nil {
		return nil
	}
	for name, p := range result {
		if !organizationSlug.MatchString(name) || len(p.Tools) == 0 || (p.URL == "") == (p.Command == "") {
			delete(result, name)
			continue
		}
		if p.URL != "" {
			u, err := url.Parse(p.URL)
			if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
				delete(result, name)
			}
		}
	}
	return result
}

func (p mcpProfile) hash() []byte {
	b, _ := json.Marshal(p)
	sum := sha256.Sum256(b)
	return sum[:]
}

type mcpSettings struct {
	Connection *mcpConnection    `json:"connection,omitempty"`
	Token      string            `json:"token"`
	Arguments  map[string]any    `json:"arguments"`
	Items      string            `json:"items"`
	Fields     map[string]string `json:"fields"`
}

type mcpRequest struct {
	EvidenceService     string `json:"evidence_service"`
	EvidenceEnvironment string `json:"evidence_environment"`
	Approved            bool   `json:"approved"`
	Action              string `json:"action"`
	Profile             string `json:"profile"`
	Tool                string `json:"tool"`
	Minutes             int    `json:"minutes"`
	mcpSettings
}

var errBusy = errors.New("job active")
var errConfig = errors.New("invalid MCP configuration")

func (h *Handler) managedMCP(w http.ResponseWriter, r *http.Request) {
	m := currentMembership(r)
	if err := require(m, permManageRepositories); err != nil {
		h.writeError(w, err)
		return
	}
	id := chi.URLParam(r, "sourceID")
	if !uuidPattern.MatchString(id) {
		respond.Error(w, 404, "source_missing")
		return
	}
	ctx := r.Context()
	if r.Method == http.MethodGet {
		var view json.RawMessage
		err := h.service.store.db.QueryRow(ctx, `SELECT jsonb_build_object(
 'profile', coalesce(b.profile,''),'tools',coalesce(b.tools,'[]'),'tool',coalesce(b.tool,''),
 'evidence_service',coalesce(b.evidence_service,''),'evidence_environment',coalesce(b.evidence_environment,''),
 'minutes',coalesce(b.interval_minutes,0),'next',b.next_run,
 'runs',coalesce((SELECT jsonb_agg(q ORDER BY q.created_at DESC) FROM
 (SELECT id,action,status,created_at,records,failure FROM mcp_runs WHERE workspace_id=$1 AND source_id=$2 ORDER BY created_at DESC LIMIT 10) q),'[]'))
 FROM signal_sources s LEFT JOIN mcp_bindings b ON b.source_id=s.id AND b.workspace_id=s.workspace_id
 WHERE s.workspace_id=$1 AND s.id=$2 AND s.kind='mcp'`, m.WorkspaceID, id).Scan(&view)
		if errors.Is(err, pgx.ErrNoRows) {
			respond.Error(w, 404, "source_missing")
			return
		}
		if err != nil {
			h.writeError(w, err)
			return
		}
		names := []string{}
		for name := range profiles() {
			names = append(names, name)
		}
		slices.Sort(names)
		respond.JSON(w, 200, map[string]any{"enabled": mcpEnabled(), "profiles": names, "binding": view})
		return
	}
	var input mcpRequest
	if !decodeBody(w, r, &input) {
		return
	}
	err := pgx.BeginFunc(ctx, h.service.store.db, func(tx pgx.Tx) error {
		if _, err := lockAndAuthorize(ctx, tx, m.WorkspaceID, m.UserID, permManageRepositories); err != nil {
			return err
		}
		var active bool
		err := tx.QueryRow(ctx, `SELECT r.status='active' FROM signal_sources s JOIN workspace_repositories r ON r.workspace_id=s.workspace_id AND r.github_repository_id=s.repository_id
 WHERE s.workspace_id=$1 AND s.id=$2 AND s.kind='mcp' FOR UPDATE OF s`, m.WorkspaceID, id).Scan(&active)
		if err != nil {
			return err
		}
		if !active && input.Action != "pause" {
			return errConfig
		}
		if err := h.changeMCP(ctx, tx, m, id, input); err != nil {
			return err
		}
		return auditEvent(ctx, tx, m.WorkspaceID, m.UserID, "mcp_"+input.Action, map[string]any{"source_id": id, "evidence_enabled": input.Action == "save" && input.EvidenceService != ""})
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		respond.Error(w, 404, "source_missing")
	case errors.Is(err, errBusy):
		respond.Error(w, 409, "mcp_busy")
	case errors.Is(err, errConfig):
		respond.Error(w, 400, "mcp_config")
	case err != nil:
		h.writeError(w, err)
	default:
		respond.JSON(w, 200, map[string]string{"id": id})
	}
}

func (h *Handler) changeMCP(ctx context.Context, tx pgx.Tx, m membership, id string, input mcpRequest) error {
	if input.Action != "pause" && !mcpEnabled() {
		return errMCPDisabled
	}
	ws := m.WorkspaceID
	// Serialize with the scheduler before checking for an in-flight job.
	var name string
	var fingerprint, encrypted, tools []byte
	var tool string
	err := tx.QueryRow(ctx, `SELECT profile,profile_hash,settings,tools,tool FROM mcp_bindings WHERE workspace_id=$1 AND source_id=$2 FOR UPDATE`, ws, id).Scan(&name, &fingerprint, &encrypted, &tools, &tool)
	if err != nil && (!errors.Is(err, pgx.ErrNoRows) || input.Action != "discover") {
		return err
	}
	if input.Action == "pause" {
		_, err = tx.Exec(ctx, `UPDATE mcp_bindings SET interval_minutes=0,next_run=NULL WHERE workspace_id=$1 AND source_id=$2`, ws, id)
		return err
	}
	var busy bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM mcp_runs WHERE workspace_id=$1 AND source_id=$2 AND status IN ('queued','running'))`, ws, id).Scan(&busy); err != nil {
		return err
	}
	if busy {
		return errBusy
	}
	policy, err := readPolicy(ctx, tx)
	if err != nil {
		return err
	}
	cipher, err := h.sourceCipher()
	if err != nil {
		return err
	}
	aad := sourceContext(ws, id, "managed-mcp")
	if input.Action == "discover" {
		if err := policy.permits(input.Connection); err != nil {
			return err
		}
		p, ok := input.resolve(input.Profile)
		if input.Connection != nil {
			if !mcpEnabled() || input.Profile != "" {
				return errConfig
			}
			input.Profile = "workspace:" + input.Connection.Transport
		}
		if !ok || len(input.Token) > 4096 || strings.ContainsAny(input.Token, "\r\n") {
			return errConfig
		}
		raw, _ := json.Marshal(mcpSettings{Token: input.Token, Connection: input.Connection})
		_, err = tx.Exec(ctx, `INSERT INTO mcp_bindings(workspace_id,source_id,manager_id,profile,profile_hash,settings)
 VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(source_id) DO UPDATE SET manager_id=$3,profile=$4,profile_hash=$5,settings=$6,
 tools='[]',tool='',evidence_service='',evidence_environment='',interval_minutes=0,next_run=NULL`, ws, id, m.UserID, input.Profile, p.hash(), cipher.Seal(nil, nil, raw, aad))
		if err != nil {
			return err
		}
	} else {
		raw, err := cipher.Open(nil, nil, encrypted, aad)
		var old mcpSettings
		if err != nil || json.Unmarshal(raw, &old) != nil {
			return errConfig
		}
		if err := policy.permits(old.Connection); err != nil {
			return err
		}
		p, ok := old.resolve(name)
		if !ok || !bytes.Equal(p.hash(), fingerprint) {
			return errConfig
		}
		switch input.Action {
		case "frequency":
			if tool == "" || !slices.Contains([]int{0, 15, 60, 360, 1440}, input.Minutes) {
				return errConfig
			}
			_, err = tx.Exec(ctx, `UPDATE mcp_bindings SET manager_id=$3,interval_minutes=$4,
 evidence_service=CASE WHEN manager_id=$3 THEN evidence_service ELSE '' END,
 evidence_environment=CASE WHEN manager_id=$3 THEN evidence_environment ELSE '' END,
            next_run=CASE WHEN $4::int>0 THEN now()+$4::int*interval '1 minute' END WHERE workspace_id=$1 AND source_id=$2`, ws, id, m.UserID, input.Minutes)
			return err
		case "save":
			var catalog []string
			if json.Unmarshal(tools, &catalog) != nil || !slices.Contains(catalog, input.Tool) || (old.Connection == nil && !slices.Contains(p.Tools, input.Tool)) || (old.Connection != nil && !input.Approved) || !slices.Contains([]int{0, 15, 60, 360, 1440}, input.Minutes) {
				return errConfig
			}
			if input.Fields["id"] == "" || input.Fields["title"] == "" || input.Arguments == nil {
				return errConfig
			}
			for key := range input.Fields {
				if !slices.Contains([]string{"id", "title", "severity", "fingerprint", "service", "environment", "release", "trace_id", "endpoint", "error_type", "timestamp", "attributes"}, key) {
					return errConfig
				}
			}
			if input.EvidenceService != "" || input.EvidenceEnvironment != "" {
				if !input.Approved || old.Connection == nil || !validTool.MatchString(input.EvidenceService) || !validTool.MatchString(input.EvidenceEnvironment) || input.Fields["service"] == "" || input.Fields["environment"] == "" || input.Fields["timestamp"] == "" {
					return errConfig
				}
			}
			input.Connection = old.Connection
			input.Token = old.Token
			raw, _ = json.Marshal(input.mcpSettings)
			_, err = tx.Exec(ctx, `UPDATE mcp_bindings SET manager_id=$3,settings=$4,tool=$5,interval_minutes=$6,evidence_service=$7,evidence_environment=$8,
 next_run=CASE WHEN $6::int>0 THEN now()+$6::int*interval '1 minute' END WHERE workspace_id=$1 AND source_id=$2`, ws, id, m.UserID, cipher.Seal(nil, nil, raw, aad), input.Tool, input.Minutes, input.EvidenceService, input.EvidenceEnvironment)
			return err
		case "run":
			if tool == "" || (old.Connection == nil && !slices.Contains(p.Tools, tool)) {
				return errConfig
			}
		default:
			return errConfig
		}
	}
	tag, err := tx.Exec(ctx, `INSERT INTO mcp_runs(workspace_id,source_id,actor_id,action) VALUES($1,$2,$3,$4)`, ws, id, m.UserID, input.Action)
	if err == nil && tag.RowsAffected() == 0 {
		return errMCPBudget
	}
	return err
}
