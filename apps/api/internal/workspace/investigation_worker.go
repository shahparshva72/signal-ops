package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
)

func (h *Handler) RunInvestigations(ctx context.Context) {
	ticker := time.NewTicker(4 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := h.processInvestigation(ctx); err != nil && !errors.Is(err, pgx.ErrNoRows) && ctx.Err() == nil {
				slog.Error("investigation worker failed")
			}
		}
	}
}

type investigationJob struct {
	analysisJob
	signal   string
	settings []byte
}

func (h *Handler) processInvestigation(ctx context.Context) error {
	db := h.service.store.db
	_, err := db.Exec(ctx, `UPDATE investigations SET status='failed',failure='interrupted',settings=NULL,finished_at=now()
 WHERE (status='running' AND started_at<now()-interval '12 minutes') OR (status='queued' AND created_at<now()-interval '30 minutes')`)
	if err != nil || !investigationEnabled() {
		return err
	}
	var j investigationJob
	err = db.QueryRow(ctx, `UPDATE investigations i SET status='running',started_at=now()
 FROM repository_analyses a WHERE i.id=(SELECT id FROM investigations WHERE status='queued'
 ORDER BY created_at LIMIT 1 FOR UPDATE SKIP LOCKED) AND a.id=i.analysis_id AND a.workspace_id=i.workspace_id
 RETURNING i.id::text,i.workspace_id::text,i.requested_by::text,i.signal_id::text,i.commit_sha,
 a.github_repository_id,a.installation_id,i.settings`).Scan(&j.id, &j.workspace, &j.user, &j.signal, &j.sha, &j.repo, &j.installation, &j.settings)
	if err != nil {
		return err
	}
	if failure := h.runInvestigation(ctx, j); failure != "" {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err = db.Exec(cleanup, `UPDATE investigations SET status='failed',failure=$3,settings=NULL,finished_at=now()
 WHERE workspace_id=$1 AND id=$2 AND status='running'`, j.workspace, j.id, failure)
	}
	return err
}

// Only normalized fields from the same repository enter model context.
func (j investigationJob) load(ctx context.Context, tx pgx.Tx, in *incident, crossSource bool) error {
	if err := j.authorize(ctx, tx); err != nil {
		return err
	}
	return tx.QueryRow(ctx, `SELECT e.title,e.severity,e.occurrences,a.memory,a.commit_sha,i.commit_sha,
 CASE WHEN i.incident_id IS NOT NULL THEN jsonb_build_object('provider',s.kind,'service',e.metadata->>'service','environment',e.metadata->>'environment','reason',e.match_reason,'observed_at',e.observed_at) END,
 i.incident_id IS NOT NULL AND (SELECT (correlation->>'ai_review')::boolean FROM workspaces WHERE id=i.workspace_id),
 (SELECT coalesce(jsonb_agg(n),'[]') FROM (
 SELECT left(other.title,300) AS title,other.severity,other.occurrences,other.last_seen,src.kind AS provider,
 other.observed_at,other.match_reason,other.metadata->>'service' AS service,other.metadata->>'environment' AS environment
 FROM signals other JOIN signal_sources src ON src.workspace_id=other.workspace_id AND src.id=other.source_id
 WHERE other.workspace_id=i.workspace_id AND src.repository_id=a.github_repository_id AND other.id<>e.id
 AND ((i.incident_id IS NULL AND other.last_seen BETWEEN e.last_seen-interval '24 hours' AND e.last_seen+interval '24 hours')
 OR other.incident_id=i.incident_id
 OR ($3 AND i.automatic AND other.source_id<>e.source_id AND other.severity IN ('error','critical')
 AND other.last_seen BETWEEN e.last_seen-interval '15 minutes' AND e.last_seen+interval '15 minutes'
 AND coalesce(e.metadata->>'service','')<>'' AND other.metadata->>'service'=e.metadata->>'service'
 AND coalesce(e.metadata->>'environment','')<>'' AND other.metadata->>'environment'=e.metadata->>'environment'))
 ORDER BY (other.incident_id=i.incident_id) DESC NULLS LAST,other.last_seen DESC LIMIT 8) n)
 FROM investigations i JOIN signals e ON e.workspace_id=i.workspace_id AND e.id=i.signal_id
 JOIN signal_sources s ON s.workspace_id=e.workspace_id AND s.id=e.source_id
 JOIN repository_analyses a ON a.workspace_id=i.workspace_id AND a.id=i.analysis_id AND a.github_repository_id=s.repository_id
 JOIN workspace_repositories r ON r.workspace_id=i.workspace_id AND r.github_repository_id=s.repository_id
 WHERE i.workspace_id=$1 AND i.id=$2 AND i.status='running' AND (i.incident_id IS NULL OR e.incident_id=i.incident_id) AND r.investigation_settings=i.settings`, j.workspace, j.id, crossSource).
		Scan(&in.Title, &in.Severity, &in.Count, &in.Memory, &in.MemorySHA, &in.Commit, &in.Group, &in.Review, &in.Related)
}

func (h *Handler) runInvestigation(parent context.Context, j investigationJob) (failure string) {
	p, err := h.settingsFor(j.analysisJob, j.settings)
	if err != nil || !p.Enabled {
		return "settings_changed"
	}
	ctx, cancel := context.WithTimeout(parent, time.Duration(p.Timeout)*time.Second)
	defer cancel()
	defer func() {
		if failure != "" && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			failure = "timeout"
		}
	}()
	db := h.service.store.db
	var in incident
	// Store only server-generated summaries, never provider payloads or credentials.
	record := func(stage, detail string) error {
		return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
			if err := j.authorize(ctx, tx); err != nil {
				return err
			}
			tag, err := tx.Exec(ctx, `UPDATE investigations i SET timeline=timeline||jsonb_build_array(jsonb_build_object(
 'at',clock_timestamp(),'stage',$3::text,'detail',$4::text))
 FROM workspace_repositories r WHERE i.workspace_id=$1 AND i.id=$2 AND i.status='running'
 AND r.workspace_id=i.workspace_id AND r.github_repository_id=$5 AND r.investigation_settings=i.settings`, j.workspace, j.id, stage, detail, j.repo)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return pgx.ErrNoRows
			}
			return auditEvent(ctx, tx, j.workspace, j.user, "investigation_step", map[string]any{"id": j.id, "stage": stage})
		})
	}
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error { return j.load(ctx, tx, &in, p.LinearAll) })
	if errors.Is(err, pgx.ErrNoRows) {
		return "settings_changed"
	}
	if err != nil {
		return "access_revoked"
	}
	token, err := h.authorizeRevision(ctx, &j.analysisJob)
	if err != nil {
		return "github_access"
	}
	archive, err := h.auth.GitHub.Snapshot(ctx, token, j.repo, j.sha)
	if err != nil {
		return "snapshot_failed"
	}
	if err := record("Repository snapshot", j.sha[:8]); err != nil {
		return "settings_changed"
	}
	var mode string
	var candidates []pastIncident
	var encrypted []byte
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if err := j.authorize(ctx, tx); err != nil {
			return err
		}
		var err error
		if p.Gather {
			in.Matches, err = j.gather(ctx, tx)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return "access_revoked"
	}
	// Memory is optional context: a failed lookup skips it, lost access still stops the run.
	// A separate transaction keeps a failed query from discarding the gathered signals.
	authorized := false
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if err := j.authorize(ctx, tx); err != nil {
			return err
		}
		authorized = true
		var err error
		mode, encrypted, candidates, err = j.recall(ctx, tx)
		return err
	})
	if err != nil {
		if !authorized {
			return "access_revoked"
		}
		mode, encrypted, candidates = "unavailable", nil, nil
	}
	if p.Gather {
		if err := record("Stored signals", fmt.Sprintf("%d matches", len(in.Matches))); err != nil {
			return "settings_changed"
		}
	}
	if p.MCPSeconds > 0 {
		live, outcome := h.liveLookup(ctx, j, p.MCPSeconds)
		if err := record("Read-only MCP", fmt.Sprintf("%s · %d matches", outcome, len(live))); err != nil {
			return "settings_changed"
		}
		in.Matches = append(in.Matches, live...)
	}
	in.Past = localRecall(in.Title, candidates)
	if (mode == "pinecone" || mode == "sprites") && len(candidates) > 0 {
		provider := mode
		mode = "fallback"
		aad := j.memoryAAD()
		if provider == "sprites" {
			aad = append(aad, ":sprites"...)
		}
		if cipher, e := h.sourceCipher(); e == nil {
			if secret, e := cipher.Open(nil, nil, encrypted, aad); e == nil {
				var ranked []pastIncident
				var ok bool
				if provider == "sprites" {
					ranked, ok = h.spriteRank(ctx, j.analysisJob, string(secret), in.Title, candidates)
				} else {
					ranked, ok = rerank(ctx, h.pineconeTransport, string(secret), in.Title, candidates)
				}
				if ok {
					in.Past = ranked
					mode = provider
				}
			}
		}
	}
	if mode != "off" {
		if err := record("Incident memory", fmt.Sprintf("%s · %d selected", mode, len(in.Past))); err != nil {
			return "settings_changed"
		}
	}
	var results []exaResult
	if p.ExaGateway != "" {
		results = h.searchExa(ctx, j.analysisJob, p)
		in.External = results
		if err := record("Exa", fmt.Sprintf("%d results", len(results))); err != nil {
			return "settings_changed"
		}
	}
	found := len(in.Matches)
	if err := record("Diagnosis started", p.Model); err != nil {
		return "settings_changed"
	}
	output, reason := h.generateDiagnosis(ctx, p, &in, archive)
	if reason != "" {
		return reason
	}
	report, err := decodeDiagnosis(output, in.Files, in.Matches...)
	if err != nil {
		if problem, ok := err.(reportProblem); ok {
			if err := record("Report validation", problem.Error()); err != nil {
				return "settings_changed"
			}
		}
		return "invalid_report"
	}
	if p.Gather || p.MCPSeconds > 0 || mode != "off" || p.ExaGateway != "" {
		var fields map[string]json.RawMessage
		if json.Unmarshal(report, &fields) != nil {
			return "invalid_report"
		}

		if p.Gather || p.MCPSeconds > 0 {
			fields["gather"], _ = json.Marshal(map[string]any{"found": found, "supplied": append([]signalEvidence{}, in.Matches...)})
		}
		if mode != "off" {
			sources := []pastIncident{}
			for _, item := range in.Past {
				item.Hypothesis = ""
				item.Fix = ""
				sources = append(sources, item)
			}
			fields["recall"], _ = json.Marshal(map[string]any{"mode": mode, "sources": sources})
		}
		if p.ExaGateway != "" {
			if len(results) > 0 && len(in.External) == 0 {
				fields["exa_omitted"] = json.RawMessage("true")
			}
			for i := range results {
				results[i].Text = ""
			}
			fields["exa"], _ = json.Marshal(results)
		}
		report, _ = json.Marshal(fields)
	}
	if _, err = h.authorizeRevision(ctx, &j.analysisJob); err != nil {
		return "github_access"
	}
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if err := j.authorize(ctx, tx); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE investigations i SET status='completed',report=$3,settings=NULL,finished_at=now()
 FROM workspace_repositories r WHERE i.workspace_id=$1 AND i.id=$2 AND i.status='running'
 AND (i.incident_id IS NULL OR EXISTS (SELECT 1 FROM signals e WHERE e.workspace_id=i.workspace_id AND e.id=i.signal_id AND e.incident_id=i.incident_id)) AND r.workspace_id=i.workspace_id AND r.github_repository_id=$4 AND r.investigation_settings=i.settings`, j.workspace, j.id, report, j.repo)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return pgx.ErrNoRows
		}
		if _, err = tx.Exec(ctx, `UPDATE signals SET investigated_at=now(),investigated_by=$3,analysis_id=(SELECT analysis_id FROM investigations WHERE workspace_id=$1 AND id=$4)
 WHERE workspace_id=$1 AND id=$2`, j.workspace, j.signal, j.user, j.id); err != nil {
			return err
		}
		return auditEvent(ctx, tx, j.workspace, j.user, "investigation_completed", map[string]any{"signal_id": j.signal, "id": j.id})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "settings_changed"
	}
	if err != nil {
		return "save_failed"
	}
	if p.LinearTeam != "" {
		h.publishLinearReport(parent, j, p, report)
	}
	return ""
}
