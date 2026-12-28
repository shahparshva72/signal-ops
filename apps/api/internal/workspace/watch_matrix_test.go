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

	"github.com/shahparshva72/signal-ops/apps/api/internal/auth"
	ghub "github.com/shahparshva72/signal-ops/apps/api/internal/integrations/github"
	"github.com/shahparshva72/signal-ops/apps/api/internal/workspace"
)

// watchFixture drives the always-on scheduler one scan at a time. Correlation
// is off unless a case turns it on, so each event opens its own incident.
type watchFixture struct {
	t      *testing.T
	h      *testHarness
	worker *workspace.Handler
	owner  *sessionClient
	db     auth.Database
	ws     string
	root   string
	url    string
	src    string
	seq    int
}

func newWatchFixture(t *testing.T) *watchFixture {
	t.Helper()
	h, worker, owner, ws, url := enabledInvestigation(t, 100)
	f := &watchFixture{t: t, h: h, worker: worker, owner: owner, db: worker.TestDatabase(), ws: ws, root: "/api/workspaces/" + ws, url: url}
	f.correlate(false)
	f.src = f.source(f.owner, f.root, "generic", 99)
	return f
}

func (f *watchFixture) correlate(on bool) {
	f.t.Helper()
	body := fmt.Sprintf(`{"action":"settings","policy":{"enabled":%t,"minutes":30,"threshold":75,"reopen":true,"cross_environment":false,"cross_repository":true,"ai_review":false}}`, on)
	if r := f.owner.request("POST", f.root+"/incidents", body); r.Code != 200 {
		f.t.Fatal(r.Body.String())
	}
}

func (f *watchFixture) source(client *sessionClient, root, kind string, repo int) string {
	f.t.Helper()
	f.seq++
	r := client.request("POST", root+"/sources", fmt.Sprintf(`{"kind":%q,"project":"w%d","repository_id":%d,"secret":%q}`, kind, f.seq, repo, fixtureToken))
	var result struct{ ID string }
	if r.Code != 201 || json.Unmarshal(r.Body.Bytes(), &result) != nil {
		f.t.Fatal(r.Body.String())
	}
	return result.ID
}

// send delivers one event from its own client address and returns the signal and its incident.
func (f *watchFixture) send(source, title, severity string, fields map[string]any) (signal, incident string) {
	f.t.Helper()
	f.seq++
	event := map[string]any{"id": fmt.Sprintf("w%d", f.seq), "title": title, "severity": severity, "fingerprint": title, "timestamp": time.Now().UTC().Format(time.RFC3339)}
	for k, v := range fields {
		event[k] = v
	}
	body, _ := json.Marshal(event)
	req := httptest.NewRequest("POST", "/api/ingest/"+source, strings.NewReader(string(body)))
	req.RemoteAddr = fmt.Sprintf("10.9.%d.%d:1000", f.seq/250, f.seq%250+1)
	req.Header.Set("Authorization", "Bearer "+fixtureToken)
	if r := f.h.serve(req); r.Code != 200 {
		f.t.Fatalf("delivery %q: %d %s", title, r.Code, r.Body.String())
	}
	if err := f.db.QueryRow(context.Background(), `SELECT id::text,incident_id::text FROM signals WHERE workspace_id=$1 AND source_id=$2 AND title=$3`, f.ws, source, title).Scan(&signal, &incident); err != nil {
		f.t.Fatal(title, err)
	}
	return signal, incident
}

func (f *watchFixture) event(severity string) (signal, incident string) {
	f.t.Helper()
	return f.send(f.src, fmt.Sprintf("%s event %d", severity, f.seq+1), severity, nil)
}

func (f *watchFixture) save(client *sessionClient, level string, daily int) int {
	body := fmt.Sprintf(`{"enabled":true,"watch":%q,"model":"haiku","timeout":180,"daily":%d,"context_kib":16,"instructions":"Focus on checkout","product":"Sales"}`, level, daily)
	return client.request("PUT", f.url, body).Code
}

func (f *watchFixture) watch(level string) {
	f.t.Helper()
	if code := f.save(f.owner, level, 100); code != 200 {
		f.t.Fatal("save", level, code)
	}
}

func (f *watchFixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(context.Background(), query, args...); err != nil {
		f.t.Fatal(query, err)
	}
}

func (f *watchFixture) scalar(query string, args ...any) string {
	f.t.Helper()
	var v string
	if err := f.db.QueryRow(context.Background(), query, args...).Scan(&v); err != nil {
		f.t.Fatal(query, err)
	}
	return v
}

func (f *watchFixture) scan() error { return f.worker.ScanTestWatch(context.Background()) }

// counts reports investigations, budget used today and automatic admissions recorded in the audit log.
func (f *watchFixture) counts() string {
	f.t.Helper()
	return f.scalar(`SELECT (SELECT count(*) FROM investigations WHERE workspace_id=$1)||'/'||
 coalesce((SELECT runs FROM investigation_usage WHERE workspace_id=$1 AND day=(now() AT TIME ZONE 'UTC')::date),0)||'/'||
 (SELECT count(*) FROM workspace_audit_events WHERE workspace_id=$1 AND event_type='investigation_queued' AND metadata->>'automatic'='true')`, f.ws)
}

func (f *watchFixture) want(counts string) {
	f.t.Helper()
	if err := f.scan(); err != nil {
		f.t.Fatal("scan:", err)
	}
	if got := f.counts(); got != counts {
		f.t.Fatalf("investigations/budget/automatic = %s, want %s", got, counts)
	}
}

func (f *watchFixture) manual(client *sessionClient, signal, incident string) int {
	return client.request("POST", f.root+"/signals/"+signal+"/investigations?incident="+incident, "").Code
}

func (f *watchFixture) member(name, role string) (*sessionClient, string) {
	f.t.Helper()
	client := f.h.login(name)
	addMember(f.t, f.owner, f.ws, name, role, 201)
	return client, f.scalar(`SELECT m.user_id::text FROM workspace_members m JOIN auth_identities i ON i.user_id=m.user_id WHERE m.workspace_id=$1 AND i.provider_login=$2`, f.ws, name)
}

// secondRepository connects repository 98 with saved memory and returns a source for it.
func (f *watchFixture) secondRepository() string {
	f.t.Helper()
	f.h.mock.setRepositories(42, ghub.Repository{ID: 99, FullName: "team/service"}, ghub.Repository{ID: 98, FullName: "team/other"})
	if r := f.owner.request("POST", f.root+"/repositories", `{"repository_id":98,"installation_id":42}`); r.Code != 200 {
		f.t.Fatal(r.Body.String())
	}
	f.exec(`INSERT INTO repository_analyses(workspace_id,github_repository_id,installation_id,commit_sha,status,memory)
 VALUES($1,98,42,repeat('c',40),'completed','{"product":"Other"}')`, f.ws)
	return f.source(f.owner, f.root, "generic", 98)
}

func TestWatchEligibility(t *testing.T) {
	type fixture = *watchFixture
	old := func(age string) func(fixture, string, string) {
		return func(f fixture, _, incident string) {
			f.exec(`UPDATE workspace_repositories SET watch_since=now()-interval '3 days' WHERE workspace_id=$1`, f.ws)
			f.exec(`UPDATE workspace_members SET joined_at=now()-interval '4 days' WHERE workspace_id=$1`, f.ws)
			f.exec(`UPDATE incidents SET created_at=now()-$3::interval WHERE workspace_id=$1 AND id=$2`, f.ws, incident, age)
		}
	}
	status := func(s string) func(fixture, string, string) {
		return func(f fixture, _, incident string) {
			if r := f.owner.request("POST", f.root+"/incidents", fmt.Sprintf(`{"action":"status","id":%q,"status":%q}`, incident, s)); r.Code != 200 {
				f.t.Fatal(r.Body.String())
			}
		}
	}
	existing := func(state string) func(fixture, string, string) {
		return func(f fixture, signal, incident string) {
			if code := f.manual(f.owner, signal, incident); code != 202 {
				f.t.Fatal("manual", code)
			}
			switch state {
			case "running":
				f.exec(`UPDATE investigations SET status='running',started_at=now() WHERE workspace_id=$1`, f.ws)
			case "completed":
				process(f.t, f.worker, &scriptedAgent{})
			case "failed":
				f.exec(`UPDATE investigations SET status='failed',failure='interrupted',settings=NULL,finished_at=now() WHERE workspace_id=$1`, f.ws)
			}
			if got := f.scalar(`SELECT status FROM investigations WHERE workspace_id=$1`, f.ws); got != state {
				f.t.Fatal("arranged state", got)
			}
		}
	}
	cases := []struct {
		name     string
		level    string
		severity string
		before   func(fixture)
		after    func(f fixture, signal, incident string)
		want     string
		failing  bool
	}{
		{name: "monitoring off", level: "", severity: "critical", want: "0/0/0"},
		{name: "critical only, info", level: "critical", severity: "info", want: "0/0/0"},
		{name: "critical only, warning", level: "critical", severity: "warning", want: "0/0/0"},
		{name: "critical only, error", level: "critical", severity: "error", want: "0/0/0"},
		{name: "critical only, critical", level: "critical", severity: "critical", want: "1/1/1"},
		{name: "error and critical, info", level: "error", severity: "info", want: "0/0/0"},
		{name: "error and critical, warning", level: "error", severity: "warning", want: "0/0/0"},
		{name: "error and critical, error", level: "error", severity: "error", want: "1/1/1"},
		{name: "error and critical, critical", level: "error", severity: "critical", want: "1/1/1"},
		{name: "AI disabled", level: "critical", severity: "critical", before: func(f fixture) {
			body := `{"enabled":false,"watch":"","model":"haiku","timeout":180,"daily":100,"context_kib":16,"instructions":"","product":""}`
			if r := f.owner.request("PUT", f.url, body); r.Code != 200 {
				f.t.Fatal(r.Body.String())
			}
		}, want: "0/0/0"},
		{name: "incident from before opt-in", level: "", severity: "critical", after: func(f fixture, _, _ string) { f.watch("critical") }, want: "0/0/0"},
		{name: "incident 23 hours old", level: "critical", severity: "critical", after: old("23 hours"), want: "1/1/1"},
		{name: "incident older than 24 hours", level: "critical", severity: "critical", after: old("25 hours"), want: "0/0/0"},
		{name: "resolved", level: "critical", severity: "critical", after: status("resolved"), want: "0/0/0"},
		{name: "dismissed", level: "critical", severity: "critical", after: status("dismissed"), want: "0/0/0"},
		{name: "marked investigating", level: "critical", severity: "critical", after: status("investigating"), want: "0/0/0"},
		{name: "no repository analysis", level: "critical", severity: "critical", after: func(f fixture, _, _ string) {
			f.exec(`DELETE FROM repository_analyses WHERE workspace_id=$1`, f.ws)
		}, want: "0/0/0"},
		{name: "only a failed repository analysis", level: "critical", severity: "critical", after: func(f fixture, _, _ string) {
			f.exec(`UPDATE repository_analyses SET status='failed',memory=NULL,failure='timeout' WHERE workspace_id=$1`, f.ws)
		}, want: "0/0/0"},
		{name: "GitHub access revoked", level: "critical", severity: "critical", after: func(f fixture, _, _ string) { f.h.mock.setRepositories(42) }, want: "0/0/0", failing: true},
		{name: "GitHub unavailable", level: "critical", severity: "critical", after: func(f fixture, _, _ string) { f.h.mock.setStatus(42, 503) }, want: "0/0/0", failing: true},
		{name: "repository no longer active", level: "critical", severity: "critical", after: func(f fixture, _, _ string) {
			f.exec(`UPDATE workspace_repositories SET status='inaccessible' WHERE workspace_id=$1`, f.ws)
		}, want: "0/0/0"},
		{name: "Sprites token missing", level: "critical", severity: "critical", after: func(f fixture, _, _ string) { f.t.Setenv("SPRITES_TOKEN", "") }, want: "0/0/0"},
		{name: "Claude token missing", level: "critical", severity: "critical", after: func(f fixture, _, _ string) { f.t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "") }, want: "0/0/0"},
		{name: "budget exhausted", level: "critical", severity: "critical", after: func(f fixture, _, _ string) {
			f.exec(`INSERT INTO investigation_usage(workspace_id,day,runs) VALUES($1,(now() AT TIME ZONE 'UTC')::date,100)`, f.ws)
		}, want: "0/100/0"},
		{name: "queued investigation exists", level: "critical", severity: "critical", after: existing("queued"), want: "1/1/0"},
		{name: "running investigation exists", level: "critical", severity: "critical", after: existing("running"), want: "1/1/0"},
		{name: "completed investigation exists", level: "critical", severity: "critical", after: existing("completed"), want: "1/1/0"},
		{name: "failed investigation exists", level: "critical", severity: "critical", after: existing("failed"), want: "1/1/0"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newWatchFixture(t)
			if c.level != "" {
				f.watch(c.level)
			}
			if c.before != nil {
				c.before(f)
			}
			signal, incident := f.event(c.severity)
			if c.after != nil {
				c.after(f, signal, incident)
			}
			// Several scans stand in for several minutes and for a second API instance.
			for i := 0; i < 3; i++ {
				if err := f.scan(); (err != nil) != c.failing {
					t.Fatal("scan error:", err)
				}
			}
			if got := f.counts(); got != c.want {
				t.Fatalf("investigations/budget/automatic = %s, want %s", got, c.want)
			}
			if c.want != "1/1/1" {
				return
			}
			// The automatic run belongs to the incident and to the manager who saved the settings.
			got := f.scalar(`SELECT i.incident_id::text||' '||i.signal_id::text||' '||i.status||' '||(i.requested_by=r.watch_user)::text||' '||i.commit_sha
 FROM investigations i JOIN workspace_repositories r ON r.workspace_id=i.workspace_id WHERE i.workspace_id=$1`, f.ws)
			if got != incident+" "+signal+" queued true "+strings.Repeat("a", 40) {
				t.Fatal("automatic run:", got)
			}
			process(t, f.worker, &scriptedAgent{})
			view := viewOf(t, f.owner, f.root+"/signals/"+signal+"/investigations?incident="+incident)
			if len(view.History) != 1 || view.History[0].Status != "completed" {
				t.Fatalf("report not visible to the saving manager: %+v", view.History)
			}
			f.want("1/1/1")
		})
	}
}

func TestWatchSettings(t *testing.T) {
	f := newWatchFixture(t)
	columns := func() string {
		return f.scalar(`SELECT coalesce(watch_level,'-')||' '||(watch_user IS NOT NULL)::text||' '||(watch_since IS NOT NULL)::text FROM workspace_repositories WHERE workspace_id=$1`, f.ws)
	}
	// Off by default, and on a repository whose AI was only just enabled.
	if got := columns(); got != "- false false" {
		t.Fatal("default:", got)
	}
	put := func(body string) int { return f.owner.request("PUT", f.url, body).Code }
	base := `"model":"haiku","timeout":180,"daily":5,"context_kib":16,"instructions":"","product":""}`
	for body, want := range map[string]int{
		`{"enabled":false,"watch":"critical",` + base: 400, // Monitoring needs AI.
		`{"enabled":false,"watch":"error",` + base:    400,
		`{"enabled":true,"watch":"all",` + base:       400,
		`{"enabled":true,"watch":"warning",` + base:   400,
		`{"enabled":true,"watch":"Critical",` + base:  400,
		`{"enabled":true,"watch":"critical",` + base:  200,
	} {
		if code := put(body); code != want {
			t.Fatal(body, code)
		}
	}
	if got := columns(); got != "critical true true" {
		t.Fatal("enabled:", got)
	}
	if view := f.owner.request("GET", f.url, ""); !strings.Contains(view.Body.String(), `"watch":"critical"`) {
		t.Fatal("setting not returned:", view.Body.String())
	}
	// Settings without the field, as saved before this release, turn monitoring off.
	if code := put(`{"enabled":true,` + base); code != 200 || columns() != "- false false" {
		t.Fatal("legacy body", code, columns())
	}
	// Disabling AI stops monitoring with it.
	f.watch("error")
	if code := put(`{"enabled":false,"watch":"",` + base); code != 200 || columns() != "- false false" {
		t.Fatal("disable", code, columns())
	}
	// Changing the level starts a new window: incidents from before it are left alone.
	// Saving the same level again, to change the budget or instructions, keeps it.
	since := func() string {
		return f.scalar(`SELECT watch_since::text FROM workspace_repositories WHERE workspace_id=$1`, f.ws)
	}
	f.watch("error")
	f.event("critical")
	first := since()
	f.watch("error")
	if since() != first {
		t.Fatal("window restarted by an unchanged save")
	}
	f.watch("critical")
	if since() == first {
		t.Fatal("window not restarted by a new level")
	}
	f.want("0/0/0")
	// Members cannot read or change the settings, and outsiders cannot see the workspace.
	member, _ := f.member("member", "member")
	if code := f.save(member, "", 100); code != 403 {
		t.Fatal("member changed settings", code)
	}
	if code := f.save(f.h.login("other"), "", 100); code != 404 {
		t.Fatal("outsider reached settings", code)
	}
	if got := columns(); got != "critical true true" {
		t.Fatal("unauthorized save changed monitoring:", got)
	}
	// The audit log records the level and no settings text.
	audit := f.scalar(`SELECT metadata::text FROM workspace_audit_events WHERE workspace_id=$1 AND event_type='investigation_settings_updated' ORDER BY created_at DESC LIMIT 1`, f.ws)
	if !strings.Contains(audit, `"watch": "critical"`) || strings.Contains(audit, "Sales") || strings.Contains(audit, "Focus") {
		t.Fatal("audit:", audit)
	}
}

func TestWatchAuthorization(t *testing.T) {
	t.Run("removed manager", func(t *testing.T) {
		f := newWatchFixture(t)
		admin, id := f.member("admin", "admin")
		if code := f.save(admin, "critical", 100); code != 200 {
			t.Fatal(code)
		}
		if got := f.scalar(`SELECT watch_user::text FROM workspace_repositories WHERE workspace_id=$1`, f.ws); got != id {
			t.Fatal("monitoring runs as", got)
		}
		f.event("critical")
		if r := f.owner.request("DELETE", f.root+"/members/"+id, ""); r.Code >= 300 {
			t.Fatal(r.Body.String())
		}
		f.want("0/0/0")
		if view := f.owner.request("GET", f.url, ""); !strings.Contains(view.Body.String(), `"watch":""`) {
			t.Fatal("settings still show monitoring:", view.Body.String())
		}
		// Coming back does not revive monitoring the manager set up before leaving.
		addMember(t, f.owner, f.ws, "admin", "admin", 201)
		f.event("critical")
		f.want("0/0/0")
		// Saving again does.
		if code := f.save(admin, "critical", 100); code != 200 {
			t.Fatal(code)
		}
		f.event("critical")
		f.want("1/1/1")
	})
	t.Run("demoted manager", func(t *testing.T) {
		f := newWatchFixture(t)
		admin, id := f.member("admin", "admin")
		if code := f.save(admin, "critical", 100); code != 200 {
			t.Fatal(code)
		}
		role := func(to string) {
			t.Helper()
			if r := f.owner.request("PATCH", f.root+"/members/"+id, fmt.Sprintf(`{"role":%q}`, to)); r.Code != 200 {
				t.Fatal(r.Body.String())
			}
		}
		role("member")
		f.event("critical")
		f.want("0/0/0")
		// Other managers see that nothing is monitored any more.
		if view := f.owner.request("GET", f.url, ""); !strings.Contains(view.Body.String(), `"watch":""`) {
			t.Fatal("settings still show monitoring:", view.Body.String())
		}
		// Promotion alone does not revive it either: the manager must opt in again.
		role("admin")
		f.event("critical")
		f.want("0/0/0")
		if code := f.save(admin, "critical", 100); code != 200 {
			t.Fatal(code)
		}
		f.event("critical")
		f.want("1/1/1")
	})
	t.Run("demoted after admission", func(t *testing.T) {
		f := newWatchFixture(t)
		admin, id := f.member("admin", "admin")
		if code := f.save(admin, "critical", 100); code != 200 {
			t.Fatal(code)
		}
		f.event("critical")
		f.want("1/1/1")
		if r := f.owner.request("PATCH", f.root+"/members/"+id, `{"role":"member"}`); r.Code != 200 {
			t.Fatal(r.Body.String())
		}
		agent := &scriptedAgent{}
		process(t, f.worker, agent)
		if got := f.scalar(`SELECT status||' '||failure FROM investigations WHERE workspace_id=$1`, f.ws); got != "failed access_revoked" || agent.calls.Load() != 0 {
			t.Fatal("ran without authority:", got, agent.calls.Load())
		}
	})
	t.Run("access revoked after admission", func(t *testing.T) {
		f := newWatchFixture(t)
		f.watch("critical")
		f.event("critical")
		f.want("1/1/1")
		f.h.mock.setRepositories(42)
		agent := &scriptedAgent{}
		process(t, f.worker, agent)
		if got := f.scalar(`SELECT status||' '||failure FROM investigations WHERE workspace_id=$1`, f.ws); got != "failed github_access" || agent.calls.Load() != 0 {
			t.Fatal("ran without GitHub access:", got, agent.calls.Load())
		}
		// A failed automatic run is not retried, even once access returns.
		f.h.mock.setRepositories(42, ghub.Repository{ID: 99, FullName: "team/service"})
		f.want("1/1/1")
	})
	t.Run("monitoring switched off after admission", func(t *testing.T) {
		f := newWatchFixture(t)
		f.watch("critical")
		f.event("critical")
		f.want("1/1/1")
		f.watch("")
		agent := &scriptedAgent{}
		process(t, f.worker, agent)
		if got := f.scalar(`SELECT status||' '||failure FROM investigations WHERE workspace_id=$1`, f.ws); got != "failed settings_changed" || agent.calls.Load() != 0 {
			t.Fatal("ran under replaced settings:", got, agent.calls.Load())
		}
	})
	t.Run("another manager takes over", func(t *testing.T) {
		f := newWatchFixture(t)
		f.watch("critical")
		admin, id := f.member("admin", "admin")
		signalA, incidentA := f.event("critical")
		f.want("1/1/1")
		process(t, f.worker, &scriptedAgent{})
		// A different manager saving the same level starts their own window.
		f.event("critical")
		if code := f.save(admin, "critical", 100); code != 200 {
			t.Fatal(code)
		}
		f.want("1/1/1")
		signalB, incidentB := f.event("critical")
		f.want("2/2/2")
		process(t, f.worker, &scriptedAgent{})
		if got := f.scalar(`SELECT requested_by::text FROM investigations WHERE workspace_id=$1 AND incident_id=$2`, f.ws, incidentB); got != id {
			t.Fatal("second run requested by", got)
		}
		// Each manager reads only their own reports.
		urlA := f.root + "/signals/" + signalA + "/investigations?incident=" + incidentA
		urlB := f.root + "/signals/" + signalB + "/investigations?incident=" + incidentB
		if a, b := viewOf(t, f.owner, urlA), viewOf(t, f.owner, urlB); len(a.History) != 1 || len(b.History) != 0 {
			t.Fatal("owner sees", len(a.History), len(b.History))
		}
		if a, b := viewOf(t, admin, urlA), viewOf(t, admin, urlB); len(a.History) != 0 || len(b.History) != 1 {
			t.Fatal("admin sees", len(a.History), len(b.History))
		}
	})
	t.Run("ownership transferred", func(t *testing.T) {
		f := newWatchFixture(t)
		f.watch("critical")
		_, id := f.member("admin", "admin")
		if r := f.owner.request("POST", f.root+"/transfer-ownership", fmt.Sprintf(`{"user_id":%q}`, id)); r.Code >= 300 {
			t.Fatal(r.Body.String())
		}
		// The former owner stays a manager, so monitoring continues under their access.
		_, incident := f.event("critical")
		f.want("1/1/1")
		if got := f.scalar(`SELECT (requested_by<>$3::uuid)::text FROM investigations WHERE workspace_id=$1 AND incident_id=$2`, f.ws, incident, id); got != "true" {
			t.Fatal("ran as the new owner")
		}
	})
	t.Run("repository disconnected and reconnected", func(t *testing.T) {
		f := newWatchFixture(t)
		f.watch("critical")
		f.event("critical")
		if r := f.owner.request("DELETE", f.root+"/repositories/99", ""); r.Code >= 300 {
			t.Fatal(r.Body.String())
		}
		f.want("0/0/0")
		if r := f.owner.request("POST", f.root+"/repositories", `{"repository_id":99,"installation_id":42}`); r.Code != 200 {
			t.Fatal(r.Body.String())
		}
		if got := f.scalar(`SELECT (watch_user IS NULL AND investigation_settings IS NULL)::text FROM workspace_repositories WHERE workspace_id=$1`, f.ws); got != "true" {
			t.Fatal("reconnecting restored monitoring")
		}
		f.want("0/0/0")
	})
	t.Run("another workspace", func(t *testing.T) {
		f := newWatchFixture(t)
		f.watch("critical")
		// The same repository in a second workspace keeps its own settings.
		other := createWorkspace(t, f.owner, "Elsewhere")
		root := "/api/workspaces/" + other.ID
		if r := f.owner.request("POST", root+"/repositories", `{"repository_id":99,"installation_id":42}`); r.Code != 200 {
			t.Fatal(r.Body.String())
		}
		f.exec(`INSERT INTO repository_analyses(workspace_id,github_repository_id,installation_id,commit_sha,status,memory)
 VALUES($1,99,42,repeat('b',40),'completed','{"product":"Elsewhere"}')`, other.ID)
		src := f.source(f.owner, root, "generic", 99)
		f.seq++
		req := httptest.NewRequest("POST", "/api/ingest/"+src, strings.NewReader(`{"id":"x1","title":"elsewhere outage","severity":"critical","fingerprint":"elsewhere"}`))
		req.Header.Set("Authorization", "Bearer "+fixtureToken)
		if r := f.h.serve(req); r.Code != 200 {
			t.Fatal(r.Body.String())
		}
		f.want("0/0/0")
		if got := f.scalar(`SELECT count(*)::text FROM investigations WHERE workspace_id=$1`, other.ID); got != "0" {
			t.Fatal("ran in a workspace that never opted in:", got)
		}
	})
	t.Run("one repository without access does not block another", func(t *testing.T) {
		f := newWatchFixture(t)
		second := f.secondRepository()
		f.watch("critical")
		// Each repository is monitored under its own saved settings.
		signal98, _ := f.send(second, "other repository outage", "critical", nil)
		url98 := f.root + "/signals/" + signal98 + "/investigations"
		if r := f.owner.request("PUT", url98, `{"enabled":true,"watch":"critical","model":"haiku","timeout":180,"daily":100,"context_kib":16,"instructions":"","product":""}`); r.Code != 200 {
			t.Fatal(r.Body.String())
		}
		f.event("critical")
		_, incident98 := f.send(second, "other repository outage again", "critical", nil)
		f.h.mock.setRepositories(42, ghub.Repository{ID: 98, FullName: "team/other"})
		if err := f.scan(); err == nil {
			t.Fatal("expected the revoked repository to be reported")
		}
		if got := f.scalar(`SELECT count(*)::text FROM investigations WHERE workspace_id=$1 AND incident_id=$2`, f.ws, incident98); got != "1" {
			t.Fatal("healthy repository was skipped:", got)
		}
		if got := f.counts(); got != "1/1/1" {
			t.Fatal(got)
		}
	})
	t.Run("audit carries no report or settings", func(t *testing.T) {
		f := newWatchFixture(t)
		f.watch("critical")
		f.event("critical")
		f.want("1/1/1")
		process(t, f.worker, &scriptedAgent{})
		audit := f.scalar(`SELECT string_agg(metadata::text,' ') FROM workspace_audit_events WHERE workspace_id=$1 AND event_type LIKE 'investigation%'`, f.ws)
		for _, private := range []string{"checkout timeout", "hypothesis", "Sales", "Focus on checkout", "fake-claude", "fake-sprites", fixtureToken} {
			if strings.Contains(audit, private) {
				t.Fatalf("audit leaked %q: %s", private, audit)
			}
		}
		if !strings.Contains(audit, `"automatic": true`) {
			t.Fatal("automatic admission not recorded:", audit)
		}
	})
}

func TestWatchDeduplicationAndPriority(t *testing.T) {
	t.Run("repeated and related events share one run", func(t *testing.T) {
		f := newWatchFixture(t)
		f.correlate(true)
		f.watch("critical")
		other := f.source(f.owner, f.root, "posthog", 99)
		shared := map[string]any{"service": "checkout", "endpoint": "/checkout", "environment": "production"}
		_, incident := f.send(f.src, "checkout exception", "critical", shared)
		for i := 0; i < 5; i++ {
			f.send(f.src, "checkout exception", "critical", shared)
		}
		if _, again := f.send(f.src, "checkout exception spike", "critical", shared); again != incident {
			t.Fatal("fixture: related event opened its own incident")
		}
		req := httptest.NewRequest("POST", "/api/ingest/"+other, strings.NewReader(`{"event":"$exception","uuid":"ph-1","properties":{"$exception_message":"checkout exception","service":"checkout","endpoint":"/checkout","environment":"production"}}`))
		req.RemoteAddr = "10.8.0.1:1000"
		req.Header.Set("Authorization", "Bearer "+fixtureToken)
		if r := f.h.serve(req); r.Code != 200 {
			t.Fatal(r.Body.String())
		}
		for i := 0; i < 5; i++ {
			f.want("1/1/1")
		}
		process(t, f.worker, &scriptedAgent{})
		// More deliveries to an investigated incident cost nothing further.
		f.send(f.src, "checkout exception", "critical", shared)
		f.send(f.src, "checkout exception surge", "critical", shared)
		f.want("1/1/1")
	})
	t.Run("critical first, oldest first, one per repository per scan", func(t *testing.T) {
		f := newWatchFixture(t)
		second := f.secondRepository()
		f.watch("error")
		_, firstError := f.event("error")
		_, secondError := f.event("error")
		_, critical := f.event("critical")
		f.event("warning")
		f.send(second, "unwatched repository outage", "critical", nil)
		order := []string{critical, firstError, secondError}
		for i, incident := range order {
			f.want(fmt.Sprintf("%d/%d/%d", i+1, i+1, i+1))
			if got := f.scalar(`SELECT incident_id::text FROM investigations WHERE workspace_id=$1 ORDER BY created_at DESC LIMIT 1`, f.ws); got != incident {
				t.Fatalf("scan %d admitted %s, want %s", i+1, got, incident)
			}
		}
		f.want("3/3/3")
	})
	t.Run("several qualifying signals in one incident", func(t *testing.T) {
		f := newWatchFixture(t)
		f.correlate(true)
		f.watch("error")
		shared := map[string]any{"service": "checkout", "endpoint": "/checkout", "environment": "production"}
		_, incident := f.send(f.src, "checkout exception", "error", shared)
		critical, again := f.send(f.src, "checkout exception fatal", "critical", shared)
		if again != incident {
			t.Fatal("fixture grouping")
		}
		f.want("1/1/1")
		// The critical signal anchors the run.
		if got := f.scalar(`SELECT signal_id::text FROM investigations WHERE workspace_id=$1`, f.ws); got != critical {
			t.Fatal("anchored on", got)
		}
		f.want("1/1/1")
	})
	t.Run("an incident shared by two repositories runs once", func(t *testing.T) {
		f := newWatchFixture(t)
		second := f.secondRepository()
		f.correlate(true)
		f.watch("critical")
		shared := map[string]any{"service": "checkout", "endpoint": "/checkout", "environment": "production"}
		signal98, _ := f.send(second, "checkout exception", "critical", shared)
		if r := f.owner.request("PUT", f.root+"/signals/"+signal98+"/investigations", `{"enabled":true,"watch":"critical","model":"haiku","timeout":180,"daily":100,"context_kib":16,"instructions":"","product":""}`); r.Code != 200 {
			t.Fatal(r.Body.String())
		}
		_, incident := f.send(f.src, "checkout exception", "critical", shared)
		if _, joined := f.send(second, "checkout exception again", "critical", shared); joined != incident {
			t.Fatal("fixture: repositories did not share the incident")
		}
		for i := 0; i < 3; i++ {
			if err := f.scan(); err != nil {
				t.Fatal(err)
			}
		}
		if got := f.scalar(`SELECT count(*)::text FROM investigations WHERE workspace_id=$1 AND incident_id=$2`, f.ws, incident); got != "1" {
			t.Fatal("shared incident investigated", got, "times")
		}
	})
}

func TestWatchConcurrency(t *testing.T) {
	scanAll := func(t *testing.T, f *watchFixture, handlers []*workspace.Handler, extra func()) {
		t.Helper()
		var wg sync.WaitGroup
		start := make(chan struct{})
		errs := make(chan error, 64)
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func(h *workspace.Handler) {
				defer wg.Done()
				<-start
				errs <- h.ScanTestWatch(context.Background())
			}(handlers[i%len(handlers)])
		}
		if extra != nil {
			wg.Add(1)
			go func() { defer wg.Done(); <-start; extra() }()
		}
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal("scan:", err)
			}
		}
	}
	// Two API instances share the database, as during a rolling restart.
	instances := func(f *watchFixture) []*workspace.Handler {
		return []*workspace.Handler{f.worker, workspace.New(f.db, f.h.auth)}
	}
	t.Run("two instances admit each incident once", func(t *testing.T) {
		f := newWatchFixture(t)
		f.watch("critical")
		for round := 1; round <= 3; round++ {
			_, incident := f.event("critical")
			scanAll(t, f, instances(f), nil)
			if got := f.scalar(`SELECT count(*)::text FROM investigations WHERE workspace_id=$1 AND incident_id=$2`, f.ws, incident); got != "1" {
				t.Fatal("round", round, "admitted", got)
			}
			if got, want := f.counts(), fmt.Sprintf("%d/%d/%d", round, round, round); got != want {
				t.Fatal(got, want)
			}
		}
	})
	t.Run("manual request racing the scheduler", func(t *testing.T) {
		f := newWatchFixture(t)
		f.watch("critical")
		admin, _ := f.member("admin", "admin")
		for round := 1; round <= 3; round++ {
			signal, incident := f.event("critical")
			// The saving manager and a second manager both click while scans run.
			clients := []*sessionClient{f.owner, admin}
			scanAll(t, f, instances(f), func() {
				f.manual(clients[round%2], signal, incident)
			})
			if got := f.scalar(`SELECT count(*)::text FROM investigations WHERE workspace_id=$1 AND incident_id=$2`, f.ws, incident); got != "1" {
				t.Fatal("round", round, "admitted", got)
			}
			if got := f.scalar(`SELECT runs::text FROM investigation_usage WHERE workspace_id=$1`, f.ws); got != fmt.Sprint(round) {
				t.Fatal("round", round, "budget", got)
			}
		}
	})
	t.Run("concurrent admissions stay within the budget", func(t *testing.T) {
		f := newWatchFixture(t)
		second := f.secondRepository()
		if code := f.save(f.owner, "critical", 1); code != 200 {
			t.Fatal(code)
		}
		signal98, _ := f.send(second, "other repository outage", "critical", nil)
		if r := f.owner.request("PUT", f.root+"/signals/"+signal98+"/investigations", `{"enabled":true,"watch":"critical","model":"haiku","timeout":180,"daily":1,"context_kib":16,"instructions":"","product":""}`); r.Code != 200 {
			t.Fatal(r.Body.String())
		}
		f.event("critical")
		f.send(second, "other repository outage again", "critical", nil)
		scanAll(t, f, instances(f), nil)
		if got := f.counts(); got != "1/1/1" {
			t.Fatal("two repositories overran a budget of one:", got)
		}
	})
	t.Run("settings saved while scanning", func(t *testing.T) {
		f := newWatchFixture(t)
		f.watch("critical")
		f.event("critical")
		scanAll(t, f, instances(f), func() { f.watch("") })
		// Whichever won, nothing is admitted once monitoring is off.
		before := f.counts()
		f.event("critical")
		f.want(before)
		if got := f.scalar(`SELECT count(*)::text FROM investigations WHERE workspace_id=$1`, f.ws); got != "0" && got != "1" {
			t.Fatal(got)
		}
	})
}

func TestWatchBudget(t *testing.T) {
	t.Run("shared with manual runs", func(t *testing.T) {
		f := newWatchFixture(t)
		if code := f.save(f.owner, "critical", 2); code != 200 {
			t.Fatal(code)
		}
		manualSignal, manualIncident := f.event("warning")
		if code := f.manual(f.owner, manualSignal, manualIncident); code != 202 {
			t.Fatal(code)
		}
		f.event("critical")
		_, waiting := f.event("critical")
		f.want("2/2/1")
		// Exhausted: scans admit nothing and a manual request is refused without charge.
		for i := 0; i < 3; i++ {
			f.want("2/2/1")
		}
		late, lateIncident := f.event("error")
		if code := f.manual(f.owner, late, lateIncident); code != 429 {
			t.Fatal("manual run past the budget", code)
		}
		f.want("2/2/1")
		// A failed admitted run still counts.
		f.exec(`UPDATE investigations SET status='failed',failure='timeout',settings=NULL,finished_at=now() WHERE workspace_id=$1`, f.ws)
		f.want("2/2/1")
		// A restarted API reads the same usage.
		if err := workspace.New(f.db, f.h.auth).ScanTestWatch(context.Background()); err != nil || f.counts() != "2/2/1" {
			t.Fatal("restart reset the budget", err, f.counts())
		}
		// Raising the workspace limit lets the waiting incident through.
		f.exec(`UPDATE workspaces SET investigation_limit=3 WHERE id=$1`, f.ws)
		f.want("3/3/2")
		if got := f.scalar(`SELECT incident_id::text FROM investigations WHERE workspace_id=$1 ORDER BY created_at DESC LIMIT 1`, f.ws); got != waiting {
			t.Fatal("admitted", got)
		}
		f.want("3/3/2")
	})
	t.Run("raising the limit in settings keeps waiting incidents", func(t *testing.T) {
		f := newWatchFixture(t)
		if code := f.save(f.owner, "critical", 1); code != 200 {
			t.Fatal(code)
		}
		f.event("critical")
		_, waiting := f.event("critical")
		f.want("1/1/1")
		f.want("1/1/1")
		if code := f.save(f.owner, "critical", 2); code != 200 {
			t.Fatal(code)
		}
		f.want("2/2/2")
		if got := f.scalar(`SELECT incident_id::text FROM investigations WHERE workspace_id=$1 ORDER BY created_at DESC LIMIT 1`, f.ws); got != waiting {
			t.Fatal("admitted", got)
		}
	})
	t.Run("resets at midnight UTC", func(t *testing.T) {
		f := newWatchFixture(t)
		if code := f.save(f.owner, "critical", 1); code != 200 {
			t.Fatal(code)
		}
		f.exec(`INSERT INTO investigation_usage(workspace_id,day,runs) VALUES($1,(now() AT TIME ZONE 'UTC')::date-1,1)`, f.ws)
		f.event("critical")
		f.want("1/1/1")
		if got := f.scalar(`SELECT string_agg(runs::text,',' ORDER BY day) FROM investigation_usage WHERE workspace_id=$1`, f.ws); got != "1,1" {
			t.Fatal("usage by day:", got)
		}
	})
	t.Run("a flood of incidents stops at the limit", func(t *testing.T) {
		f := newWatchFixture(t)
		if code := f.save(f.owner, "error", 3); code != 200 {
			t.Fatal(code)
		}
		f.exec(`INSERT INTO signals(workspace_id,source_id,title,severity,fingerprint)
 SELECT $1,$2,'flood '||n,CASE WHEN n%2=0 THEN 'critical' ELSE 'error' END,'flood '||n FROM generate_series(1,200) n`, f.ws, f.src)
		f.exec(`INSERT INTO incidents(workspace_id,id) SELECT workspace_id,id FROM signals WHERE workspace_id=$1 AND title LIKE 'flood %'`, f.ws)
		f.exec(`UPDATE signals SET incident_id=id WHERE workspace_id=$1 AND title LIKE 'flood %'`, f.ws)
		agent := &scriptedAgent{}
		for i := 0; i < 30; i++ {
			if err := f.scan(); err != nil {
				t.Fatal(err)
			}
			_ = f.worker.ProcessTestInvestigation(context.Background(), agent)
		}
		if got := f.counts(); got != "3/3/3" || agent.calls.Load() != 3 {
			t.Fatal("flood admitted", got, "agent calls", agent.calls.Load())
		}
	})
}

// These pin down behaviour the requirements leave open.
func TestWatchIncidentChanges(t *testing.T) {
	edit := func(f *watchFixture, body string) {
		f.t.Helper()
		if r := f.owner.request("POST", f.root+"/incidents", body); r.Code != 200 {
			f.t.Fatal(body, r.Body.String())
		}
	}
	t.Run("severity escalates after ingestion", func(t *testing.T) {
		f := newWatchFixture(t)
		f.watch("critical")
		f.send(f.src, "slow checkout", "warning", nil)
		f.want("0/0/0")
		f.send(f.src, "slow checkout", "critical", nil)
		f.want("1/1/1")
	})
	t.Run("reopened incident", func(t *testing.T) {
		f := newWatchFixture(t)
		f.watch("critical")
		_, incident := f.send(f.src, "payment outage", "critical", nil)
		edit(f, fmt.Sprintf(`{"action":"status","id":%q,"status":"resolved"}`, incident))
		f.want("0/0/0")
		// Never investigated while resolved, so reopening makes it eligible.
		edit(f, fmt.Sprintf(`{"action":"status","id":%q,"status":"open"}`, incident))
		f.want("1/1/1")
		process(t, f.worker, &scriptedAgent{})
		// Once investigated, resolving and reopening does not run it again.
		edit(f, fmt.Sprintf(`{"action":"status","id":%q,"status":"resolved"}`, incident))
		edit(f, fmt.Sprintf(`{"action":"status","id":%q,"status":"open"}`, incident))
		f.want("1/1/1")
	})
	t.Run("created while monitoring was off", func(t *testing.T) {
		f := newWatchFixture(t)
		f.watch("critical")
		f.watch("")
		f.event("critical")
		f.want("0/0/0")
		f.watch("critical")
		f.want("0/0/0")
		f.event("critical")
		f.want("1/1/1")
	})
	t.Run("merged incidents", func(t *testing.T) {
		f := newWatchFixture(t)
		f.watch("critical")
		_, investigated := f.event("critical")
		f.want("1/1/1")
		process(t, f.worker, &scriptedAgent{})
		_, fresh := f.event("critical")
		// The report follows the merge, so the combined incident is not investigated again.
		edit(f, fmt.Sprintf(`{"action":"merge","id":%q,"target":%q}`, investigated, fresh))
		f.want("1/1/1")
	})
	t.Run("split incident", func(t *testing.T) {
		f := newWatchFixture(t)
		f.correlate(true)
		f.watch("critical")
		shared := map[string]any{"service": "checkout", "endpoint": "/checkout", "environment": "production"}
		first, incident := f.send(f.src, "checkout exception", "critical", shared)
		second, again := f.send(f.src, "checkout exception fatal", "critical", shared)
		third, _ := f.send(f.src, "checkout exception crash", "critical", shared)
		if again != incident {
			t.Fatal("fixture grouping")
		}
		f.want("1/1/1")
		process(t, f.worker, &scriptedAgent{})
		anchor := f.scalar(`SELECT signal_id::text FROM investigations WHERE workspace_id=$1`, f.ws)
		var others []string
		for _, id := range []string{first, second, third} {
			if id != anchor {
				others = append(others, id)
			}
		}
		// The signal the report was anchored on carries it into its new incident.
		edit(f, fmt.Sprintf(`{"action":"split","id":%q,"signal":%q}`, incident, anchor))
		f.want("1/1/1")
		// Any other signal split out opens an uninvestigated incident, which runs on its own.
		edit(f, fmt.Sprintf(`{"action":"split","id":%q,"signal":%q}`, incident, others[0]))
		f.want("2/2/2")
	})
}
