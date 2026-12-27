package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/shahparshva72/signal-ops/apps/api/internal/respond"
)

type analysisJob struct {
	id, workspace, user, sha string
	repo, installation       int64
}

func (h *Handler) analysis(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	m := currentMembership(r)
	create := r.Method == http.MethodPost
	if create {
		if err := require(m, permManageRepositories); err != nil {
			h.writeError(w, err)
			return
		}
		if !analysisEnabled() {
			respond.Error(w, 503, "analysis_disabled")
			return
		}
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "repositoryID"), 10, 64)
	if err != nil || id <= 0 {
		h.writeError(w, ErrRepositoryNotFound)
		return
	}
	j := analysisJob{workspace: m.WorkspaceID, user: m.UserID, repo: id}
	db := h.service.store.db
	err = db.QueryRow(ctx, `SELECT github_installation_id FROM workspace_repositories
		WHERE workspace_id=$1 AND github_repository_id=$2 AND status='active'`, j.workspace, id).Scan(&j.installation)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrRepositoryNotFound
	}
	if err != nil {
		h.writeError(w, err)
		return
	}
	// Even viewing summaries requires current GitHub access.
	_, err = h.authorizeRevision(ctx, &j)
	if err != nil {
		h.writeError(w, err)
		return
	}
	if create {
		if err := h.enqueue(ctx, &j); err != nil {
			h.writeError(w, err)
			return
		}
		respond.JSON(w, 202, map[string]string{"id": j.id, "commit_sha": j.sha})
		return
	}
	var result json.RawMessage
	err = db.QueryRow(ctx, `WITH runs AS (
		SELECT * FROM repository_analyses WHERE workspace_id=$1 AND github_repository_id=$2 AND installation_id=$3
	), latest AS (SELECT * FROM runs ORDER BY created_at DESC LIMIT 1),
	saved AS (SELECT * FROM runs WHERE status='completed' ORDER BY created_at DESC LIMIT 1)
	SELECT jsonb_build_object('status',coalesce(latest.status,'idle'),'commit_sha',latest.commit_sha,
		'failure',latest.failure,'memory',saved.memory,'memory_sha',saved.commit_sha)
	FROM workspace_repositories r JOIN workspace_members m USING(workspace_id)
	LEFT JOIN latest ON true LEFT JOIN saved ON true
	WHERE r.workspace_id=$1 AND r.github_repository_id=$2 AND r.github_installation_id=$3
	AND r.status='active' AND m.user_id=$4`, j.workspace, id, j.installation, j.user).Scan(&result)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrRepositoryNotFound
	}
	if err != nil {
		h.writeError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond.JSON(w, 200, result)
}

func (h *Handler) authorizeRevision(ctx context.Context, j *analysisJob) (string, error) {
	token, err := h.auth.GitHubToken(ctx, j.user)
	if err != nil {
		return "", err
	}
	head, err := h.auth.GitHub.Revision(ctx, token, j.installation, j.repo)
	if j.sha == "" {
		j.sha = head
	}
	return token, err
}

func (j analysisJob) authorize(ctx context.Context, tx pgx.Tx) error {
	if _, err := lockAndAuthorize(ctx, tx, j.workspace, j.user, permManageRepositories); err != nil {
		return err
	}
	var active bool
	err := tx.QueryRow(ctx, `SELECT true FROM workspace_repositories WHERE workspace_id=$1
		AND github_repository_id=$2 AND github_installation_id=$3 AND status='active' FOR UPDATE`,
		j.workspace, j.repo, j.installation).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrRepositoryNotFound
	}
	return err
}

func (h *Handler) enqueue(ctx context.Context, j *analysisJob) error {
	tx, err := h.service.store.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := j.authorize(ctx, tx); err != nil {
		return err
	}
	err = tx.QueryRow(ctx, `INSERT INTO repository_analyses
		(workspace_id,github_repository_id,installation_id,requested_by,commit_sha)
		VALUES ($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING RETURNING id::text`,
		j.workspace, j.repo, j.installation, j.user, j.sha).Scan(&j.id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `SELECT id::text,commit_sha FROM repository_analyses
			WHERE workspace_id=$1 AND github_repository_id=$2 AND status IN ('queued','running')`,
			j.workspace, j.repo).Scan(&j.id, &j.sha)
	} else if err == nil {
		err = auditEvent(ctx, tx, j.workspace, j.user, "repository_analysis_requested",
			map[string]any{"repository_id": j.repo, "commit_sha": j.sha, "analysis_id": j.id})
	}
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func analysisEnabled() bool {
	return os.Getenv("SPRITES_TOKEN") != "" && os.Getenv("CLAUDE_CODE_OAUTH_TOKEN") != ""
}

// One worker per API process. Claim atomically across replicas and bound orphaned runs.
func (h *Handler) RunAnalyses(ctx context.Context) {
	if !analysisEnabled() {
		return
	}
	ticker := time.NewTicker(4 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := h.processAnalysis(ctx); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				slog.Error("repository analysis worker failed")
			}
		}
	}
}

func (h *Handler) processAnalysis(ctx context.Context) error {
	db := h.service.store.db
	_, err := db.Exec(ctx, `UPDATE repository_analyses SET status='failed',failure='interrupted',finished_at=now()
		WHERE status='running' AND started_at < now()-interval '12 minutes'`)
	if err != nil {
		return err
	}
	var j analysisJob
	err = db.QueryRow(ctx, `UPDATE repository_analyses SET status='running',started_at=now()
		WHERE id=(SELECT id FROM repository_analyses WHERE status='queued' ORDER BY created_at
		LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING id::text,workspace_id::text,coalesce(requested_by::text,''),github_repository_id,installation_id,commit_sha`).
		Scan(&j.id, &j.workspace, &j.user, &j.repo, &j.installation, &j.sha)
	if err != nil {
		return err
	}
	run, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if failure := h.investigate(run, j); failure != "" {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_, err = db.Exec(cleanup, `UPDATE repository_analyses SET status='failed',failure=$3,finished_at=now()
			WHERE workspace_id=$1 AND id=$2 AND status='running'`, j.workspace, j.id, failure)
	}
	return err
}

func (h *Handler) investigate(ctx context.Context, j analysisJob) string {
	db := h.service.store.db
	if j.user == "" || pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error { return j.authorize(ctx, tx) }) != nil {
		return "access_revoked"
	}
	token, err := h.authorizeRevision(ctx, &j)
	if err != nil {
		return "github_access"
	}
	archive, err := h.auth.GitHub.Snapshot(ctx, token, j.repo, j.sha)
	if err != nil {
		return "snapshot_failed"
	}
	memory, err := analyzeSnapshot(ctx, archive)
	if err != nil {
		return "agent_failed"
	}
	if _, err := h.authorizeRevision(ctx, &j); err != nil {
		return "github_access"
	}
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if err := j.authorize(ctx, tx); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE repository_analyses SET status='completed',memory=$3,finished_at=now()
			WHERE workspace_id=$1 AND id=$2 AND status='running'`, j.workspace, j.id, memory)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return auditEvent(ctx, tx, j.workspace, j.user, "repository_analysis_completed",
			map[string]any{"repository_id": j.repo, "commit_sha": j.sha, "analysis_id": j.id})
	})
	if err != nil {
		return "save_failed"
	}
	return ""
}
