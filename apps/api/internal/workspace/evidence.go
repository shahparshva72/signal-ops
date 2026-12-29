package workspace

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

type signalEvidence struct {
	ID       string    `json:"id"`
	Provider string    `json:"provider"`
	Title    string    `json:"title"`
	Observed time.Time `json:"observed_at"`
	Reason   string    `json:"reason"`
}

// Match normalized fields in PostgreSQL. Never export raw trace IDs, labels,
// connector credentials or arbitrary event attributes to the model.
func (j investigationJob) gather(ctx context.Context, tx pgx.Tx) ([]signalEvidence, error) {
	rows, err := tx.Query(ctx, `WITH recent AS MATERIALIZED (
 SELECT e.id,e.title,e.observed_at,s.kind,e.metadata AS m,a.metadata AS anchor
 FROM signals a
 JOIN signals e ON e.workspace_id=a.workspace_id AND e.source_id<>a.source_id
 JOIN signal_sources s ON s.workspace_id=e.workspace_id AND s.id=e.source_id
 JOIN incidents i ON i.workspace_id=e.workspace_id AND i.id=e.incident_id
 WHERE a.workspace_id=$1 AND a.id=$2 AND s.repository_id=$3
 AND i.status IN ('open','investigating') AND e.incident_id<>a.incident_id
 AND e.observed_at BETWEEN a.observed_at-interval '30 minutes' AND a.observed_at+interval '30 minutes'
 AND (e.metadata->>'environment') IS NOT DISTINCT FROM (a.metadata->>'environment')
 ORDER BY e.observed_at DESC,e.id LIMIT 100
 ), ranked AS (
 SELECT *,CASE
 WHEN nullif(m->>'trace_id','')=anchor->>'trace_id' THEN 1
 WHEN nullif(m->>'service','')=anchor->>'service' THEN CASE
 WHEN nullif(m->>'endpoint','')=anchor->>'endpoint' THEN 2
 WHEN nullif(m->>'release','')=anchor->>'release' THEN 3 END
 END AS priority FROM recent)
 SELECT id::text,kind,left(title,240),observed_at,
 CASE priority WHEN 1 THEN 'Same trace' WHEN 2 THEN 'Same service and endpoint' ELSE 'Same service and release' END
 FROM ranked WHERE priority IS NOT NULL ORDER BY priority,observed_at DESC,id LIMIT 3`, j.workspace, j.signal, j.repo)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[signalEvidence])
}
