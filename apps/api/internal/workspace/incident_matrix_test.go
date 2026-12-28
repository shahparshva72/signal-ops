package workspace_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	ghub "github.com/shahparshva72/signal-ops/apps/api/internal/integrations/github"
	"github.com/shahparshva72/signal-ops/apps/api/internal/workspace"
)

const fixtureToken = "incident-matrix-secret-0123456789"

// incidentFixture drives the real ingestion path against PostgreSQL.
type incidentFixture struct {
	t      *testing.T
	h      *testHarness
	worker *workspace.Handler
	owner  *sessionClient
	ws     string
	root   string
	seq    int
}

func newIncidentFixture(t *testing.T) *incidentFixture {
	t.Helper()
	h, worker, owner, ws, _ := enabledInvestigation(t, 100)
	return &incidentFixture{t: t, h: h, worker: worker, owner: owner, ws: ws, root: "/api/workspaces/" + ws}
}

func (f *incidentFixture) sourceIn(client *sessionClient, root, kind string, repo int) string {
	f.t.Helper()
	f.seq++
	r := client.request("POST", root+"/sources", fmt.Sprintf(`{"kind":%q,"project":"p%d","repository_id":%d,"secret":%q}`, kind, f.seq, repo, fixtureToken))
	var result struct{ ID string }
	if r.Code != 201 || json.Unmarshal(r.Body.Bytes(), &result) != nil {
		f.t.Fatal(r.Body.String())
	}
	return result.ID
}

func (f *incidentFixture) source(kind string) string { return f.sourceIn(f.owner, f.root, kind, 99) }

func (f *incidentFixture) deliver(source string, event map[string]any) int {
	body, _ := json.Marshal(event)
	req := httptest.NewRequest("POST", "/api/ingest/"+source, strings.NewReader(string(body)))
	req.Header.Set("Authorization", "Bearer "+fixtureToken)
	return f.h.serve(req).Code
}

// send delivers a webhook event with a unique delivery ID and a fingerprint derived from its title.
func (f *incidentFixture) send(source, title string, at time.Time, fields map[string]any) {
	f.t.Helper()
	f.seq++
	event := map[string]any{"id": fmt.Sprintf("d%d", f.seq), "title": title, "severity": "error", "fingerprint": title, "timestamp": at.Format(time.RFC3339)}
	for k, v := range fields {
		event[k] = v
	}
	if code := f.deliver(source, event); code != 200 {
		f.t.Fatalf("delivery %q: %d", title, code)
	}
}

func (f *incidentFixture) incidentOf(title string) string {
	f.t.Helper()
	var id string
	if err := f.worker.TestDatabase().QueryRow(context.Background(), `SELECT incident_id::text FROM signals WHERE title=$1 ORDER BY first_seen DESC LIMIT 1`, title).Scan(&id); err != nil {
		f.t.Fatalf("%s: %v", title, err)
	}
	return id
}

func (f *incidentFixture) scalar(query string, args ...any) string {
	f.t.Helper()
	var v string
	if err := f.worker.TestDatabase().QueryRow(context.Background(), query, args...).Scan(&v); err != nil {
		f.t.Fatal(query, err)
	}
	return v
}

func (f *incidentFixture) edit(body string) (int, string) {
	r := f.owner.request("POST", f.root+"/incidents", body)
	return r.Code, responseError(r)
}

func (f *incidentFixture) policy(p map[string]any) {
	f.t.Helper()
	base := map[string]any{"enabled": true, "minutes": 30, "threshold": 75, "reopen": true, "cross_environment": false, "cross_repository": false, "ai_review": false}
	for k, v := range p {
		base[k] = v
	}
	body, _ := json.Marshal(map[string]any{"action": "settings", "policy": base})
	if code, _ := f.edit(string(body)); code != 200 {
		f.t.Fatal("policy", code)
	}
}

func day(n int) time.Time { return time.Date(2026, 10, n, 10, 0, 0, 0, time.UTC) }

func TestCorrelationDecisions(t *testing.T) {
	f := newIncidentFixture(t)
	a, b := f.source("generic"), f.source("generic")
	if got := f.scalar(`SELECT correlation::text FROM workspaces WHERE id=$1`, f.ws); !strings.Contains(got, `"minutes": 30`) || !strings.Contains(got, `"threshold": 75`) ||
		!strings.Contains(got, `"enabled": true`) || !strings.Contains(got, `"reopen": true`) || !strings.Contains(got, `"ai_review": false`) ||
		!strings.Contains(got, `"cross_repository": false`) || !strings.Contains(got, `"cross_environment": false`) {
		t.Fatal("defaults", got)
	}
	type fields = map[string]any
	n := 0
	for _, tc := range []struct {
		name          string
		first, second fields
		gap           time.Duration
		sameTitle     bool
		together      bool
	}{
		{"service only", fields{"service": "api"}, fields{"service": "api"}, time.Minute, false, false},
		{"release only", fields{"release": "v1"}, fields{"release": "v1"}, time.Minute, false, false},
		{"endpoint only", fields{"endpoint": "/pay"}, fields{"endpoint": "/pay"}, time.Minute, false, false},
		{"error type only", fields{"error_type": "TypeError"}, fields{"error_type": "TypeError"}, time.Minute, false, false},
		{"service and release", fields{"service": "api", "release": "v1"}, fields{"service": "api", "release": "v1"}, time.Minute, false, false},
		{"service, release and attribute", fields{"service": "api", "release": "v1", "attributes": fields{"zone": "a"}}, fields{"service": "api", "release": "v1", "attributes": fields{"zone": "a"}}, time.Minute, false, false},
		{"service and endpoint", fields{"service": "api", "endpoint": "/pay"}, fields{"service": "api", "endpoint": "/pay"}, time.Minute, false, true},
		{"service and error type", fields{"service": "api", "error_type": "TypeError"}, fields{"service": "api", "error_type": "TypeError"}, time.Minute, false, true},
		{"endpoint and error type", fields{"endpoint": "/pay", "error_type": "TypeError"}, fields{"endpoint": "/pay", "error_type": "TypeError"}, time.Minute, false, true},
		{"endpoint query string is ignored", fields{"service": "api", "endpoint": "/pay?card=1"}, fields{"service": "api", "endpoint": "/pay#top"}, time.Minute, false, true},
		{"trace inside the window", fields{"trace_id": "t1"}, fields{"trace_id": "t1"}, 29 * time.Minute, false, true},
		{"trace exactly at the window edge", fields{"trace_id": "t2"}, fields{"trace_id": "t2"}, 30 * time.Minute, false, true},
		{"trace one second outside the window", fields{"trace_id": "t3"}, fields{"trace_id": "t3"}, 30*time.Minute + time.Second, false, false},
		{"earlier event inside the window", fields{"trace_id": "t4"}, fields{"trace_id": "t4"}, -20 * time.Minute, false, true},
		{"identical title", fields{}, fields{}, time.Minute, true, true},
		{"identical title outside the window", fields{}, fields{}, 2 * time.Hour, true, false},
		{"unrelated", fields{"service": "api", "endpoint": "/pay", "error_type": "TypeError"}, fields{"service": "auth", "endpoint": "/login", "error_type": "Timeout"}, time.Minute, false, false},
		{"missing metadata never matches", fields{}, fields{}, time.Minute, false, false},
		{"empty strings never match", fields{"service": "", "endpoint": "", "trace_id": ""}, fields{"service": "", "endpoint": "", "trace_id": ""}, time.Minute, false, false},
		{"different environment", fields{"service": "api", "endpoint": "/pay", "environment": "production"}, fields{"service": "api", "endpoint": "/pay", "environment": "staging"}, time.Minute, false, false},
		{"one side without environment", fields{"trace_id": "t5", "environment": "production"}, fields{"trace_id": "t5"}, time.Minute, false, false},
		{"same environment", fields{"service": "api", "endpoint": "/pay", "environment": "production"}, fields{"service": "api", "endpoint": "/pay", "environment": "production"}, time.Minute, false, true},
	} {
		n++
		first, second := fmt.Sprintf("case %d first", n), fmt.Sprintf("case %d second", n)
		if tc.sameTitle {
			first, second = fmt.Sprintf("Case %d Shared Title", n), fmt.Sprintf("case %d shared title", n)
		}
		at := day(1).Add(time.Duration(n) * 24 * time.Hour)
		f.send(a, first, at, tc.first)
		f.send(b, second, at.Add(tc.gap), tc.second)
		if got := f.incidentOf(first) == f.incidentOf(second); got != tc.together {
			t.Errorf("%s: together=%v, want %v (%s)", tc.name, got, tc.together, f.scalar(`SELECT match_reason FROM signals WHERE title=$1`, second))
		}
	}
	if reason := f.scalar(`SELECT match_reason FROM signals WHERE title='case 7 second'`); reason != "75/100 · generic · service, endpoint" {
		t.Errorf("explanation: %q", reason)
	}
	if reason := f.scalar(`SELECT match_reason FROM signals WHERE title='case 1 second'`); reason != "No qualifying match" {
		t.Errorf("explanation: %q", reason)
	}
}

func TestCorrelationThresholdWindowAndTies(t *testing.T) {
	f := newIncidentFixture(t)
	a, b := f.source("generic"), f.source("generic")
	type fields = map[string]any
	pair := func(n int, gap time.Duration, x, y fields) bool {
		t.Helper()
		first, second := fmt.Sprintf("pair %d a", n), fmt.Sprintf("pair %d b", n)
		at := day(1).Add(time.Duration(n) * 24 * time.Hour)
		f.send(a, first, at, x)
		f.send(b, second, at.Add(gap), y)
		return f.incidentOf(first) == f.incidentOf(second)
	}
	strong := fields{"service": "api", "endpoint": "/pay"}
	for i, tc := range []struct {
		threshold int
		want      bool
	}{{74, true}, {75, true}, {76, false}, {100, false}, {1, true}} {
		f.policy(map[string]any{"threshold": tc.threshold})
		if got := pair(i+1, time.Minute, strong, strong); got != tc.want {
			t.Errorf("threshold %d: together=%v", tc.threshold, got)
		}
	}
	// Several shared attributes count once: 35 + 15 = 50.
	many := fields{"service": "api", "attributes": fields{"zone": "a", "tier": "app", "team": "pay"}}
	f.policy(map[string]any{"threshold": 51})
	if pair(10, time.Minute, many, many) {
		t.Error("shared attributes were counted more than once")
	}
	f.policy(map[string]any{"threshold": 50})
	if !pair(11, time.Minute, many, many) {
		t.Error("service and one shared attribute should reach 50")
	}
	// The score never exceeds 100, so a threshold of 100 still needs a trace or a full match.
	f.policy(map[string]any{"threshold": 100})
	if !pair(12, time.Minute, fields{"trace_id": "x"}, fields{"trace_id": "x"}) {
		t.Error("a trace should reach 100")
	}
	for i, tc := range []struct {
		minutes int
		gap     time.Duration
		want    bool
	}{{1, time.Minute, true}, {1, time.Minute + time.Second, false}, {1440, 24 * time.Hour, true}, {1440, 24*time.Hour + time.Second, false}} {
		f.policy(map[string]any{"minutes": tc.minutes})
		// Days are spaced out so that a 24 hour window cannot reach a neighbour.
		if got := pair(20+i*3, tc.gap, fields{"trace_id": fmt.Sprint("w", i)}, fields{"trace_id": fmt.Sprint("w", i)}); got != tc.want {
			t.Errorf("window %d minutes, gap %s: together=%v", tc.minutes, tc.gap, got)
		}
	}
	for _, bad := range []map[string]any{{"threshold": 0}, {"threshold": -5}, {"threshold": 101}, {"minutes": 0}, {"minutes": -1}, {"minutes": 1441}} {
		body, _ := json.Marshal(map[string]any{"action": "settings", "policy": bad})
		if code, _ := f.edit(string(body)); code != 400 {
			t.Errorf("accepted %v: %d", bad, code)
		}
	}
	if code, _ := f.edit(`{"action":"settings","policy":{"minutes":"soon"}}`); code != 400 {
		t.Error("accepted a non-numeric window")
	}

	// Two incidents score the same against a new event: the most recently observed wins, every time.
	f.policy(nil)
	at := day(1).Add(60 * 24 * time.Hour)
	f.send(a, "tie older", at, fields{"service": "tie", "endpoint": "/t"})
	f.send(a, "tie newer", at.Add(2*time.Minute), fields{"service": "tie", "error_type": "E"})
	if f.incidentOf("tie older") == f.incidentOf("tie newer") {
		t.Fatal("tie fixtures merged")
	}
	for i := 0; i < 3; i++ {
		title := fmt.Sprint("tie candidate ", i)
		f.send(b, title, at.Add(time.Minute), fields{"service": "tie", "endpoint": "/t", "error_type": "E", "release": fmt.Sprint(i)})
		if f.incidentOf(title) != f.incidentOf("tie newer") {
			t.Fatalf("tie %d was not broken towards the latest observation", i)
		}
	}

	// Changing the rules never reorganizes what is already assigned.
	before := f.scalar(`SELECT string_agg(id::text||':'||incident_id::text,',' ORDER BY id) FROM signals WHERE workspace_id=$1 AND incident_id IS NOT NULL`, f.ws)
	f.policy(map[string]any{"threshold": 1, "minutes": 1440, "cross_environment": true, "cross_repository": true})
	f.policy(map[string]any{"enabled": false})
	if after := f.scalar(`SELECT string_agg(id::text||':'||incident_id::text,',' ORDER BY id) FROM signals WHERE workspace_id=$1 AND incident_id IS NOT NULL`, f.ws); after != before {
		t.Error("saving settings moved existing signal groups")
	}
	f.send(a, "off one", at.Add(100*time.Hour), fields{"trace_id": "off"})
	f.send(b, "off two", at.Add(100*time.Hour), fields{"trace_id": "off"})
	if f.incidentOf("off one") == f.incidentOf("off two") || f.scalar(`SELECT match_reason FROM signals WHERE title='off two'`) != "Automatic correlation off" {
		t.Error("correlation ran while switched off")
	}
}

func TestCorrelationScopeAndIsolation(t *testing.T) {
	f := newIncidentFixture(t)
	type fields = map[string]any
	f.h.mock.setRepositories(42, ghub.Repository{ID: 99, FullName: "team/service"}, ghub.Repository{ID: 98, FullName: "team/other"})
	if r := f.owner.request("POST", f.root+"/repositories", `{"repository_id":98,"installation_id":42}`); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	same, otherRepo := f.source("generic"), f.sourceIn(f.owner, f.root, "generic", 98)
	second := createWorkspace(t, f.owner, "Other tenant")
	secondRoot := "/api/workspaces/" + second.ID
	if r := f.owner.request("POST", secondRoot+"/repositories", `{"repository_id":99,"installation_id":42}`); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	foreign := f.sourceIn(f.owner, secondRoot, "generic", 99)
	trace := fields{"trace_id": "shared-trace", "service": "api", "endpoint": "/pay", "error_type": "E"}
	f.send(same, "home", day(1), trace)
	f.send(otherRepo, "other repository", day(1), trace)
	f.send(foreign, "other workspace", day(1), trace)
	if f.incidentOf("home") == f.incidentOf("other repository") {
		t.Error("grouped across repositories without opt-in")
	}
	if f.incidentOf("home") == f.incidentOf("other workspace") {
		t.Fatal("grouped across workspaces")
	}
	// Opting in to both wider scopes in one workspace still never crosses tenants.
	f.policy(map[string]any{"cross_repository": true, "cross_environment": true})
	body, _ := json.Marshal(map[string]any{"action": "settings", "policy": map[string]any{"enabled": true, "minutes": 30, "threshold": 1, "cross_repository": true, "cross_environment": true}})
	if r := f.owner.request("POST", secondRoot+"/incidents", string(body)); r.Code != 200 {
		t.Fatal(r.Code)
	}
	f.send(otherRepo, "other repository later", day(1).Add(time.Minute), trace)
	f.send(same, "staging", day(1).Add(time.Minute), fields{"trace_id": "shared-trace", "environment": "staging"})
	f.send(foreign, "other workspace later", day(1).Add(time.Minute), trace)
	if f.incidentOf("other repository later") != f.incidentOf("home") && f.incidentOf("other repository later") != f.incidentOf("other repository") {
		t.Error("cross-repository opt-in had no effect")
	}
	if f.incidentOf("staging") == f.incidentOf("other workspace") {
		t.Fatal("grouped across workspaces")
	}
	if got := f.scalar(`SELECT count(*)::text FROM signals e JOIN incidents i ON i.id=e.incident_id WHERE e.workspace_id<>i.workspace_id`); got != "0" {
		t.Fatal("a signal points at another workspace's incident")
	}

	// Identifiers from another workspace are never accepted.
	home, away := f.incidentOf("home"), f.incidentOf("other workspace")
	awaySignal := f.scalar(`SELECT id::text FROM signals WHERE title='other workspace'`)
	homeSignal := f.scalar(`SELECT id::text FROM signals WHERE title='home'`)
	for name, body := range map[string]string{
		"merge foreign into home": fmt.Sprintf(`{"action":"merge","id":%q,"target":%q}`, away, home),
		"merge home into foreign": fmt.Sprintf(`{"action":"merge","id":%q,"target":%q}`, home, away),
		"status of foreign":       fmt.Sprintf(`{"action":"status","id":%q,"status":"dismissed"}`, away),
		"split foreign signal":    fmt.Sprintf(`{"action":"split","id":%q,"signal":%q}`, home, awaySignal),
		"split foreign incident":  fmt.Sprintf(`{"action":"split","id":%q,"signal":%q}`, away, homeSignal),
	} {
		if code, _ := f.edit(body); code != 404 && code != 400 {
			t.Errorf("%s: %d", name, code)
		}
	}
	if f.incidentOf("other workspace") != away || f.scalar(`SELECT status FROM incidents WHERE id=$1`, away) != "open" {
		t.Fatal("a cross-workspace edit took effect")
	}
	for _, path := range []string{
		f.root + "/signals/" + awaySignal + "/investigations?incident=" + away,
		f.root + "/signals/" + homeSignal + "/investigations?incident=" + away,
		f.root + "/sources/" + foreign + "/incident-defaults",
	} {
		if r := f.owner.request("POST", path, `{"service":"x"}`); r.Code != 404 {
			t.Errorf("%s: %d", path, r.Code)
		}
	}
	if r := f.owner.request("GET", f.root+"/incidents", ""); strings.Contains(r.Body.String(), "other workspace") {
		t.Fatal("the board shows another workspace's signal")
	}

	// Roles: members read, only managers change, strangers see nothing.
	member, stranger := f.h.login("member"), f.h.login("other")
	addMember(t, f.owner, f.ws, "member", "member", 201)
	if r := member.request("GET", f.root+"/incidents", ""); r.Code != 200 {
		t.Error("member cannot read incidents", r.Code)
	}
	for _, body := range []string{`{"action":"settings","policy":{"minutes":5,"threshold":5}}`, fmt.Sprintf(`{"action":"status","id":%q,"status":"dismissed"}`, home)} {
		if r := member.request("POST", f.root+"/incidents", body); r.Code != 403 {
			t.Error("member changed incidents", r.Code)
		}
		if r := stranger.request("POST", f.root+"/incidents", body); r.Code != 404 {
			t.Error("stranger reached incidents", r.Code)
		}
		if r := f.owner.requestCSRF("POST", f.root+"/incidents", body, false); r.Code != 403 {
			t.Error("edit without CSRF", r.Code)
		}
	}
	if r := stranger.request("GET", f.root+"/incidents", ""); r.Code != 404 {
		t.Error("stranger read incidents", r.Code)
	}
	if r := member.request("POST", f.root+"/signals/"+homeSignal+"/investigations?incident="+home, ""); r.Code != 403 {
		t.Error("member started an incident investigation", r.Code)
	}
}

func TestIncidentRecurrenceAndOrdering(t *testing.T) {
	f := newIncidentFixture(t)
	src := f.source("generic")
	at := day(5)
	event := func(id, title string, when time.Time) map[string]any {
		return map[string]any{"id": id, "title": title, "severity": "error", "fingerprint": "recurring", "service": "api", "timestamp": when.Format(time.RFC3339)}
	}
	status := func(want string) {
		t.Helper()
		if got := f.scalar(`SELECT i.status FROM incidents i JOIN signals e ON e.incident_id=i.id WHERE e.title LIKE 'recurring%'`); got != want {
			t.Fatalf("status %s, want %s", got, want)
		}
	}
	set := func(s string) {
		t.Helper()
		id := f.scalar(`SELECT incident_id::text FROM signals WHERE title LIKE 'recurring%'`)
		if code, _ := f.edit(fmt.Sprintf(`{"action":"status","id":%q,"status":%q}`, id, s)); code != 200 {
			t.Fatal(s, code)
		}
	}
	// Twenty copies of one delivery at once: one group, one occurrence, one incident.
	codes := concurrentRequests(20, func(int) (int, string) { return f.deliver(src, event("one", "recurring v1", at)), "" })
	for _, code := range codes {
		if code != 200 {
			t.Fatal(codes)
		}
	}
	if got := f.scalar(`SELECT count(*)||'/'||sum(occurrences)||'/'||count(DISTINCT incident_id) FROM signals WHERE title LIKE 'recurring%'`); got != "1/1/1" {
		t.Fatal("duplicate delivery", got)
	}
	if got := f.scalar(`SELECT count(*)::text FROM signal_receipts WHERE workspace_id=$1`, f.ws); got != "1" {
		t.Fatal("duplicate receipts", got)
	}

	// An older delivery arriving late is counted but does not replace the latest observation.
	f.deliver(src, event("two", "recurring v2", at.Add(10*time.Minute)))
	f.deliver(src, event("older", "recurring stale title", at.Add(5*time.Minute)))
	if got := f.scalar(`SELECT title||'/'||occurrences||'/'||to_char(observed_at AT TIME ZONE 'UTC','HH24:MI') FROM signals WHERE fingerprint=(SELECT fingerprint FROM signals WHERE title LIKE 'recurring%')`); got != "recurring v2/3/10:10" {
		t.Fatal("out-of-order delivery", got)
	}

	set("investigating")
	set("resolved")
	f.deliver(src, event("two", "recurring v2", at.Add(10*time.Minute)))
	status("resolved") // replay of an accepted delivery
	f.deliver(src, event("stale", "recurring stale", at))
	status("resolved") // an observation older than the latest one
	f.deliver(src, event("three", "recurring v3", at.Add(20*time.Minute)))
	status("open")
	set("resolved")
	f.policy(map[string]any{"reopen": false})
	f.deliver(src, event("four", "recurring v4", at.Add(30*time.Minute)))
	status("resolved")
	f.policy(nil)
	set("dismissed")
	f.deliver(src, event("five", "recurring v5", at.Add(40*time.Minute)))
	status("dismissed")
	set("open")
	status("open")

	// A new group never joins a resolved or dismissed incident.
	set("resolved")
	f.send(src, "related newcomer", at.Add(41*time.Minute), map[string]any{"service": "api", "fingerprint": "newcomer", "trace_id": "r"})
	if f.incidentOf("related newcomer") == f.scalar(`SELECT incident_id::text FROM signals WHERE title LIKE 'recurring%'`) {
		t.Fatal("a new group joined a resolved incident")
	}

	// A provider clock far ahead must not stop later deliveries from being seen.
	future := f.source("generic")
	f.deliver(future, map[string]any{"id": "f1", "title": "clock skew", "fingerprint": "skew", "timestamp": "2099-01-01T00:00:00Z"})
	skew := f.scalar(`SELECT incident_id::text FROM signals WHERE title='clock skew'`)
	if code, _ := f.edit(fmt.Sprintf(`{"action":"status","id":%q,"status":"resolved"}`, skew)); code != 200 {
		t.Fatal(code)
	}
	f.deliver(future, map[string]any{"id": "f2", "title": "clock skew", "fingerprint": "skew"})
	if got := f.scalar(`SELECT status FROM incidents WHERE id=$1`, skew); got != "open" {
		t.Error("a future timestamp pinned the group and blocked reopening")
	}
}

func TestIncidentMergeAndSplit(t *testing.T) {
	f := newIncidentFixture(t)
	a, b := f.source("generic"), f.source("grafana")
	at := day(7)
	f.send(a, "alpha", at, map[string]any{"severity": "warning"})
	f.send(a, "beta", at, map[string]any{"severity": "critical"})
	f.send(a, "beta", at.Add(time.Minute), map[string]any{"severity": "critical"})
	f.deliver(b, map[string]any{"alerts": []map[string]any{{"fingerprint": "g", "startsAt": at.Format(time.RFC3339), "status": "firing", "labels": map[string]string{"alertname": "gamma", "severity": "info"}}}})
	alpha, beta, gamma := f.incidentOf("alpha"), f.incidentOf("beta"), f.incidentOf("firing · gamma")
	if alpha == beta || beta == gamma {
		t.Fatal("fixtures were grouped")
	}
	summary := func(id string) string {
		t.Helper()
		var board struct {
			Items []struct {
				ID, Status, Severity        string
				Groups, Sources, Deliveries int
			}
		}
		r := f.owner.request("GET", f.root+"/incidents", "")
		if json.Unmarshal(r.Body.Bytes(), &board) != nil {
			t.Fatal(r.Body.String())
		}
		for _, i := range board.Items {
			if i.ID == id {
				return fmt.Sprintf("%s %s groups=%d sources=%d deliveries=%d", i.Status, i.Severity, i.Groups, i.Sources, i.Deliveries)
			}
		}
		return "missing"
	}
	expect := func(body string, code int, name string) {
		t.Helper()
		if got, reason := f.edit(body); got != code {
			t.Fatalf("%s: %d %s, want %d", name, got, reason, code)
		}
	}
	merge := func(from, to string) string { return fmt.Sprintf(`{"action":"merge","id":%q,"target":%q}`, from, to) }
	missing := "00000000-0000-4000-8000-00000000dead"
	alphaSignal := f.scalar(`SELECT id::text FROM signals WHERE title='alpha'`)
	betaSignal := f.scalar(`SELECT id::text FROM signals WHERE title='beta'`)
	expect(merge(alpha, alpha), 400, "self-merge")
	expect(merge(alpha, missing), 404, "missing destination")
	expect(merge(missing, alpha), 404, "missing origin")
	expect(merge(alpha, "nonsense"), 400, "malformed destination")
	expect(fmt.Sprintf(`{"action":"split","id":%q,"signal":%q}`, alpha, alphaSignal), 400, "split the only group")
	expect(fmt.Sprintf(`{"action":"status","id":%q,"status":"closed"}`, alpha), 400, "unknown status")
	expect(fmt.Sprintf(`{"action":"explode","id":%q}`, alpha), 400, "unknown action")

	// A finished incident-level report on the origin stays readable after the merge.
	url := func(signal, incident string) string {
		return f.root + "/signals/" + signal + "/investigations?incident=" + incident
	}
	if r := f.owner.request("POST", url(alphaSignal, alpha), ""); r.Code != 202 {
		t.Fatal(r.Body.String())
	}
	process(t, f.worker, &scriptedAgent{})
	if len(viewOf(t, f.owner, url(alphaSignal, alpha)).History) != 1 {
		t.Fatal("missing report")
	}

	expect(fmt.Sprintf(`{"action":"status","id":%q,"status":"investigating"}`, beta), 200, "status")
	expect(merge(alpha, beta), 200, "merge")
	expect(merge(gamma, beta), 200, "second merge")
	if got := summary(beta); got != "investigating critical groups=3 sources=2 deliveries=4" {
		t.Fatal("merged summary:", got)
	}
	if summary(alpha) != "missing" || f.scalar(`SELECT count(*)::text FROM incidents WHERE id IN ($1,$2)`, alpha, gamma) != "0" {
		t.Fatal("origin incidents remain")
	}
	if got := f.scalar(`SELECT string_agg(DISTINCT match_reason,',') FROM signals WHERE title IN ('alpha','firing · gamma')`); got != "Manually merged" {
		t.Fatal("merge reason:", got)
	}
	if history := viewOf(t, f.owner, url(alphaSignal, beta)).History; len(history) != 1 || history[0].Status != "completed" {
		t.Fatal("the origin's investigation history was lost in the merge")
	}

	// Split, then a repeat delivery keeps the manual assignment.
	expect(fmt.Sprintf(`{"action":"split","id":%q,"signal":%q}`, alpha, betaSignal), 404, "split from a deleted incident")
	expect(fmt.Sprintf(`{"action":"split","id":%q,"signal":%q}`, beta, missing), 404, "split a signal that is elsewhere")
	expect(fmt.Sprintf(`{"action":"split","id":%q,"signal":%q}`, beta, alphaSignal), 200, "split")
	moved := f.incidentOf("alpha")
	if moved == beta || summary(moved) != "open warning groups=1 sources=1 deliveries=1" || summary(beta) != "investigating critical groups=2 sources=2 deliveries=3" {
		t.Fatal("split summaries:", summary(moved), "|", summary(beta))
	}
	if f.scalar(`SELECT match_reason FROM signals WHERE title='alpha'`) != "Manually split" {
		t.Fatal("split reason")
	}
	f.send(a, "alpha", at.Add(2*time.Minute), map[string]any{"severity": "warning"})
	if f.incidentOf("alpha") != moved || summary(moved) != "open warning groups=1 sources=1 deliveries=2" {
		t.Fatal("a repeat delivery undid the split")
	}

	// Scope rules apply to manual merges too.
	f.send(a, "staging only", at, map[string]any{"environment": "staging"})
	expect(merge(f.incidentOf("staging only"), beta), 409, "cross-environment merge")
	f.policy(map[string]any{"cross_environment": true})
	expect(merge(f.incidentOf("staging only"), beta), 200, "cross-environment merge after opt-in")

	// Every manager change is audited, without titles or metadata values.
	audit := f.scalar(`SELECT string_agg(event_type||' '||metadata::text,' | ' ORDER BY id) FROM workspace_audit_events WHERE workspace_id=$1 AND event_type LIKE 'incident_%'`, f.ws)
	for _, want := range []string{"incident_status", "incident_merge", "incident_split", "incident_settings"} {
		if !strings.Contains(audit, want) {
			t.Errorf("no %s audit event", want)
		}
	}
	if strings.Contains(audit, "alpha") || strings.Contains(audit, fixtureToken) {
		t.Error("audit events carry signal content")
	}

	// Removing sources and repositories leaves no empty incidents behind.
	if r := f.owner.request("DELETE", f.root+"/sources/"+b, ""); r.Code != 204 && r.Code != 200 {
		t.Fatal("delete source", r.Code)
	}
	if summary(beta) != "investigating critical groups=2 sources=1 deliveries=3" {
		t.Fatal("after source removal:", summary(beta))
	}
	if r := f.owner.request("DELETE", f.root+"/repositories/99", ""); r.Code != 204 {
		t.Fatal(r.Code)
	}
	if got := f.scalar(`SELECT (SELECT count(*) FROM incidents WHERE workspace_id=$1)||'/'||(SELECT count(*) FROM signals WHERE workspace_id=$1)`, f.ws); got != "0/0" {
		t.Fatal("left behind after disconnect:", got)
	}
}

func TestIncidentConcurrency(t *testing.T) {
	f := newIncidentFixture(t)
	at := day(9)
	kinds := []string{"generic", "grafana", "mcp", "generic"}
	sources := make([]string, len(kinds))
	for i, kind := range kinds {
		sources[i] = f.source(kind)
	}
	// Twenty related events from four connectors at once, before any incident exists.
	codes := concurrentRequests(20, func(i int) (int, string) {
		src := i % len(kinds)
		when := at.Add(time.Duration(i) * time.Second).Format(time.RFC3339)
		if kinds[src] == "grafana" {
			return f.deliver(sources[src], map[string]any{"alerts": []map[string]any{{"fingerprint": fmt.Sprint("g", i), "startsAt": when, "status": "firing",
				"labels": map[string]string{"alertname": fmt.Sprint("burst ", i), "service": "checkout", "endpoint": "/checkout"}}}}), ""
		}
		return f.deliver(sources[src], map[string]any{"id": fmt.Sprint("b", i), "title": fmt.Sprint("burst ", i), "fingerprint": fmt.Sprint("b", i),
			"service": "checkout", "endpoint": "/checkout", "timestamp": when}), ""
	})
	for _, code := range codes {
		if code != 200 {
			t.Fatal(codes)
		}
	}
	if got := f.scalar(`SELECT count(*)||'/'||count(DISTINCT incident_id)||'/'||count(DISTINCT source_id) FROM signals WHERE title LIKE '%burst %'`); got != "20/1/4" {
		t.Fatal("concurrent related events:", got)
	}
	burst := f.scalar(`SELECT DISTINCT incident_id::text FROM signals WHERE title LIKE '%burst %'`)

	// Merges, splits, status changes and ingestion racing each other.
	var ids []string
	for i := 0; i < 6; i++ {
		title := fmt.Sprint("loose ", i)
		f.send(sources[0], title, at.Add(time.Duration(10+i)*time.Hour), nil)
		ids = append(ids, f.incidentOf(title))
	}
	signal := f.scalar(`SELECT id::text FROM signals WHERE title LIKE '%burst 0'`)
	bodies := []string{
		fmt.Sprintf(`{"action":"merge","id":%q,"target":%q}`, ids[0], ids[1]),
		fmt.Sprintf(`{"action":"merge","id":%q,"target":%q}`, ids[1], ids[0]),
		fmt.Sprintf(`{"action":"merge","id":%q,"target":%q}`, ids[2], ids[3]),
		fmt.Sprintf(`{"action":"merge","id":%q,"target":%q}`, ids[3], ids[4]),
		fmt.Sprintf(`{"action":"merge","id":%q,"target":%q}`, ids[4], burst),
		fmt.Sprintf(`{"action":"split","id":%q,"signal":%q}`, burst, signal),
		fmt.Sprintf(`{"action":"split","id":%q,"signal":%q}`, burst, signal),
		fmt.Sprintf(`{"action":"status","id":%q,"status":"investigating"}`, burst),
		fmt.Sprintf(`{"action":"status","id":%q,"status":"resolved"}`, ids[5]),
	}
	var wg sync.WaitGroup
	results := make([]int, len(bodies)+10)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if i < len(bodies) {
				results[i], _ = f.edit(bodies[i])
				return
			}
			results[i] = f.deliver(sources[0], map[string]any{"id": fmt.Sprint("race", i), "title": fmt.Sprint("burst late ", i), "fingerprint": fmt.Sprint("late", i),
				"service": "checkout", "endpoint": "/checkout", "timestamp": at.Add(time.Minute).Format(time.RFC3339)})
		}(i)
	}
	wg.Wait()
	for i, code := range results {
		if code >= 500 || code == 0 {
			t.Fatalf("operation %d failed with %d: %v", i, code, results)
		}
	}
	if got := f.scalar(`SELECT (SELECT count(*) FROM signals WHERE workspace_id=$1 AND incident_id IS NOT NULL AND incident_id NOT IN (SELECT id FROM incidents))
		||'/'||(SELECT count(*) FROM incidents i WHERE workspace_id=$1 AND NOT EXISTS (SELECT 1 FROM signals e WHERE e.incident_id=i.id))`, f.ws); got != "0/0" {
		t.Fatal("orphaned groups or empty incidents:", got)
	}
	if got := f.scalar(`SELECT count(*)::text FROM signals WHERE title LIKE '%burst late%'`); got != "10" {
		t.Fatal("ingestion lost deliveries during edits:", got)
	}

	// A source removed while its deliveries are arriving: accepted or refused, never broken.
	doomed := f.source("generic")
	results = make([]int, 12)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if i == 5 {
				results[i] = f.owner.request("DELETE", f.root+"/sources/"+doomed, "").Code
				return
			}
			results[i] = f.deliver(doomed, map[string]any{"id": fmt.Sprint("doomed", i), "title": fmt.Sprint("doomed ", i)})
		}(i)
	}
	wg.Wait()
	for _, code := range results {
		if code != 200 && code != 204 && code != 401 {
			t.Fatal("source deletion during ingestion:", results)
		}
	}
	if got := f.scalar(`SELECT (SELECT count(*) FROM signals WHERE title LIKE 'doomed %')||'/'||(SELECT count(*) FROM incidents i WHERE workspace_id=$1 AND NOT EXISTS (SELECT 1 FROM signals e WHERE e.incident_id=i.id))`, f.ws); got != "0/0" {
		t.Fatal("left behind after source deletion:", got)
	}
}

func TestIncidentInvestigationAdmissionAndScope(t *testing.T) {
	f := newIncidentFixture(t)
	type fields = map[string]any
	f.h.mock.setRepositories(42, ghub.Repository{ID: 99, FullName: "team/service"}, ghub.Repository{ID: 98, FullName: "team/other"})
	if r := f.owner.request("POST", f.root+"/repositories", `{"repository_id":98,"installation_id":42}`); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	src, elsewhere := f.source("generic"), f.sourceIn(f.owner, f.root, "generic", 98)
	at := day(11)
	shared := fields{"service": "checkout", "endpoint": "/checkout", "environment": "production"}
	f.send(src, "checkout exception", at, shared)
	for i := 0; i < 10; i++ {
		f.send(src, fmt.Sprint("linked member ", i), at.Add(time.Duration(i+1)*time.Minute), shared)
	}
	f.send(src, "UNRELATED nearby login failure", at.Add(time.Minute), fields{"service": "auth"})
	f.policy(map[string]any{"cross_repository": true})
	f.send(elsewhere, "OTHER-REPOSITORY member", at.Add(2*time.Minute), fields{"service": "checkout", "endpoint": "/checkout", "environment": "production", "attributes": fields{"note": "CANARY-attr"}})
	incident := f.incidentOf("checkout exception")
	if f.incidentOf("OTHER-REPOSITORY member") != incident || f.incidentOf("UNRELATED nearby login failure") == incident {
		t.Fatal("fixture grouping")
	}
	anchor := f.scalar(`SELECT id::text FROM signals WHERE title='checkout exception'`)
	url := f.root + "/signals/" + anchor + "/investigations?incident=" + incident
	plain := f.root + "/signals/" + anchor + "/investigations"

	// Ten clicks at once: one job, one unit of budget.
	codes := concurrentRequests(10, func(int) (int, string) { r := f.owner.request("POST", url, ""); return r.Code, "" })
	for _, code := range codes {
		if code != 202 {
			t.Fatal(codes)
		}
	}
	if got := f.scalar(`SELECT (SELECT count(*) FROM investigations WHERE workspace_id=$1)||'/'||(SELECT runs FROM investigation_usage WHERE workspace_id=$1)`, f.ws); got != "1/1" {
		t.Fatal("duplicate admission:", got)
	}
	// The same signal cannot run at signal level and incident level at once, nor for two managers.
	if r := f.owner.request("POST", plain, ""); r.Code != 409 || responseError(r) != "investigation_busy" {
		t.Fatal("signal-level run started beside the incident run", r.Code)
	}
	admin := f.h.login("admin")
	addMember(t, f.owner, f.ws, "admin", "admin", 201)
	if r := admin.request("POST", url, ""); r.Code != 409 {
		t.Fatal("another manager took over the job", r.Code)
	}
	other := f.scalar(`SELECT id::text FROM signals WHERE title='linked member 0'`)
	// Starting from another group of the same incident returns the job already running.
	if r := f.owner.request("POST", f.root+"/signals/"+other+"/investigations?incident="+incident, ""); r.Code != 202 ||
		f.scalar(`SELECT (SELECT count(*) FROM investigations WHERE workspace_id=$1)||'/'||(SELECT runs FROM investigation_usage WHERE workspace_id=$1)`, f.ws) != "1/1" {
		t.Fatal("a second job started on the same incident", r.Code)
	}

	agent := &scriptedAgent{}
	process(t, f.worker, agent)
	prompt := agent.prompts[0]
	members := strings.Count(prompt, "linked member ")
	if !strings.Contains(prompt, "checkout exception") || members != 8 || !strings.Contains(prompt, "linked members of this incident") {
		t.Fatalf("incident context: %d linked members", members)
	}
	for _, banned := range []string{"UNRELATED", "OTHER-REPOSITORY", "CANARY", fixtureToken, "assess the correlation", "fake-claude", "fake-sprites"} {
		if strings.Contains(prompt, banned) {
			t.Errorf("prompt contains %q", banned)
		}
	}
	// The report belongs to the incident scope and to its requester only.
	if v := viewOf(t, f.owner, url); len(v.History) != 1 || v.History[0].Status != "completed" {
		t.Fatal("missing incident report")
	}
	if v := viewOf(t, f.owner, plain); len(v.History) != 0 {
		t.Fatal("incident report shown at signal level")
	}
	if v := viewOf(t, admin, url); len(v.History) != 0 {
		t.Fatal("another manager can read the report")
	}
	if r := f.owner.request("GET", f.root+"/incidents", ""); strings.Contains(r.Body.String(), "hypothesis") {
		t.Fatal("report on the shared board")
	}

	// AI review only changes the instruction; it cannot move groups.
	f.policy(map[string]any{"cross_repository": true, "ai_review": true})
	before := f.scalar(`SELECT string_agg(id::text||incident_id::text,',' ORDER BY id) FROM signals WHERE workspace_id=$1 AND incident_id IS NOT NULL`, f.ws)
	if r := f.owner.request("POST", url, ""); r.Code != 202 {
		t.Fatal(r.Code)
	}
	process(t, f.worker, agent)
	if !strings.Contains(agent.prompts[1], "assess the correlation") || agent.calls.Load() != 2 {
		t.Fatal("review instruction missing or extra model calls", agent.calls.Load())
	}
	if after := f.scalar(`SELECT string_agg(id::text||incident_id::text,',' ORDER BY id) FROM signals WHERE workspace_id=$1 AND incident_id IS NOT NULL`, f.ws); after != before {
		t.Fatal("an investigation moved signal groups")
	}
	// A signal-level run never carries the review instruction.
	if r := f.owner.request("POST", plain, ""); r.Code != 202 {
		t.Fatal(r.Code)
	}
	process(t, f.worker, agent)
	if strings.Contains(agent.prompts[2], "assess the correlation") || strings.Contains(agent.prompts[2], "linked members of this incident") {
		t.Fatal("signal-level prompt carries incident instructions")
	}

	// The selected group leaves the incident while Claude is working: discard the result.
	if r := f.owner.request("POST", url, ""); r.Code != 202 {
		t.Fatal(r.Code)
	}
	process(t, f.worker, &scriptedAgent{run: func(context.Context, string) ([]byte, error) {
		if code, _ := f.edit(fmt.Sprintf(`{"action":"split","id":%q,"signal":%q}`, incident, anchor)); code != 200 {
			t.Error("split during run", code)
		}
		return framed(goodReport), nil
	}})
	if got := f.scalar(`SELECT status||'/'||(report IS NULL) FROM investigations WHERE workspace_id=$1 ORDER BY created_at DESC LIMIT 1`, f.ws); got != "failed/true" {
		t.Fatal("a result was saved for a scope that no longer exists:", got)
	}

	// Access to the other repository is separate: revoking it blocks only that repository.
	f.h.mock.setRepositories(42, ghub.Repository{ID: 99, FullName: "team/service"})
	foreignSignal := f.scalar(`SELECT id::text FROM signals WHERE title='OTHER-REPOSITORY member'`)
	if r := f.owner.request("POST", f.root+"/signals/"+foreignSignal+"/investigations?incident="+incident, ""); r.Code != 403 {
		t.Fatal("investigated a repository without GitHub access", r.Code)
	}

	// The budget is shared by signal-level and incident-level runs.
	f.h.mock.setRepositories(42, ghub.Repository{ID: 99, FullName: "team/service"}, ghub.Repository{ID: 98, FullName: "team/other"})
	used := f.scalar(`SELECT runs::text FROM investigation_usage WHERE workspace_id=$1`, f.ws)
	if _, err := f.worker.TestDatabase().Exec(context.Background(), `UPDATE workspaces SET investigation_limit=$2::int WHERE id=$1`, f.ws, used); err != nil {
		t.Fatal(err)
	}
	if r := f.owner.request("POST", f.root+"/signals/"+other+"/investigations?incident="+incident, ""); r.Code != 429 {
		t.Fatal("incident run bypassed the daily budget", r.Code)
	}
}

func TestSourceDefaults(t *testing.T) {
	f := newIncidentFixture(t)
	src := f.source("generic")
	defaults := f.root + "/sources/" + src + "/incident-defaults"
	for _, bad := range []string{`{"service":" padded "}`, `{"service":"` + strings.Repeat("x", 129) + `"}`, `{"environment":"a\u0000b"}`, `{"service":5}`, `{"service":`} {
		if r := f.owner.request("POST", defaults, bad); r.Code != 400 {
			t.Errorf("accepted %s: %d", bad, r.Code)
		}
	}
	if r := f.owner.request("POST", defaults, `{"service":"checkout-api","environment":"production","release":"v1.4.2"}`); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	f.send(src, "uses defaults", day(13), nil)
	f.send(src, "explicit wins", day(13), map[string]any{"service": "billing", "environment": "staging", "release": "v9"})
	if got := f.scalar(`SELECT metadata::text FROM signals WHERE title='uses defaults'`); got != `{"release": "v1.4.2", "service": "checkout-api", "environment": "production"}` {
		t.Fatal("defaults:", got)
	}
	if got := f.scalar(`SELECT metadata::text FROM signals WHERE title='explicit wins'`); got != `{"release": "v9", "service": "billing", "environment": "staging"}` {
		t.Fatal("explicit metadata:", got)
	}
	var feed struct {
		Sources []struct {
			ID       string
			Defaults map[string]string `json:"incident_defaults"`
		}
	}
	r := f.owner.request("GET", f.root+"/signals", "")
	if json.Unmarshal(r.Body.Bytes(), &feed) != nil {
		t.Fatal(r.Body.String())
	}
	for _, s := range feed.Sources {
		if s.ID == src && s.Defaults["service"] != "checkout-api" {
			t.Fatal("defaults are not returned for editing")
		}
	}
}
