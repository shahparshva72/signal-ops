package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/shahparshva72/signal-ops/apps/api/internal/respond"
)

var errIncidentMissing = &Error{404, "incident_missing"}
var errIncidentScope = &Error{409, "incident_scope"}

func (h *Handler) incidents(w http.ResponseWriter, r *http.Request) {
	m := currentMembership(r)
	if err := require(m, permViewRepositories); err != nil {
		h.writeError(w, err)
		return
	}
	var view json.RawMessage
	// Limit timeline size separately from total distinct groups and occurrences.
	err := h.service.store.db.QueryRow(r.Context(), `WITH visible AS (
 SELECT e.incident_id,e.id,e.title,e.severity,e.occurrences,e.observed_at,e.match_reason,e.metadata,
 s.kind,s.project,s.id AS source_id,r.full_name,
 row_number() OVER(PARTITION BY e.incident_id ORDER BY e.observed_at DESC,e.id) AS seq
 FROM signals e JOIN signal_sources s ON s.workspace_id=e.workspace_id AND s.id=e.source_id
 JOIN workspace_repositories r ON r.workspace_id=s.workspace_id AND r.github_repository_id=s.repository_id
 WHERE e.workspace_id=$1 AND e.incident_id IS NOT NULL AND r.status='active'
 ), grouped AS (
 SELECT i.id,i.status,i.updated_at,count(*) AS groups,sum(v.occurrences) AS deliveries,count(DISTINCT source_id) AS sources,
 max(v.observed_at) AS latest,
 (ARRAY['info','warning','error','critical'])[max(array_position(ARRAY['info','warning','error','critical'],v.severity))] AS severity,
 jsonb_agg(v ORDER BY v.seq) FILTER(WHERE v.seq<=50) AS timeline
 FROM incidents i JOIN visible v ON v.incident_id=i.id
 WHERE i.workspace_id=$1 GROUP BY i.id ORDER BY i.updated_at DESC,i.id LIMIT 100
 )
 SELECT jsonb_build_object('policy',correlation,'items',coalesce((SELECT jsonb_agg(g ORDER BY updated_at DESC,id) FROM grouped g),'[]'))
 FROM workspaces WHERE id=$1`, m.WorkspaceID).Scan(&view)
	if err != nil {
		h.writeError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond.JSON(w, 200, view)
}

type incidentEdit struct {
	Action string            `json:"action"`
	ID     string            `json:"id"`
	Target string            `json:"target"`
	Signal string            `json:"signal"`
	Status string            `json:"status"`
	Policy correlationPolicy `json:"policy"`
}

func (h *Handler) editIncident(w http.ResponseWriter, r *http.Request) {
	m := currentMembership(r)
	if err := require(m, permManageRepositories); err != nil {
		h.writeError(w, err)
		return
	}
	var input incidentEdit
	if !decodeBody(w, r, &input) {
		return
	}
	ctx := r.Context()
	ws := m.WorkspaceID
	err := pgx.BeginFunc(ctx, h.service.store.db, func(tx pgx.Tx) error {
		if _, err := lockAndAuthorize(ctx, tx, ws, m.UserID, permManageRepositories); err != nil {
			return err
		}
		if input.Action == "settings" {
			if !input.Policy.valid() {
				return ErrInvalidRequest
			}
			if _, err := tx.Exec(ctx, `UPDATE workspaces SET correlation=$2 WHERE id=$1`, ws, input.Policy); err != nil {
				return err
			}
			return auditEvent(ctx, tx, ws, m.UserID, "incident_settings", map[string]any{"policy": input.Policy})
		}
		if !uuidPattern.MatchString(input.ID) {
			return errIncidentMissing
		}
		if err := input.apply(ctx, tx, ws); err != nil {
			return err
		}
		metadata := map[string]any{"incident_id": input.ID}
		switch input.Action {
		case "status":
			metadata["status"] = input.Status
		case "merge":
			metadata["target"] = input.Target
		case "split":
			metadata["signal_id"] = input.Signal
			metadata["target"] = input.Target
		}
		return auditEvent(ctx, tx, ws, m.UserID, "incident_"+input.Action, metadata)
	})
	if err != nil {
		h.writeError(w, err)
		return
	}
	respond.JSON(w, 200, map[string]string{"id": input.ID})
}

// Require every member of the affected incidents to remain connected.
func (e *incidentEdit) apply(ctx context.Context, tx pgx.Tx, ws string) error {
	target := e.ID
	if e.Action == "merge" {
		if !uuidPattern.MatchString(e.Target) || e.ID == e.Target {
			return ErrInvalidRequest
		}
		target = e.Target
	}
	var p correlationPolicy
	var groups, repos, envs, count int
	var active bool
	err := tx.QueryRow(ctx, `SELECT w.correlation,count(DISTINCT e.incident_id),count(DISTINCT s.repository_id),
 count(DISTINCT coalesce(e.metadata->>'environment','')),count(*),bool_and(r.status='active')
 FROM workspaces w JOIN signals e ON e.workspace_id=w.id
 JOIN signal_sources s ON s.workspace_id=w.id AND s.id=e.source_id
 JOIN workspace_repositories r ON r.workspace_id=w.id AND r.github_repository_id=s.repository_id
 WHERE w.id=$1 AND e.incident_id IN ($2,$3) GROUP BY w.id`, ws, e.ID, target).Scan(&p, &groups, &repos, &envs, &count, &active)
	if errors.Is(err, pgx.ErrNoRows) {
		return errIncidentMissing
	}
	if err != nil {
		return err
	}
	if !active || groups < 1 || e.Action == "merge" && groups != 2 {
		return errIncidentMissing
	}
	switch e.Action {
	case "status":
		if !slices.Contains([]string{"open", "investigating", "resolved", "dismissed"}, e.Status) {
			return ErrInvalidRequest
		}
		_, err = tx.Exec(ctx, `UPDATE incidents SET status=$3,updated_at=clock_timestamp() WHERE workspace_id=$1 AND id=$2`, ws, e.ID, e.Status)
		return err
	case "merge":
		if repos > 1 && !p.CrossRepository || envs > 1 && !p.CrossEnvironment {
			return errIncidentScope
		}
		if _, err = tx.Exec(ctx, `UPDATE signals SET incident_id=$3,match_reason='Manually merged' WHERE workspace_id=$1 AND incident_id=$2`, ws, e.ID, target); err != nil {
			return err
		}
		// Finished reports follow their groups. A run still in flight keeps its old
		// scope and is discarded by the worker when it tries to save.
		if _, err = tx.Exec(ctx, `UPDATE investigations SET incident_id=$3 WHERE workspace_id=$1 AND incident_id=$2 AND status IN ('completed','failed')`, ws, e.ID, target); err != nil {
			return err
		}
		// Publications follow too, so the merged incident is not published twice
		// to one destination. Where both already went there, the destination's wins.
		if _, err = tx.Exec(ctx, `UPDATE issue_publications p SET subject=$3 WHERE workspace_id=$1 AND subject=$2 AND NOT EXISTS (
 SELECT 1 FROM issue_publications q WHERE q.workspace_id=p.workspace_id AND q.repository_id=p.repository_id
 AND q.subject=$3 AND q.provider=p.provider AND (q.destination=p.destination
 OR (p.provider='linear' AND lower(q.destination)=lower(p.destination))))`, ws, e.ID, target); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM incidents WHERE workspace_id=$1 AND id=$2`, ws, e.ID); err != nil {
			return err
		}
	case "split":
		if count < 2 || !uuidPattern.MatchString(e.Signal) {
			return ErrInvalidRequest
		}
		if err = tx.QueryRow(ctx, `INSERT INTO incidents(workspace_id) VALUES($1) RETURNING id::text`, ws).Scan(&e.Target); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE signals SET incident_id=$4,match_reason='Manually split' WHERE workspace_id=$1 AND incident_id=$2 AND id=$3`, ws, e.ID, e.Signal, e.Target)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errIncidentMissing
		}
	default:
		return ErrInvalidRequest
	}
	_, err = tx.Exec(ctx, `UPDATE incidents SET updated_at=clock_timestamp() WHERE workspace_id=$1 AND id=$2`, ws, target)
	return err
}
