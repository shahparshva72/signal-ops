package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/shahparshva72/signal-ops/apps/api/internal/respond"
)

type investigationSettings struct {
	LinearAll    bool   `json:"linear_all,omitempty"`
	LinearTeam   string `json:"linear_team,omitempty"`
	MCPSeconds   int    `json:"mcp_seconds"`
	Gather       bool   `json:"gather"`
	ExaGateway   string `json:"exa_gateway"`
	ExaQuery     string `json:"exa_query"`
	Watch        string `json:"watch"`
	Enabled      bool   `json:"enabled"`
	Model        string `json:"model"`
	Timeout      int    `json:"timeout"`
	Context      int    `json:"context_kib"`
	Instructions string `json:"instructions"`
	Product      string `json:"product"`
	Daily        int    `json:"daily"`
}

func (p investigationSettings) valid() bool {
	return (p.MCPSeconds == 0 || (p.MCPSeconds >= 5 && p.MCPSeconds <= 60 && p.MCPSeconds <= p.Timeout/2)) && p.validExa() && (p.Watch == "" || p.Enabled && (p.Watch == "critical" || p.Watch == "error")) && (p.Model == "haiku" || p.Model == "sonnet" || p.Model == "opus") && p.Timeout >= 30 && p.Timeout <= 600 && p.Context >= 16 && p.Context <= 128 && p.Daily >= 1 && p.Daily <= 100 && len(p.Instructions) <= 4000 && len(p.Product) <= 4000
}

func (j analysisJob) investigationKey() []byte {
	return []byte(fmt.Sprintf("investigation:%s:%d:%d", j.workspace, j.repo, j.installation))
}

func (h *Handler) settingsFor(j analysisJob, raw []byte) (investigationSettings, error) {
	p := investigationSettings{Model: "haiku", Timeout: 180, Context: 64, Daily: 10}
	if raw == nil {
		return p, nil
	}
	cipher, err := h.sourceCipher()
	if err != nil {
		return p, err
	}
	data, err := cipher.Open(nil, nil, raw, j.investigationKey())
	if err != nil || json.Unmarshal(data, &p) != nil || !p.valid() {
		return p, errors.New("invalid investigation settings")
	}
	return p, nil
}

func investigationEnabled() bool {
	return mcpEnabled() && strings.TrimSpace(claudeToken()) != ""
}

func (h *Handler) investigations(w http.ResponseWriter, r *http.Request) {
	m := currentMembership(r)
	if err := require(m, permManageRepositories); err != nil {
		h.writeError(w, err)
		return
	}
	id := chi.URLParam(r, "signalID")
	group := r.URL.Query().Get("incident")
	if group != "" && !uuidPattern.MatchString(group) {
		h.writeError(w, errIncidentMissing)
		return
	}
	if !uuidPattern.MatchString(id) {
		respond.Error(w, 404, "signal_missing")
		return
	}
	var input struct {
		investigationSettings
		LinearKey string            `json:"linear_key"`
		Recall    *memoryPreference `json:"recall"`
	}
	if r.Method == http.MethodPut {
		if !decodeBody(w, r, &input) {
			return
		}
		if !input.validExa() {
			respond.Error(w, 400, "invalid_exa_settings")
			return
		}
		if input.Recall == nil && !input.valid() {
			respond.Error(w, 400, "invalid_investigation_settings")
			return
		}
	}
	ctx := r.Context()
	j := analysisJob{workspace: m.WorkspaceID, user: m.UserID}
	if err := h.signalAccess(ctx, &j, id); err != nil {
		h.writeError(w, err)
		return
	}
	var result any
	status := 200
	err := pgx.BeginFunc(ctx, h.service.store.db, func(tx pgx.Tx) error {
		if err := j.authorize(ctx, tx); err != nil {
			return err
		}
		var raw []byte
		var daily, used int
		var level string
		err := tx.QueryRow(ctx, `SELECT r.investigation_settings,w.investigation_limit,
 coalesce((SELECT runs FROM investigation_usage WHERE workspace_id=w.id AND day=(now() AT TIME ZONE 'UTC')::date),0),CASE WHEN r.watch_user IS NOT NULL THEN coalesce(r.watch_level,'') ELSE '' END
 FROM workspaces w JOIN workspace_repositories r ON r.workspace_id=w.id
 JOIN signal_sources s ON s.workspace_id=w.id AND s.repository_id=r.github_repository_id
 JOIN signals e ON e.workspace_id=w.id AND e.source_id=s.id
 WHERE w.id=$1 AND r.github_repository_id=$2 AND e.id=$3 AND ($4::text='' OR e.incident_id=nullif($4,'')::uuid)`, j.workspace, j.repo, id, group).Scan(&raw, &daily, &used, &level)
		if errors.Is(err, pgx.ErrNoRows) {
			return &Error{404, "signal_missing"}
		}
		if err != nil {
			return err
		}
		if r.Method == http.MethodPut {
			cipher, err := h.sourceCipher()
			if err != nil {
				return err
			}
			if input.Recall != nil {
				if err := h.saveMemory(ctx, tx, j, *input.Recall); err != nil {
					return err
				}
				result = map[string]string{"id": id}
				return auditEvent(ctx, tx, j.workspace, j.user, "incident_memory_updated", map[string]any{"repository_id": j.repo, "mode": input.Recall.Mode})
			}
			if input.LinearTeam != "" && (input.Watch == "" || !uuidPattern.MatchString(input.LinearTeam) || len(strings.TrimSpace(input.LinearKey)) < 10 || len(input.LinearKey) > 512 || strings.ContainsAny(input.LinearKey, "\r\n")) {
				return &Error{400, "issue_invalid"}
			}
			if input.LinearTeam == "" {
				input.LinearKey = ""
				input.LinearAll = false
			}
			body, err := json.Marshal(input)
			if err != nil {
				return err
			}
			raw = cipher.Seal(nil, nil, body, j.investigationKey())
			// The same manager saving the same level keeps the window, so raising
			// the budget does not drop incidents that were waiting for it.
			if _, err = tx.Exec(ctx, `UPDATE workspace_repositories SET investigation_settings=$3,
 watch_user=CASE WHEN $4::text<>'' THEN $5::uuid END, watch_level=nullif($4,''),
 watch_since=CASE WHEN $4<>'' THEN CASE WHEN watch_user=$5 AND watch_level=$4 THEN watch_since ELSE clock_timestamp() END END
 WHERE workspace_id=$1 AND github_repository_id=$2`, j.workspace, j.repo, raw, input.Watch, j.user); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `UPDATE workspaces SET investigation_limit=$2 WHERE id=$1`, j.workspace, input.Daily); err != nil {
				return err
			}
			result = map[string]string{"id": id}
			return auditEvent(ctx, tx, j.workspace, j.user, "investigation_settings_updated", map[string]any{"repository_id": j.repo, "daily": input.Daily, "watch": input.Watch, "gather": input.Gather, "mcp_seconds": input.MCPSeconds})
		}
		p, err := h.settingsFor(j, raw)
		if err != nil {
			return err
		}
		p.Daily = daily
		// Show what is monitored now, which is off once the saving manager has lost the role.
		p.Watch = level
		if r.Method == http.MethodPost {
			if !investigationEnabled() {
				return &Error{503, "analysis_disabled"}
			}
			if !p.Enabled {
				return &Error{409, "investigation_disabled"}
			}
			status = 202
			job, err := queueInvestigation(ctx, tx, j, id, group, p, raw, false)
			result = map[string]string{"id": job}
			return err
		}
		var mode string
		if err := tx.QueryRow(ctx, `SELECT coalesce((SELECT mode FROM incident_memory_preferences WHERE workspace_id=$1 AND repository_id=$2 AND user_id=$3 AND installation_id=$4),'off')`, j.workspace, j.repo, j.user, j.installation).Scan(&mode); err != nil {
			return err
		}
		var history json.RawMessage
		err = tx.QueryRow(ctx, `SELECT coalesce(jsonb_agg(t ORDER BY created_at DESC),'[]') FROM (
 SELECT i.id,i.status,i.failure,i.model,i.commit_sha,a.commit_sha AS memory_sha,i.created_at,i.timeline,i.started_at,i.finished_at,i.report,i.automatic
 FROM investigations i JOIN repository_analyses a ON a.workspace_id=i.workspace_id AND a.id=i.analysis_id
 WHERE i.workspace_id=$1 AND (($6::text='' AND i.signal_id=$2 AND i.incident_id IS NULL) OR i.incident_id=nullif($6,'')::uuid) AND i.requested_by=$3 AND a.github_repository_id=$4 AND a.installation_id=$5
 ORDER BY i.created_at DESC LIMIT 10) t`, j.workspace, id, j.user, j.repo, j.installation, group).Scan(&history)
		if err != nil {
			return err
		}
		// Show what already went out for this signal or incident. Only the
		// publisher gets the link back, as when publishing again.
		var issues json.RawMessage
		err = tx.QueryRow(ctx, `SELECT coalesce(jsonb_agg(jsonb_build_object('provider',provider,'destination',destination,
 'url',CASE WHEN requested_by=$3 THEN url END,'pending',url IS NULL) ORDER BY created_at),'[]')
 FROM issue_publications WHERE workspace_id=$1 AND repository_id=$4 AND subject=coalesce(nullif($5,'')::uuid,$2)`, j.workspace, id, j.user, j.repo, group).Scan(&issues)
		if err != nil {
			return err
		}
		var monitoring json.RawMessage
		if level != "" {
			err = tx.QueryRow(ctx, `SELECT jsonb_build_object('owner',a.provider_login,'since',r.watch_since,
 'last_scan',s.scanned_at,'stale',clock_timestamp()-coalesce(s.scanned_at,r.watch_since)>interval '3 minutes')
 FROM workspace_repositories r JOIN auth_identities a ON a.user_id=r.watch_user AND a.provider='github'
 LEFT JOIN investigation_scheduler s ON s.scanned_at>=r.watch_since
 WHERE r.workspace_id=$1 AND r.github_repository_id=$2`, j.workspace, j.repo).Scan(&monitoring)
			if err != nil {
				return err
			}
		}
		result = map[string]any{"pinecone_prefix": j.pineconePrefix(), "recall": mode, "exa_prefix": j.exaPrefix(), "monitoring": monitoring, "settings": p, "used": used, "available": investigationEnabled(), "history": history, "head": j.sha, "issues": issues}
		return nil
	})
	if err != nil {
		h.writeError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond.JSON(w, status, result)
}

// Call with the workspace locked and the requester authorized. Duplicate clicks are free.
func queueInvestigation(ctx context.Context, tx pgx.Tx, j analysisJob, id, group string, p investigationSettings, raw []byte, automatic bool) (string, error) {
	var active, actor, scope string
	var activeRepo int64
	err := tx.QueryRow(ctx, `SELECT i.id::text,i.requested_by::text,coalesce(i.incident_id::text,''),a.github_repository_id
 FROM investigations i JOIN repository_analyses a ON a.workspace_id=i.workspace_id AND a.id=i.analysis_id
 WHERE i.workspace_id=$1 AND (i.signal_id=$2 OR i.incident_id=nullif($3,'')::uuid)
 AND i.status IN ('queued','running') ORDER BY (i.signal_id=$2) DESC LIMIT 1`, j.workspace, id, group).Scan(&active, &actor, &scope, &activeRepo)
	if err == nil {
		if actor != j.user || scope != group || activeRepo != j.repo {
			return "", &Error{409, "investigation_busy"}
		}
		return active, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	var analysis string
	err = tx.QueryRow(ctx, `SELECT id::text FROM repository_analyses WHERE workspace_id=$1 AND github_repository_id=$2 AND installation_id=$3 AND status='completed' ORDER BY created_at DESC LIMIT 1`, j.workspace, j.repo, j.installation).Scan(&analysis)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", &Error{409, "analysis_required"}
	}
	if err != nil {
		return "", err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO investigation_usage(workspace_id,day,runs) VALUES($1,(now() AT TIME ZONE 'UTC')::date,1)
 ON CONFLICT(workspace_id,day) DO UPDATE SET runs=investigation_usage.runs+1 WHERE investigation_usage.runs<$2`, j.workspace, p.Daily)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 0 {
		return "", &Error{429, "investigation_budget"}
	}
	err = tx.QueryRow(ctx, `INSERT INTO investigations(workspace_id,signal_id,analysis_id,requested_by,commit_sha,model,settings,incident_id,automatic)
 VALUES($1,$2,$3,$4,$5,$6,$7,nullif($8,'')::uuid,$9) RETURNING id::text`, j.workspace, id, analysis, j.user, j.sha, p.Model, raw, group, automatic).Scan(&active)
	if err != nil {
		return "", err
	}
	return active, auditEvent(ctx, tx, j.workspace, j.user, "investigation_queued", map[string]any{"signal_id": id, "id": active, "incident_id": group, "automatic": automatic})
}
