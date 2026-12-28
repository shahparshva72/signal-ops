package workspace

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/shahparshva72/signal-ops/apps/api/internal/signals"
)

type correlationPolicy struct {
	Enabled          bool `json:"enabled"`
	Minutes          int  `json:"minutes"`
	Threshold        int  `json:"threshold"`
	Reopen           bool `json:"reopen"`
	CrossEnvironment bool `json:"cross_environment"`
	CrossRepository  bool `json:"cross_repository"`
	Review           bool `json:"ai_review"`
}

func (p correlationPolicy) valid() bool {
	return p.Minutes >= 1 && p.Minutes <= 1440 && p.Threshold >= 1 && p.Threshold <= 100
}

// Time and scope are eligibility gates. A shared deployment alone is weak evidence.
func scoreSignals(a, b signals.Metadata, title, other string) (int, string) {
	if a.Trace != "" && a.Trace == b.Trace {
		return 100, "same trace"
	}
	score := 0
	var reasons []string
	add := func(x, y, label string, points int) {
		if x != "" && x == y {
			score += points
			reasons = append(reasons, label)
		}
	}
	add(a.Service, b.Service, "service", 35)
	add(a.Endpoint, b.Endpoint, "endpoint", 40)
	add(a.Error, b.Error, "error type", 40)
	add(a.Release, b.Release, "release", 10)
	add(strings.ToLower(title), strings.ToLower(other), "identical title", 75)
	for k, v := range a.Attributes {
		if v != "" && b.Attributes[k] == v {
			score += 15
			reasons = append(reasons, "shared attribute")
			break
		}
	}
	return min(100, score), strings.Join(reasons, ", ")
}

// Caller serializes writes using the workspace row. A repeated fingerprint keeps
// its assignment, including manual splits. Dismissal is sticky.
func assignIncident(ctx context.Context, tx pgx.Tx, ws, id, previous string, at time.Time, event signals.Event) error {
	var policy correlationPolicy
	var repo int64
	var observed time.Time
	err := tx.QueryRow(ctx, `SELECT w.correlation,s.repository_id,e.observed_at FROM signals e
 JOIN signal_sources s ON s.id=e.source_id AND s.workspace_id=e.workspace_id
 JOIN workspaces w ON w.id=e.workspace_id WHERE w.id=$1 AND e.id=$2`, ws, id).Scan(&policy, &repo, &observed)
	if err != nil {
		return err
	}
	if previous != "" {
		if at.Before(observed) {
			return nil
		}
		_, err = tx.Exec(ctx, `UPDATE incidents SET updated_at=now(),status=CASE WHEN status='resolved' AND $3 THEN 'open' ELSE status END WHERE workspace_id=$1 AND id=$2`, ws, previous, policy.Reopen)
		return err
	}
	target, reason := "", "No qualifying match"
	if !policy.Enabled {
		reason = "Automatic correlation off"
	} else {
		span := time.Duration(policy.Minutes) * time.Minute
		rows, err := tx.Query(ctx, `SELECT i.id::text,e.title,e.metadata,s.kind
 FROM signals e JOIN signal_sources s ON s.workspace_id=e.workspace_id AND s.id=e.source_id
 JOIN workspace_repositories r ON r.workspace_id=s.workspace_id AND r.github_repository_id=s.repository_id
 JOIN incidents i ON i.workspace_id=e.workspace_id AND i.id=e.incident_id
 WHERE e.workspace_id=$1 AND e.observed_at BETWEEN $2 AND $3 AND r.status='active'
 AND i.status IN ('open','investigating') AND ($4 OR s.repository_id=$5)
 AND ($6 OR coalesce(e.metadata->>'environment','')=$7)
 AND NOT EXISTS (SELECT 1 FROM signals x JOIN signal_sources xs ON xs.id=x.source_id AND xs.workspace_id=x.workspace_id
 WHERE x.workspace_id=e.workspace_id AND x.incident_id=e.incident_id AND
 ((NOT $4 AND xs.repository_id<>$5) OR (NOT $6 AND coalesce(x.metadata->>'environment','')<>$7)))
 ORDER BY e.observed_at DESC,e.id LIMIT 250`, ws, at.Add(-span), at.Add(span), policy.CrossRepository, repo, policy.CrossEnvironment, event.Environment)
		if err != nil {
			return err
		}
		defer rows.Close()
		best := policy.Threshold - 1
		for rows.Next() {
			var candidate, title, kind string
			var m signals.Metadata
			if err := rows.Scan(&candidate, &title, &m, &kind); err != nil {
				return err
			}
			score, why := scoreSignals(event.Metadata, m, event.Title, title)
			if score > best {
				best = score
				target = candidate
				reason = fmt.Sprintf("%d/100 · %s · %s", score, kind, why)
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	if target == "" {
		err = tx.QueryRow(ctx, `INSERT INTO incidents(workspace_id) VALUES($1) RETURNING id::text`, ws).Scan(&target)
	} else {
		_, err = tx.Exec(ctx, `UPDATE incidents SET updated_at=now() WHERE workspace_id=$1 AND id=$2`, ws, target)
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE signals SET incident_id=$3,match_reason=$4 WHERE workspace_id=$1 AND id=$2`, ws, id, target, reason)
	return err
}

func metadataJSON(e signals.Event) []byte { b, _ := json.Marshal(e.Metadata); return b }
