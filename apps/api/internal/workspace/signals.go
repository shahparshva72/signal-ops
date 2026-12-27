package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/shahparshva72/signal-ops/apps/api/internal/respond"
)

func (h *Handler) signals(w http.ResponseWriter, r *http.Request) {
	m := currentMembership(r)
	if err := require(m, permViewRepositories); err != nil {
		h.writeError(w, err)
		return
	}
	var result json.RawMessage
	err := h.service.store.db.QueryRow(r.Context(), `WITH sources AS (
		SELECT s.id,s.kind,s.project,s.incident_defaults,s.repository_id,r.full_name,r.status
		FROM signal_sources s JOIN workspace_repositories r
		ON r.workspace_id=s.workspace_id AND r.github_repository_id=s.repository_id
		WHERE s.workspace_id=$1
	), feed AS (
		SELECT e.id,e.source_id,e.title,e.severity,e.occurrences,e.first_seen,e.last_seen,e.investigated_at
		FROM signals e JOIN sources s ON e.source_id=s.id
		WHERE e.workspace_id=$1 AND s.status='active'
		ORDER BY e.last_seen DESC,e.id LIMIT 100
	)
	SELECT jsonb_build_object(
		'sources',coalesce((SELECT jsonb_agg(s ORDER BY kind,project) FROM sources s),'[]'),
		'events',coalesce((SELECT jsonb_agg(f ORDER BY last_seen DESC,id) FROM feed f),'[]')
	)`, m.WorkspaceID).Scan(&result)
	if err != nil {
		h.writeError(w, err)
		return
	}
	respond.JSON(w, 200, result)
}

// Manual triage pins the latest successful memory for this installation.
// Repository details never enter the workspace-wide signal feed.
func (h *Handler) startInvestigation(w http.ResponseWriter, r *http.Request) {
	m := currentMembership(r)
	if err := require(m, permManageRepositories); err != nil {
		h.writeError(w, err)
		return
	}
	id := chi.URLParam(r, "signalID")
	if !uuidPattern.MatchString(id) {
		respond.Error(w, 404, "signal_missing")
		return
	}
	ctx := r.Context()
	db := h.service.store.db
	j := analysisJob{workspace: m.WorkspaceID, user: m.UserID}
	if err := h.signalAccess(ctx, &j, id); err != nil {
		h.writeError(w, err)
		return
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		h.writeError(w, err)
		return
	}
	defer tx.Rollback(ctx)
	if err := j.authorize(ctx, tx); err != nil {
		h.writeError(w, err)
		return
	}
	var revision, analysis string
	var memory json.RawMessage
	err = tx.QueryRow(ctx, `SELECT id::text,commit_sha,memory FROM repository_analyses
		WHERE workspace_id=$1 AND github_repository_id=$2 AND installation_id=$3 AND status='completed'
		ORDER BY created_at DESC LIMIT 1`, j.workspace, j.repo, j.installation).Scan(&analysis, &revision, &memory)
	if errors.Is(err, pgx.ErrNoRows) {
		respond.Error(w, 409, "analysis_required")
		return
	}
	if err != nil {
		h.writeError(w, err)
		return
	}
	tag, err := tx.Exec(ctx, `UPDATE signals SET investigated_by=$3,investigated_at=now(),analysis_id=$4
		WHERE workspace_id=$1 AND id=$2`, j.workspace, id, j.user, analysis)
	if err == nil && tag.RowsAffected() == 0 {
		respond.Error(w, 404, "signal_missing")
		return
	}
	if err == nil {
		err = auditEvent(ctx, tx, j.workspace, j.user, "signal_investigated", map[string]any{"signal_id": id, "analysis_id": analysis})
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		h.writeError(w, err)
		return
	}
	respond.JSON(w, 200, map[string]any{"id": id, "memory": memory, "commit": revision, "head": j.sha})
}

func (h *Handler) signalAccess(ctx context.Context, j *analysisJob, id string) error {
	err := h.service.store.db.QueryRow(ctx, `SELECT s.repository_id,r.github_installation_id FROM signals e
		JOIN signal_sources s ON s.id=e.source_id AND s.workspace_id=e.workspace_id
		JOIN workspace_repositories r ON r.workspace_id=s.workspace_id AND r.github_repository_id=s.repository_id
		WHERE e.workspace_id=$1 AND e.id=$2 AND r.status='active'`, j.workspace, id).Scan(&j.repo, &j.installation)
	if errors.Is(err, pgx.ErrNoRows) {
		return &Error{404, "signal_missing"}
	}
	if err != nil {
		return err
	}
	_, err = h.authorizeRevision(ctx, j)
	return err
}
