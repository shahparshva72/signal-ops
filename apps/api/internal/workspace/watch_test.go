package workspace_test

import (
	"context"
	ghub "github.com/shahparshva72/signal-ops/apps/api/internal/integrations/github"
	"strings"
	"testing"
)

func TestAutomaticInvestigations(t *testing.T) {
	h, worker, owner, ws, url := enabledInvestigation(t, 1)
	ctx := context.Background()
	db := worker.TestDatabase()
	exec := func(q string) {
		t.Helper()
		if _, err := db.Exec(ctx, q, ws); err != nil {
			t.Fatal(err)
		}
	}
	save := func(level string, want int) {
		t.Helper()
		body := strings.Replace(settings, `"daily":2`, `"daily":1,"watch":"`+level+`"`, 1)
		if r := owner.request("PUT", url, body); r.Code != want {
			t.Fatal(r.Code, r.Body.String())
		}
	}
	scan := func(want int) {
		t.Helper()
		if err := worker.ScanTestWatch(ctx); err != nil {
			t.Fatal(err)
		}
		var runs, events int
		if err := db.QueryRow(ctx, `SELECT coalesce((SELECT sum(runs) FROM investigation_usage WHERE workspace_id=$1),0),
 (SELECT count(*) FROM workspace_audit_events WHERE workspace_id=$1 AND event_type='investigation_queued' AND metadata->>'automatic'='true')`, ws).Scan(&runs, &events); err != nil || runs != want || events != want {
			t.Fatal(err, runs, events, want)
		}
	}
	exec(`WITH i AS (INSERT INTO incidents(workspace_id) VALUES($1) RETURNING id) UPDATE signals SET incident_id=i.id FROM i WHERE workspace_id=$1`)
	scan(0)
	save("all", 400)
	save("critical", 200)
	if m := viewOf(t, owner, url).Monitoring; m == nil || m.Owner != "owner" || m.LastScan != nil {
		t.Fatalf("initial monitoring: %+v", m)
	}
	exec(`UPDATE workspace_members SET joined_at=now()-interval '2 hours' WHERE workspace_id=$1`)
	scan(0)
	exec(`UPDATE workspace_repositories SET watch_since=now()-interval '1 hour' WHERE workspace_id=$1`)
	scan(0)
	exec(`UPDATE signals SET severity='critical' WHERE workspace_id=$1`)
	exec(`UPDATE incidents SET status='resolved' WHERE workspace_id=$1`)
	scan(0)
	exec(`UPDATE incidents SET status='open' WHERE workspace_id=$1`)
	h.mock.setRepositories(42)
	if err := worker.ScanTestWatch(ctx); err == nil {
		t.Fatal("expected GitHub access denial")
	}
	h.mock.setRepositories(42, ghub.Repository{ID: 99, FullName: "team/service"})
	save("", 200)
	if viewOf(t, owner, url).Monitoring != nil {
		t.Fatal("monitoring visible after opt-out")
	}
	scan(0)
	save("error", 200)
	exec(`UPDATE workspace_repositories SET watch_since=now()-interval '1 hour' WHERE workspace_id=$1`)
	exec(`UPDATE signals SET severity='error' WHERE workspace_id=$1`)
	scan(1)
	var incident string
	if err := db.QueryRow(ctx, `SELECT incident_id::text FROM investigations WHERE workspace_id=$1`, ws).Scan(&incident); err != nil {
		t.Fatal(err)
	}
	v := viewOf(t, owner, url+"?incident="+incident)
	if v.Monitoring == nil || v.Monitoring.LastScan == nil || v.Monitoring.Stale || len(v.History) != 1 || !v.History[0].Automatic {
		t.Fatalf("scheduled run: %+v", v)
	}
	process(t, worker, &scriptedAgent{})
	var completed int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM investigations WHERE workspace_id=$1 AND status='completed' AND incident_id IS NOT NULL`, ws).Scan(&completed); err != nil || completed != 1 {
		t.Fatal("automatic report", err, completed)
	}
	exec(`UPDATE workspaces SET investigation_limit=2 WHERE id=$1`)
	scan(1)
	exec(`UPDATE workspaces SET investigation_limit=1 WHERE id=$1`)
	exec(`WITH i AS (INSERT INTO incidents(workspace_id) VALUES($1) RETURNING id) UPDATE signals SET incident_id=i.id FROM i WHERE workspace_id=$1 AND signals.id NOT IN (SELECT signal_id FROM investigations WHERE workspace_id=$1)`)
	scan(1)
	exec(`UPDATE workspaces SET investigation_limit=2 WHERE id=$1`)
	scan(2)
	exec(`UPDATE investigations SET status='failed',failure='interrupted',settings=NULL,finished_at=now() WHERE workspace_id=$1 AND status='queued'`)
	exec(`UPDATE workspaces SET investigation_limit=3 WHERE id=$1`)
	scan(2)
}
