package workspace

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/shahparshva72/signal-ops/apps/api/internal/signals"
)

type liveEvidence struct {
	job                        investigationJob
	service, environment, tool string
	observed                   time.Time
	matches                    []signalEvidence
}

func (e *liveEvidence) filter(events []signals.Event) {
	for _, v := range events {
		at, err := time.Parse(time.RFC3339Nano, v.Timestamp)
		if err != nil || v.Service != e.service || v.Environment != e.environment || at.Before(e.observed.Add(-30*time.Minute)) || at.After(e.observed.Add(30*time.Minute)) {
			continue
		}
		e.matches = append(e.matches, signalEvidence{ID: "mcp-" + strconv.Itoa(1+len(e.matches)), Title: prefix(v.Title, 240), Provider: "MCP · " + e.tool, Reason: "Same service and environment", Observed: at})
		if len(e.matches) == 3 {
			return
		}
	}
}

// Reserve one run through the same admission trigger as scheduled and manual jobs.
// Lock the policy row before checking workspace concurrency, as processMCP does.
func (h *Handler) liveLookup(parent context.Context, j investigationJob, seconds int) ([]signalEvidence, string) {
	if !mcpEnabled() {
		return nil, "MCP disabled"
	}
	budget := time.Duration(seconds) * time.Second
	if deadline, ok := parent.Deadline(); ok {
		budget = min(budget, time.Until(deadline)/2)
	}
	if budget < time.Second {
		return nil, "Insufficient time"
	}
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()
	db := h.service.store.db
	e := &liveEvidence{job: j}
	run := mcpRun{ws: j.workspace, actor: j.user, action: "evidence", evidence: e}
	outcome := "Lookup unavailable"
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if err := j.authorize(ctx, tx); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `SELECT b.source_id::text,b.tool,b.evidence_service,b.evidence_environment,s.observed_at
 FROM investigations i JOIN signals s ON s.workspace_id=i.workspace_id AND s.id=i.signal_id
 JOIN mcp_bindings b ON b.workspace_id=i.workspace_id AND b.manager_id=i.requested_by
 JOIN signal_sources src ON src.workspace_id=b.workspace_id AND src.id=b.source_id
 WHERE i.workspace_id=$1 AND i.id=$2 AND i.status='running' AND i.settings=$3
 AND src.repository_id=$4 AND src.kind='mcp' AND src.id<>s.source_id
 AND b.evidence_service<>'' AND b.evidence_service=s.metadata->>'service'
 AND b.evidence_environment<>'' AND b.evidence_environment=s.metadata->>'environment'
 AND s.observed_at IS NOT NULL AND b.tool<>'' ORDER BY b.source_id LIMIT 1 FOR UPDATE OF b`, j.workspace, j.id, j.settings, j.repo).Scan(&run.source, &e.tool, &e.service, &e.environment, &e.observed)
		if errors.Is(err, pgx.ErrNoRows) {
			outcome = "No approved match"
			return nil
		}
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "SELECT singleton FROM mcp_policy WHERE singleton FOR UPDATE"); err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `INSERT INTO mcp_runs(workspace_id,source_id,actor_id,action,status,started_at)
 SELECT $1::uuid,$2::uuid,$3::uuid,'evidence','running',now() WHERE NOT EXISTS(SELECT 1 FROM mcp_runs WHERE workspace_id=$1 AND status='running') RETURNING id::text`, run.ws, run.source, run.actor).Scan(&run.id)
		if errors.Is(err, pgx.ErrNoRows) {
			outcome = "Busy or daily limit reached"
			return nil
		}
		if err != nil {
			return err
		}
		return auditEvent(ctx, tx, j.workspace, j.user, "mcp_evidence", map[string]any{"source_id": run.source, "run_id": run.id, "investigation_id": j.id})
	})
	if err != nil {
		return nil, "Lookup unavailable"
	}
	if run.id == "" {
		return nil, outcome
	}
	failure := h.executeMCP(ctx, run)
	if failure == "" {
		return e.matches, e.tool + " · completed"
	}
	if ctx.Err() != nil {
		failure = "timeout"
	}
	cleanup, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	_, _ = db.Exec(cleanup, `UPDATE mcp_runs SET status='failed',failure=$3,finished_at=now() WHERE workspace_id=$1 AND id=$2 AND status='running'`, run.ws, run.id, failure)
	return nil, e.tool + " · " + failure
}
