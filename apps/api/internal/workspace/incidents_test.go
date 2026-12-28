package workspace_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	ghub "github.com/shahparshva72/signal-ops/apps/api/internal/integrations/github"
	"github.com/shahparshva72/signal-ops/apps/api/internal/testdb"
	"github.com/shahparshva72/signal-ops/apps/api/migrations"
)

type incidentRow struct {
	ID, Status, Severity        string
	Sources, Groups, Deliveries int
	Timeline                    []struct {
		ID, Title string
		Reason    string `json:"match_reason"`
	}
}

func TestIncidentLifecycle(t *testing.T) {
	h, worker, owner, ws, _ := enabledInvestigation(t, 10)
	root := "/api/workspaces/" + ws
	path := root + "/incidents"
	member := h.login("member")
	if r := member.request("GET", path, ""); r.Code != 404 {
		t.Fatal("workspace disclosed")
	}
	addMember(t, owner, ws, "member", "member", 201)
	if r := member.request("POST", path, "{}"); r.Code != 403 {
		t.Fatal("member mutation")
	}
	if r := owner.requestCSRF("POST", path, "{}", false); r.Code != 403 {
		t.Fatal("missing CSRF")
	}
	const token = "incident-fixture-secret-123456789"
	source := func(kind string, repo int) string {
		t.Helper()
		r := owner.request("POST", root+"/sources", fmt.Sprintf(`{"kind":%q,"project":%q,"repository_id":%d,"secret":%q}`, kind, kind, repo, token))
		var result struct{ ID string }
		if r.Code != 201 || json.Unmarshal(r.Body.Bytes(), &result) != nil {
			t.Fatal(r.Body.String())
		}
		return result.ID
	}
	deliver := func(id, body string) int {
		req := httptest.NewRequest("POST", "/api/ingest/"+id, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		return h.serve(req).Code
	}
	list := func(n int) []incidentRow {
		t.Helper()
		var board struct{ Items []incidentRow }
		r := member.request("GET", path, "")
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &board) != nil || len(board.Items) != n || strings.Contains(r.Body.String(), "CANARY") {
			t.Fatalf("expected %d incidents, got %d %s", n, r.Code, r.Body.String())
		}
		return board.Items
	}
	edit := func(body string, status int) {
		t.Helper()
		if r := owner.request("POST", path, body); r.Code != status {
			t.Fatal(body, r.Code, r.Body.String())
		}
	}
	const policy = `{"action":"settings","policy":{"enabled":true,"threshold":75,"minutes":30,"reopen":true,"ai_review":true}}`
	edit(strings.Replace(policy, "75", "101", 1), 400)
	edit(policy, 200)
	first := source("mcp", 99)
	second := source("grafana", 99)
	defaults := root + "/sources/" + first + "/incident-defaults"
	if r := member.request("POST", defaults, `{"service":"orders"}`); r.Code != 403 {
		t.Fatal("member edited defaults")
	}
	if r := owner.request("POST", defaults, `{"service":"orders","environment":"fallback"}`); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	const mcp = `{"title":"payment declined","id":"first","severity":"error","environment":"prod","endpoint":"/pay?secret=CANARY","timestamp":"2026-12-01T10:00:00Z"}`
	const grafana = `{"alerts":[{"fingerprint":"f","startsAt":"2026-12-01T10:01:00Z","status":"firing","labels":{"alertname":"latency","service":"orders","environment":"prod","endpoint":"/pay"}}]}`
	codes := concurrentRequests(2, func(i int) (int, string) {
		if i == 0 {
			return deliver(first, mcp), ""
		}
		return deliver(second, grafana), ""
	})
	if codes[0] != 200 || codes[1] != 200 || deliver(first, mcp) != 200 {
		t.Fatal(codes)
	}
	item := list(1)[0]
	if item.Groups != 2 || item.Sources != 2 || item.Deliveries != 2 || item.Severity != "error" || !strings.Contains(item.Timeline[0].Reason+item.Timeline[1].Reason, "75/100") {
		t.Fatal(item)
	}
	id := item.ID
	signal := item.Timeline[0].ID
	url := root + "/signals/" + signal + "/investigations?incident=" + id
	if r := owner.request("POST", url, ""); r.Code != 202 {
		t.Fatal(r.Body.String())
	}
	agent := &scriptedAgent{}
	process(t, worker, agent)
	if len(agent.prompts) != 1 || !strings.Contains(agent.prompts[0], "payment declined") || !strings.Contains(agent.prompts[0], "latency") || strings.Contains(agent.prompts[0], "nearby order failure") || !strings.Contains(agent.prompts[0], "assess the correlation") {
		t.Fatal("incident context incorrect")
	}
	if v := viewOf(t, owner, url); len(v.History) != 1 || v.History[0].Status != "completed" {
		t.Fatal("missing report")
	}
	if r := owner.request("GET", strings.Split(url, "?")[0], ""); strings.Contains(r.Body.String(), "hypothesis") {
		t.Fatal("scope leak")
	}
	edit(fmt.Sprintf(`{"action":"split","id":%q,"signal":%q}`, id, signal), 200)
	var split string
	for _, i := range list(2) {
		if i.ID != id {
			split = i.ID
		}
	}
	if r := owner.request("POST", url, ""); r.Code != 404 {
		t.Fatal("moved signal still accessible as member")
	}
	merge := func(from, to string, status int) {
		edit(fmt.Sprintf(`{"action":"merge","id":%q,"target":%q}`, from, to), status)
	}
	merge(split, id, 200)
	list(1)
	status := func(s string) { edit(fmt.Sprintf(`{"action":"status","id":%q,"status":%q}`, id, s), 200) }
	status("investigating")
	status("resolved")
	if deliver(first, mcp) != 200 || list(1)[0].Status != "resolved" {
		t.Fatal("duplicate reopened")
	}
	if deliver(first, strings.Replace(mcp, "first", "new", 1)) != 200 || list(1)[0].Status != "open" {
		t.Fatal("recurrence did not reopen")
	}
	status("dismissed")
	if deliver(first, strings.Replace(mcp, "first", "another", 1)) != 200 || list(1)[0].Status != "dismissed" {
		t.Fatal("dismissal lost")
	}
	status("open")
	if deliver(first, strings.NewReplacer("prod", "dev", "first", "dev").Replace(mcp)) != 200 {
		t.Fatal("environment delivery")
	}
	dev := list(2)[0].ID
	merge(dev, id, 409)
	h.mock.setRepositories(42, ghub.Repository{ID: 99, FullName: "team/service"}, ghub.Repository{ID: 98, FullName: "team/other"})
	if r := owner.request("POST", root+"/repositories", `{"repository_id":98,"installation_id":42}`); r.Code != 200 {
		t.Fatal(r.Code)
	}
	third := source("generic", 98)
	if deliver(third, mcp) != 200 {
		t.Fatal("other repo")
	}
	other := list(3)[0].ID
	merge(other, id, 409)
	edit(strings.Replace(policy, `"enabled":true`, `"enabled":false,"cross_repository":true,"cross_environment":true`, 1), 200)
	merge(other, id, 200)
	merge(dev, id, 200)
	list(1)
	if deliver(first, strings.NewReplacer("first", "off", "payment declined", "new failure").Replace(mcp)) != 200 {
		t.Fatal("delivery")
	}
	list(2)
	edit(policy, 200)
	if deliver(first, strings.NewReplacer("first", "late", "payment declined", "late", "10:00", "13:00").Replace(mcp)) != 200 {
		t.Fatal("late event")
	}
	list(3)
	// Verify a genuine time boundary independently from mixed-scope incidents.
	if deliver(first, strings.NewReplacer("first", "far", "payment declined", "far away", "10:00", "14:00").Replace(mcp)) != 200 {
		t.Fatal("outside window")
	}
	list(4)
	edit(strings.Replace(policy, "75", "80", 1), 200)
	if deliver(first, strings.NewReplacer("first", "weak", "payment declined", "weak", "10:00", "14:02").Replace(mcp)) != 200 {
		t.Fatal("weak match")
	}
	list(5)
	if _, err := worker.TestDatabase().Exec(context.Background(), "DELETE FROM signal_sources WHERE workspace_id=$1", ws); err != nil {
		t.Fatal(err)
	}
	list(0)
	var count int
	if err := worker.TestDatabase().QueryRow(context.Background(), "SELECT count(*) FROM incidents WHERE workspace_id=$1", ws).Scan(&count); err != nil || count != 0 {
		t.Fatal("orphaned incidents", err, count)
	}
}

func TestIncidentMigration(t *testing.T) {
	ctx := context.Background()
	tx := testdb.TxThrough(t, 8)
	_, err := tx.Exec(ctx, `INSERT INTO workspaces(name,slug) VALUES('Example','example');
 INSERT INTO workspace_repositories(workspace_id,github_repository_id,github_installation_id,full_name,private) SELECT id,99,42,'team/api',false FROM workspaces;
 INSERT INTO signal_sources(workspace_id,repository_id,kind,project,secret) SELECT id,99,'generic','test','dummy' FROM workspaces;
 INSERT INTO signals(workspace_id,source_id,title,severity,fingerprint) SELECT workspace_id,id,'Timeout','error',k FROM signal_sources CROSS JOIN (VALUES('a'),('b')) AS keys(k);`)
	if err != nil {
		t.Fatal(err)
	}
	for _, direction := range []string{"up", "down", "up"} {
		sql, err := migrations.Files.ReadFile("000009_incidents." + direction + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec(ctx, string(sql)); err != nil {
			t.Fatal(err)
		}
		query := "SELECT count(*) FROM signals"
		if direction == "up" {
			query = "SELECT count(DISTINCT incident_id) FROM signals WHERE observed_at=last_seen"
		}
		var n int
		if err = tx.QueryRow(ctx, query).Scan(&n); err != nil || n != 2 {
			t.Fatalf("%s migration: %v count %d", direction, err, n)
		}
	}
}
