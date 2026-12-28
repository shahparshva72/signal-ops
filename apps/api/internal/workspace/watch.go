package workspace

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
)

// Pick one recent incident per repository. Repeat the selection under the
// workspace lock after GitHub I/O so concurrent workers cannot double-submit.
const watchCandidates = `SELECT r.workspace_id::text,r.github_repository_id,r.github_installation_id,
 r.watch_user::text,r.investigation_settings,w.investigation_limit,c.signal,c.incident
 FROM workspace_repositories r
 JOIN workspaces w ON w.id=r.workspace_id
 JOIN workspace_members m ON m.workspace_id=w.id AND m.user_id=r.watch_user AND m.joined_at<=r.watch_since AND m.role IN ('owner','admin')
 JOIN LATERAL (
 SELECT e.id::text AS signal,i.id::text AS incident
 FROM incidents i JOIN signals e ON e.workspace_id=i.workspace_id AND e.incident_id=i.id
 JOIN signal_sources s ON s.workspace_id=e.workspace_id AND s.id=e.source_id
 WHERE i.workspace_id=r.workspace_id AND s.repository_id=r.github_repository_id
 AND i.status='open' AND i.created_at>r.watch_since AND i.created_at>now()-interval '24 hours'
 AND (e.severity='critical' OR (r.watch_level='error' AND e.severity='error'))
 AND NOT EXISTS (SELECT 1 FROM investigations j WHERE j.workspace_id=i.workspace_id
 AND (j.incident_id=i.id OR j.signal_id=e.id))
 ORDER BY (e.severity='critical') DESC,i.created_at,e.id LIMIT 1
 ) c ON true
 WHERE r.status='active' AND r.watch_user IS NOT NULL
 AND EXISTS (SELECT 1 FROM repository_analyses a WHERE a.workspace_id=w.id AND a.github_repository_id=r.github_repository_id
 AND a.installation_id=r.github_installation_id AND a.status='completed')
 AND NOT EXISTS (SELECT 1 FROM investigation_usage u WHERE u.workspace_id=w.id
 AND u.day=(now() AT TIME ZONE 'UTC')::date AND u.runs>=w.investigation_limit)`

// A manager who loses the role takes their monitoring with them. Regaining
// the role does not bring it back: they opt in again by saving the settings.
func stopWatch(ctx context.Context, tx pgx.Tx, workspace, user string) error {
	_, err := tx.Exec(ctx, `UPDATE workspace_repositories SET watch_user=NULL,watch_since=NULL,watch_level=NULL
 WHERE workspace_id=$1 AND watch_user=$2`, workspace, user)
	return err
}

type watchCandidate struct {
	job              analysisJob
	settings         []byte
	daily            int
	signal, incident string
}

func (h *Handler) RunWatch(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := h.scanWatch(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("automatic investigation scan failed")
			}
		}
	}
}

func (h *Handler) scanWatch(ctx context.Context) error {
	if !investigationEnabled() {
		return nil
	}
	// Record the start time so a scan already underway at opt-in never counts.
	var started time.Time
	if err := h.service.store.db.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&started); err != nil {
		return err
	}
	rows, err := h.service.store.db.Query(ctx, watchCandidates)
	if err != nil {
		return err
	}
	candidates, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (watchCandidate, error) {
		var c watchCandidate
		j := &c.job
		err := row.Scan(&j.workspace, &j.repo, &j.installation, &j.user, &c.settings, &c.daily, &c.signal, &c.incident)
		return c, err
	})
	if err != nil {
		return err
	}
	// An empty scan is still a heartbeat. A telemetry failure must not prevent admission.
	_, first := h.service.store.db.Exec(ctx, `INSERT INTO investigation_scheduler(scanned_at) VALUES($1)
 ON CONFLICT(singleton) DO UPDATE SET scanned_at=greatest(investigation_scheduler.scanned_at,excluded.scanned_at)`, started)
	for _, c := range candidates {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := h.submitWatch(ctx, c); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (h *Handler) submitWatch(ctx context.Context, c watchCandidate) error {
	j := c.job
	p, err := h.settingsFor(j, c.settings)
	if err != nil || !p.Enabled || p.Watch == "" {
		return err
	}
	if _, err = h.authorizeRevision(ctx, &j); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, h.service.store.db, func(tx pgx.Tx) error {
		if err := j.authorize(ctx, tx); err != nil {
			return err
		}
		var daily int
		err := tx.QueryRow(ctx, `SELECT investigation_limit FROM (`+watchCandidates+`
 AND r.workspace_id=$1 AND r.github_repository_id=$2 AND r.watch_user=$3 AND r.investigation_settings=$4
 AND c.signal=$5 AND c.incident=$6 AND r.watch_level=$7) candidate`, j.workspace, j.repo, j.user, c.settings, c.signal, c.incident, p.Watch).Scan(&daily)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		p.Daily = daily
		_, err = queueInvestigation(ctx, tx, j, c.signal, c.incident, p, c.settings, true)
		return err
	})
}
