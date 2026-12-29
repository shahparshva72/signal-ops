package workspace_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	ghub "github.com/shahparshva72/signal-ops/apps/api/internal/integrations/github"
	"github.com/shahparshva72/signal-ops/apps/api/internal/workspace"
)

const goodReport = `{"evidence":["checkout timeout"],"hypothesis":"timeout","confidence":"low","steps":[],"fix":"unknown","references":[{"path":"main.go","line":1}]}`

func framed(report string) []byte {
	return []byte("DIAGNOSIS:" + base64.StdEncoding.EncodeToString([]byte(report)) + ":END")
}

// scriptedAgent stands in for the Sprite. It records what would have been sent.
type scriptedAgent struct {
	mu      sync.Mutex
	calls   atomic.Int32
	prompts []string
	run     func(ctx context.Context, prompt string) ([]byte, error)
}

func (a *scriptedAgent) Execute(ctx context.Context, program []byte, hosts ...string) ([]byte, error) {
	a.calls.Add(1)
	_, encoded, _ := strings.Cut(string(program), "\ndiagnose('")
	encoded, _, _ = strings.Cut(encoded, "')")
	raw, _ := base64.StdEncoding.DecodeString(encoded)
	var input struct{ Prompt string }
	_ = json.Unmarshal(raw, &input)
	a.mu.Lock()
	a.prompts = append(a.prompts, input.Prompt)
	a.mu.Unlock()
	if a.run == nil {
		return framed(goodReport), nil
	}
	return a.run(ctx, input.Prompt)
}

type investigationView struct {
	Monitoring *struct {
		Owner    string
		LastScan *string `json:"last_scan"`
		Stale    bool
	}
	Used      int
	Available bool
	Head      string
	Settings  struct {
		Enabled bool
		Model   string
		Daily   int
		Product string
	}
	History []struct {
		Timeline   []struct{ Stage, Detail string }
		Automatic  bool
		ID, Status string
		Failure    *string
		Report     json.RawMessage
		CommitSHA  string `json:"commit_sha"`
		MemorySHA  string `json:"memory_sha"`
	}
}

func viewOf(t *testing.T, client *sessionClient, url string) investigationView {
	t.Helper()
	r := client.request("GET", url, "")
	var view investigationView
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &view) != nil {
		t.Fatalf("view: %d %s", r.Code, r.Body.String())
	}
	return view
}

func enabledInvestigation(t *testing.T, daily int) (*testHarness, *workspace.Handler, *sessionClient, string, string) {
	t.Helper()
	t.Setenv("SPRITES_TOKEN", "fake-sprites")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "fake-claude")
	h, worker, owner, ws, url := setupInvestigation(t)
	body := strings.Replace(settings, `"daily":2`, fmt.Sprintf(`"daily":%d`, daily), 1)
	if r := owner.request("PUT", url, body); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	return h, worker, owner, ws, url
}

func process(t *testing.T, worker *workspace.Handler, agent workspace.ExecutionProvider) {
	t.Helper()
	if err := worker.ProcessTestInvestigation(context.Background(), agent); err != nil {
		t.Fatal(err)
	}
}

func TestInvestigationFailuresAreSafeAndRetryable(t *testing.T) {
	_, worker, owner, _, url := enabledInvestigation(t, 100)
	const leak = "CANARY-model-output"
	cases := []struct {
		name, want string
		run        func(context.Context, string) ([]byte, error)
	}{
		{"sprite creation or exec failure", "agent_failed", func(context.Context, string) ([]byte, error) { return nil, errors.New("sprite 500 " + leak) }},
		{"invalid Claude authentication", "claude_auth", func(context.Context, string) ([]byte, error) { return []byte("DIAGNOSIS_FAILED:claude_auth:END"), nil }},
		{"subscription limit", "claude_limit", func(context.Context, string) ([]byte, error) { return []byte("DIAGNOSIS_FAILED:claude_limit:END"), nil }},
		{"CLI unavailable", "claude_unavailable", func(context.Context, string) ([]byte, error) {
			return []byte("DIAGNOSIS_FAILED:claude_unavailable:END"), nil
		}},
		{"CLI crash", "claude_failed", func(context.Context, string) ([]byte, error) {
			return []byte("DIAGNOSIS_FAILED:claude_failed:END"), nil
		}},
		{"in-Sprite timeout", "timeout", func(context.Context, string) ([]byte, error) { return []byte("DIAGNOSIS_FAILED:timeout:END"), nil }},
		{"unknown failure code", "invalid_report", func(context.Context, string) ([]byte, error) { return []byte("DIAGNOSIS_FAILED:" + leak + ":END"), nil }},
		{"empty response", "invalid_report", func(context.Context, string) ([]byte, error) { return nil, nil }},
		{"traceback only", "invalid_report", func(context.Context, string) ([]byte, error) { return []byte("Traceback " + leak), nil }},
		{"malformed JSON", "invalid_report", func(context.Context, string) ([]byte, error) { return framed(`{"evidence":[` + leak), nil }},
		{"unsupported confidence", "invalid_report", func(context.Context, string) ([]byte, error) {
			return framed(strings.Replace(goodReport, `"low"`, `"certain"`, 1)), nil
		}},
		{"fabricated file", "invalid_report", func(context.Context, string) ([]byte, error) {
			return framed(strings.Replace(goodReport, "main.go", "invented/"+leak+".go", 1)), nil
		}},
		{"invalid line", "invalid_report", func(context.Context, string) ([]byte, error) {
			return framed(strings.Replace(goodReport, `"line":1`, `"line":999`, 1)), nil
		}},
		{"oversized response", "invalid_report", func(context.Context, string) ([]byte, error) {
			return framed(strings.Replace(goodReport, "timeout", strings.Repeat("x", 60000), 1)), nil
		}},
	}
	for i, tc := range cases {
		if r := owner.request("POST", url, ""); r.Code != 202 {
			t.Fatalf("%s: a failed run blocked the retry: %d %s", tc.name, r.Code, r.Body.String())
		}
		process(t, worker, &scriptedAgent{run: tc.run})
		r := owner.request("GET", url, "")
		view := viewOf(t, owner, url)
		if strings.Contains(r.Body.String(), leak) || strings.Contains(r.Body.String(), "fake-claude") || strings.Contains(r.Body.String(), "fake-sprites") {
			t.Fatalf("%s: sensitive output reached the API response", tc.name)
		}
		last := view.History[0]
		if last.Status != "failed" || last.Failure == nil || *last.Failure != tc.want || string(last.Report) != "null" {
			t.Fatalf("%s: got %s/%v", tc.name, last.Status, last.Failure)
		}
		if tc.want == "invalid_report" {
			if len(last.Timeline) == 0 {
				t.Fatal("missing validation reason")
			}
			stage := last.Timeline[len(last.Timeline)-1]
			if stage.Stage != "Report validation" || stage.Detail == "" {
				t.Fatalf("%s: missing safe validation detail", tc.name)
			}
			if tc.name == "invalid line" && !strings.Contains(stage.Detail, "Source citation") {
				t.Fatal("wrong rejection category")
			}
		}
		if view.Used != i+1 {
			t.Fatalf("%s: failed runs must count toward the budget: used=%d", tc.name, view.Used)
		}
	}
	var leaked int
	if err := worker.TestDatabase().QueryRow(context.Background(), `SELECT count(*) FROM investigations WHERE failure LIKE '%CANARY%' OR report::text LIKE '%CANARY%' OR settings IS NOT NULL`).Scan(&leaked); err != nil || leaked != 0 {
		t.Fatal("failure text or settings persisted", leaked, err)
	}
	// A wrapped valid report after a rejection completes exactly once.
	if r := owner.request("POST", url, ""); r.Code != 202 {
		t.Fatal(r.Code)
	}
	agent := &scriptedAgent{run: func(context.Context, string) ([]byte, error) {
		return framed("Checking {amount}\n```json\n" + goodReport + "\n```"), nil
	}}
	process(t, worker, agent)
	_ = worker.ProcessTestInvestigation(context.Background(), agent)
	view := viewOf(t, owner, url)
	completed := 0
	for _, run := range view.History {
		if run.Status == "completed" {
			completed++
		}
	}
	if completed != 1 || agent.calls.Load() != 1 {
		t.Fatal("duplicate result", completed, agent.calls.Load())
	}
}

func TestInvestigationSnapshotFailures(t *testing.T) {
	t.Setenv("SPRITES_TOKEN", "fake-sprites")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "fake-claude")
	for name, body := range map[string][]byte{"download failure": nil, "invalid archive": []byte("this is not a tarball")} {
		h, worker := analysisHarness(t, func(w http.ResponseWriter, r *http.Request) {
			if body == nil {
				w.WriteHeader(502)
				return
			}
			_, _ = w.Write(body)
		})
		owner := h.login("owner")
		team := createWorkspace(t, owner, "Snapshots")
		h.mock.setRepositories(42, ghub.Repository{ID: 99, FullName: "team/service"})
		root := "/api/workspaces/" + team.ID
		if r := owner.request("POST", root+"/repositories", `{"repository_id":99,"installation_id":42}`); r.Code != 200 {
			t.Fatal(r.Body.String())
		}
		id, err := worker.SeedTestIncident(context.Background(), team.ID)
		if err != nil {
			t.Fatal(err)
		}
		url := root + "/signals/" + id + "/investigations"
		if r := owner.request("PUT", url, settings); r.Code != 200 {
			t.Fatal(r.Code)
		}
		if r := owner.request("POST", url, ""); r.Code != 202 {
			t.Fatal(r.Code)
		}
		agent := &scriptedAgent{}
		process(t, worker, agent)
		view := viewOf(t, owner, url)
		if view.History[0].Failure == nil || *view.History[0].Failure != "snapshot_failed" || agent.calls.Load() != 0 {
			t.Fatalf("%s: %+v", name, view.History[0])
		}
	}
}

func TestInvestigationRevalidatesBeforeSaving(t *testing.T) {
	t.Run("GitHub access revoked during execution", func(t *testing.T) {
		h, worker, owner, _, url := enabledInvestigation(t, 10)
		if r := owner.request("POST", url, ""); r.Code != 202 {
			t.Fatal(r.Code)
		}
		process(t, worker, &scriptedAgent{run: func(context.Context, string) ([]byte, error) {
			h.mock.setRepositories(42)
			return framed(goodReport), nil
		}})
		var status, failure string
		var report *string
		if err := worker.TestDatabase().QueryRow(context.Background(), `SELECT status,failure,report::text FROM investigations`).Scan(&status, &failure, &report); err != nil || status != "failed" || failure != "github_access" || report != nil {
			t.Fatal("unauthorized result saved", status, failure, err)
		}
	})
	t.Run("requester demoted during execution", func(t *testing.T) {
		h, worker, owner, ws, url := enabledInvestigation(t, 10)
		admin := h.login("admin")
		addMember(t, owner, ws, "admin", "admin", 201)
		if r := admin.request("POST", url, ""); r.Code != 202 {
			t.Fatal(r.Code, r.Body.String())
		}
		process(t, worker, &scriptedAgent{run: func(context.Context, string) ([]byte, error) {
			if _, err := worker.TestDatabase().Exec(context.Background(), `UPDATE workspace_members SET role='member' WHERE workspace_id=$1 AND role='admin'`, ws); err != nil {
				t.Error(err)
			}
			return framed(goodReport), nil
		}})
		var status string
		if err := worker.TestDatabase().QueryRow(context.Background(), `SELECT status FROM investigations`).Scan(&status); err != nil || status != "failed" {
			t.Fatal("a demoted requester's result was saved", status, err)
		}
	})
	t.Run("settings changed during execution", func(t *testing.T) {
		_, worker, owner, _, url := enabledInvestigation(t, 10)
		if r := owner.request("POST", url, ""); r.Code != 202 {
			t.Fatal(r.Code)
		}
		process(t, worker, &scriptedAgent{run: func(context.Context, string) ([]byte, error) {
			if r := owner.request("PUT", url, strings.Replace(settings, "Sales", "Retail", 1)); r.Code != 200 {
				t.Error(r.Code)
			}
			return framed(goodReport), nil
		}})
		view := viewOf(t, owner, url)
		if view.History[0].Failure == nil || *view.History[0].Failure != "settings_changed" || view.Settings.Product != "Retail" {
			t.Fatalf("%+v", view.History[0])
		}
	})
	t.Run("repository disconnected during execution", func(t *testing.T) {
		_, worker, owner, ws, url := enabledInvestigation(t, 10)
		if r := owner.request("POST", url, ""); r.Code != 202 {
			t.Fatal(r.Code)
		}
		_ = worker.ProcessTestInvestigation(context.Background(), &scriptedAgent{run: func(context.Context, string) ([]byte, error) {
			if r := owner.request("DELETE", "/api/workspaces/"+ws+"/repositories/99", ""); r.Code != 204 {
				t.Error(r.Code)
			}
			return framed(goodReport), nil
		}})
		var runs, usage int
		db := worker.TestDatabase()
		if err := db.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM investigations),(SELECT runs FROM investigation_usage WHERE workspace_id=$1)`, ws).Scan(&runs, &usage); err != nil || runs != 0 || usage != 1 {
			t.Fatal("disconnect must remove investigations and keep usage", runs, usage, err)
		}
		if r := owner.request("GET", url, ""); r.Code != 404 {
			t.Fatal("signal still reachable", r.Code)
		}
	})
}

func TestInvestigationTimeout(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for the minimum 30 second timeout")
	}
	t.Setenv("SPRITES_TOKEN", "fake-sprites")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "fake-claude")
	_, worker, owner, _, url := setupInvestigation(t)
	if r := owner.request("PUT", url, strings.Replace(settings, "180", "30", 1)); r.Code != 200 {
		t.Fatal(r.Code)
	}
	if r := owner.request("POST", url, ""); r.Code != 202 {
		t.Fatal(r.Code)
	}
	process(t, worker, &scriptedAgent{run: func(ctx context.Context, _ string) ([]byte, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}})
	view := viewOf(t, owner, url)
	if view.History[0].Failure == nil || *view.History[0].Failure != "timeout" {
		t.Fatalf("%+v", view.History[0])
	}
	if r := owner.request("POST", url, ""); r.Code != 202 {
		t.Fatal("timeout blocked the retry", r.Code)
	}
}

func TestInvestigationRecoversInterruptedJobs(t *testing.T) {
	_, worker, owner, _, url := enabledInvestigation(t, 10)
	db := worker.TestDatabase()
	ctx := context.Background()
	if r := owner.request("POST", url, ""); r.Code != 202 {
		t.Fatal(r.Code)
	}
	// The API stopped while the job was running.
	if _, err := db.Exec(ctx, `UPDATE investigations SET status='running',started_at=now()-interval '13 minutes'`); err != nil {
		t.Fatal(err)
	}
	if r := owner.request("POST", url, ""); r.Code != 202 || viewOf(t, owner, url).Used != 1 {
		t.Fatal("a stuck job must stay the single active job")
	}
	agent := &scriptedAgent{}
	_ = worker.ProcessTestInvestigation(ctx, agent)
	view := viewOf(t, owner, url)
	if view.History[0].Failure == nil || *view.History[0].Failure != "interrupted" || agent.calls.Load() != 0 {
		t.Fatalf("%+v", view.History[0])
	}
	// A job nobody picked up for 30 minutes expires, even with the worker disabled.
	if r := owner.request("POST", url, ""); r.Code != 202 {
		t.Fatal(r.Code)
	}
	if _, err := db.Exec(ctx, `UPDATE investigations SET created_at=now()-interval '31 minutes' WHERE status='queued'`); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "")
	_ = worker.ProcessTestInvestigation(ctx, agent)
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "fake-claude")
	var stuck int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM investigations WHERE status IN ('queued','running')`).Scan(&stuck); err != nil || stuck != 0 {
		t.Fatal("job stayed busy", stuck, err)
	}
	if r := owner.request("POST", url, ""); r.Code != 202 {
		t.Fatal("recovery did not allow a retry", r.Code)
	}
	process(t, worker, agent)
	if viewOf(t, owner, url).History[0].Status != "completed" {
		t.Fatal("retry after recovery failed")
	}
}

func TestInvestigationBudgetAndConcurrency(t *testing.T) {
	h, worker, owner, ws, url := enabledInvestigation(t, 3)
	db := worker.TestDatabase()
	ctx := context.Background()
	root := "/api/workspaces/" + ws
	var urls []string
	rows, err := db.Query(ctx, `INSERT INTO signals(workspace_id,source_id,title,severity,fingerprint)
 SELECT $1,id,'extra '||n,'error','extra'||n FROM signal_sources, generate_series(1,8) n WHERE workspace_id=$1 RETURNING id::text`, ws)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		urls = append(urls, root+"/signals/"+id+"/investigations")
	}
	rows.Close()

	// Eight signals at once against a limit of three.
	codes := concurrentRequests(len(urls), func(i int) (int, string) {
		r := owner.request("POST", urls[i], "")
		return r.Code, r.Body.String()
	})
	accepted, refused := 0, 0
	for _, code := range codes {
		switch code {
		case 202:
			accepted++
		case 429:
			refused++
		}
	}
	var active, used int
	if err := db.QueryRow(ctx, `SELECT (SELECT count(*) FROM investigations WHERE status='queued'),(SELECT runs FROM investigation_usage WHERE workspace_id=$1)`, ws).Scan(&active, &used); err != nil {
		t.Fatal(err)
	}
	if accepted != 3 || refused != 5 || active != 3 || used != 3 {
		t.Fatalf("limit exceeded: codes=%v active=%d used=%d", codes, active, used)
	}
	if r := owner.request("POST", url, ""); r.Code != 429 || responseError(r) != "investigation_budget" {
		t.Fatal("budget bypass", r.Code)
	}

	// Several workers share the queue: every job runs once.
	agent := &scriptedAgent{}
	worker.UseTestAgent(agent)
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = worker.ProcessTestInvestigation(ctx, nil)
		}()
	}
	wg.Wait()
	var completed int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM investigations WHERE status='completed'`).Scan(&completed); err != nil || completed != 3 || agent.calls.Load() != 3 {
		t.Fatal("a job was claimed twice or not at all", completed, agent.calls.Load())
	}

	// Deleting the signals does not refund the day.
	if _, err := db.Exec(ctx, `DELETE FROM signals WHERE workspace_id=$1 AND title LIKE 'extra %'`, ws); err != nil {
		t.Fatal(err)
	}
	if view := viewOf(t, owner, url); view.Used != 3 {
		t.Fatal("deleting signals refunded usage", view.Used)
	}

	// Another workspace has its own budget.
	other := createWorkspace(t, owner, "Second")
	otherRoot := "/api/workspaces/" + other.ID
	if r := owner.request("POST", otherRoot+"/repositories", `{"repository_id":99,"installation_id":42}`); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	otherSignal, err := worker.SeedTestIncident(ctx, other.ID)
	if err != nil {
		t.Fatal(err)
	}
	otherURL := otherRoot + "/signals/" + otherSignal + "/investigations"
	if view := viewOf(t, owner, otherURL); view.Settings.Enabled || view.Used != 0 || view.Settings.Daily != 10 {
		t.Fatalf("settings or usage crossed workspaces: %+v", view)
	}
	if r := owner.request("PUT", otherURL, settings); r.Code != 200 {
		t.Fatal(r.Code)
	}
	if r := owner.request("POST", otherURL, ""); r.Code != 202 {
		t.Fatal("another workspace's usage blocked this one", r.Code)
	}
	if view := viewOf(t, owner, url); view.Used != 3 || view.Settings.Daily != 3 {
		t.Fatal("budget shared across workspaces")
	}

	// The budget is per UTC day.
	if _, err := db.Exec(ctx, `UPDATE investigation_usage SET day=day-1 WHERE workspace_id=$1`, ws); err != nil {
		t.Fatal(err)
	}
	if view := viewOf(t, owner, url); view.Used != 0 {
		t.Fatal("yesterday's usage counted today", view.Used)
	}
	if r := owner.request("POST", url, ""); r.Code != 202 {
		t.Fatal("budget did not reset", r.Code)
	}
	_ = h
}

func TestInvestigationContextStaysInsideTheRepository(t *testing.T) {
	h, worker, owner, ws, url := enabledInvestigation(t, 10)
	db := worker.TestDatabase()
	ctx := context.Background()
	h.mock.setRepositories(42, ghub.Repository{ID: 99, FullName: "team/service"}, ghub.Repository{ID: 98, FullName: "team/other"})
	if r := owner.request("POST", "/api/workspaces/"+ws+"/repositories", `{"repository_id":98,"installation_id":42}`); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	other := createWorkspace(t, owner, "Elsewhere")
	if r := owner.request("POST", "/api/workspaces/"+other.ID+"/repositories", `{"repository_id":99,"installation_id":42}`); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	for _, q := range []string{
		`INSERT INTO signals(workspace_id,source_id,title,severity,fingerprint,occurrences) SELECT workspace_id,id,'SAME-REPO analytics event','info','a',4 FROM signal_sources WHERE workspace_id=$1`,
		`INSERT INTO signals(workspace_id,source_id,title,severity,fingerprint,last_seen) SELECT workspace_id,id,'STALE two days ago','error','s',now()-interval '49 hours' FROM signal_sources WHERE workspace_id=$1`,
		`WITH src AS (INSERT INTO signal_sources(workspace_id,repository_id,kind,project,secret) VALUES($1,98,'generic','other','CANARY-source-secret') RETURNING id,workspace_id)
		 INSERT INTO signals(workspace_id,source_id,title,severity,fingerprint) SELECT workspace_id,id,'OTHER-REPO checkout timeout','error','o' FROM src`,
	} {
		if _, err := db.Exec(ctx, q, ws); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(ctx, `WITH src AS (INSERT INTO signal_sources(workspace_id,repository_id,kind,project,secret) VALUES($1,99,'generic','x','y') RETURNING id,workspace_id)
		INSERT INTO signals(workspace_id,source_id,title,severity,fingerprint) SELECT workspace_id,id,'OTHER-WORKSPACE checkout timeout','error','w' FROM src`, other.ID); err != nil {
		t.Fatal(err)
	}
	if r := owner.request("POST", url, ""); r.Code != 202 {
		t.Fatal(r.Code)
	}
	agent := &scriptedAgent{}
	process(t, worker, agent)
	prompt := agent.prompts[0]
	for _, want := range []string{"checkout timeout", "nearby order failure", "SAME-REPO analytics event", "Focus on checkout", "Sales", "Parcel tracker", strings.Repeat("a", 40), strings.Repeat("b", 40)} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt is missing %q", want)
		}
	}
	for _, banned := range []string{"OTHER-REPO", "OTHER-WORKSPACE", "STALE", "CANARY", "fake-sprites", "fake-claude", "token-owner", "refresh-owner", "dummy", "fingerprint", "signalops_session"} {
		if strings.Contains(prompt, banned) {
			t.Errorf("prompt contains %q", banned)
		}
	}
	view := viewOf(t, owner, url)
	if view.History[0].CommitSHA != strings.Repeat("a", 40) || view.History[0].MemorySHA != strings.Repeat("b", 40) || view.Head != strings.Repeat("a", 40) {
		t.Fatalf("pinned revisions: %+v", view.History[0])
	}
	// Another tenant's signal cannot be reached through this workspace.
	var foreign string
	if err := db.QueryRow(ctx, `SELECT id::text FROM signals WHERE workspace_id=$1`, other.ID).Scan(&foreign); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"GET", "PUT", "POST"} {
		if r := owner.request(method, "/api/workspaces/"+ws+"/signals/"+foreign+"/investigations", settings); r.Code != 404 {
			t.Fatalf("%s reached another workspace's signal: %d", method, r.Code)
		}
	}
}

func TestInvestigationSettingsValidationAndStorage(t *testing.T) {
	t.Setenv("SPRITES_TOKEN", "fake-sprites")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "fake-claude")
	h, worker, owner, ws, url := setupInvestigation(t)
	db := worker.TestDatabase()
	ctx := context.Background()
	if view := viewOf(t, owner, url); view.Settings.Enabled || view.Settings.Model != "haiku" || view.Settings.Daily != 10 || !view.Available {
		t.Fatalf("defaults: %+v", view)
	}
	put := func(mutate func(map[string]any)) int {
		var body map[string]any
		_ = json.Unmarshal([]byte(settings), &body)
		mutate(body)
		raw, _ := json.Marshal(body)
		return owner.request("PUT", url, string(raw)).Code
	}
	for name, tc := range map[string]struct {
		key   string
		value any
		want  int
	}{
		"haiku": {"model", "haiku", 200}, "sonnet": {"model", "sonnet", 200}, "opus": {"model", "opus", 200},
		"unknown model": {"model", "gpt", 400}, "full model id": {"model", "claude-haiku-5-5", 400}, "empty model": {"model", "", 400},
		"timeout 29": {"timeout", 29, 400}, "timeout 30": {"timeout", 30, 200}, "timeout 600": {"timeout", 600, 200}, "timeout 601": {"timeout", 601, 400},
		"context 15": {"context_kib", 15, 400}, "context 16": {"context_kib", 16, 200}, "context 128": {"context_kib", 128, 200}, "context 129": {"context_kib", 129, 400},
		"daily 0": {"daily", 0, 400}, "daily 1": {"daily", 1, 200}, "daily 100": {"daily", 100, 200}, "daily 101": {"daily", 101, 400}, "daily negative": {"daily", -5, 400},
		"product 4000 bytes": {"product", strings.Repeat("p", 4000), 200}, "product 4001 bytes": {"product", strings.Repeat("p", 4001), 400},
		"product 4000 bytes of UTF-8": {"product", strings.Repeat("é", 2000), 200}, "product 4002 bytes of UTF-8": {"product", strings.Repeat("é", 2001), 400},
		"instructions 4000": {"instructions", strings.Repeat("i", 4000), 200}, "instructions 4001": {"instructions", strings.Repeat("i", 4001), 400},
		"wrong type": {"timeout", "fast", 400},
	} {
		if got := put(func(body map[string]any) { body[tc.key] = tc.value }); got != tc.want {
			t.Errorf("%s: got %d, want %d", name, got, tc.want)
		}
	}
	if r := owner.request("PUT", url, `{"enabled":true`); r.Code != 400 {
		t.Error("malformed JSON accepted")
	}
	if r := owner.requestCSRF("PUT", url, settings, false); r.Code != 403 || responseError(r) != "csrf_failed" {
		t.Error("settings changed without CSRF", r.Code)
	}
	if r := owner.requestCSRF("POST", url, "", false); r.Code != 403 {
		t.Error("investigation started without CSRF", r.Code)
	}

	const secret = "PRODUCT-CONTEXT-NOT-IN-PLAINTEXT"
	if got := put(func(body map[string]any) {
		body["product"] = secret
		body["instructions"] = "INSTRUCTIONS-NOT-IN-PLAINTEXT"
	}); got != 200 {
		t.Fatal(got)
	}
	var stored []byte
	var limit int
	if err := db.QueryRow(ctx, `SELECT r.investigation_settings,w.investigation_limit FROM workspace_repositories r JOIN workspaces w ON w.id=r.workspace_id WHERE r.workspace_id=$1 AND r.github_repository_id=99`, ws).Scan(&stored, &limit); err != nil {
		t.Fatal(err)
	}
	if len(stored) == 0 || strings.Contains(string(stored), "PLAINTEXT") || strings.Contains(string(stored), "haiku") || limit != 2 {
		t.Fatal("settings are not encrypted at rest")
	}
	if view := viewOf(t, owner, url); view.Settings.Product != secret || !view.Settings.Enabled {
		t.Fatal("settings did not persist")
	}
	var audit string
	if err := db.QueryRow(ctx, `SELECT string_agg(metadata::text,' ') FROM workspace_audit_events WHERE workspace_id=$1`, ws).Scan(&audit); err != nil || strings.Contains(audit, "PLAINTEXT") {
		t.Fatal("settings text reached the audit log", err)
	}

	// Ciphertext is bound to its repository: copying it elsewhere does not decrypt.
	h.mock.setRepositories(42, ghub.Repository{ID: 99, FullName: "team/service"}, ghub.Repository{ID: 98, FullName: "team/other"})
	if r := owner.request("POST", "/api/workspaces/"+ws+"/repositories", `{"repository_id":98,"installation_id":42}`); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	var untouched bool
	if err := db.QueryRow(ctx, `SELECT investigation_settings IS NULL FROM workspace_repositories WHERE workspace_id=$1 AND github_repository_id=98`, ws).Scan(&untouched); err != nil || !untouched {
		t.Fatal("settings applied to another repository")
	}

	// Disabling stops new runs; a missing credential reports unavailable.
	if got := put(func(body map[string]any) { body["enabled"] = false }); got != 200 {
		t.Fatal(got)
	}
	if r := owner.request("POST", url, ""); r.Code != 409 || responseError(r) != "investigation_disabled" {
		t.Fatal("disabled repository investigated", r.Code)
	}
	if got := put(func(body map[string]any) {}); got != 200 {
		t.Fatal(got)
	}
	for _, name := range []string{"SPRITES_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN"} {
		value := map[string]string{"SPRITES_TOKEN": "fake-sprites", "CLAUDE_CODE_OAUTH_TOKEN": "fake-claude"}[name]
		t.Setenv(name, "")
		if r := owner.request("POST", url, ""); r.Code != 503 || viewOf(t, owner, url).Available {
			t.Fatalf("ran without %s: %d", name, r.Code)
		}
		t.Setenv(name, value)
	}

	// No saved analysis: refuse before spending the budget.
	if _, err := db.Exec(ctx, `DELETE FROM repository_analyses WHERE workspace_id=$1`, ws); err != nil {
		t.Fatal(err)
	}
	if r := owner.request("POST", url, ""); r.Code != 409 || responseError(r) != "analysis_required" {
		t.Fatal("investigated without repository memory", r.Code, r.Body.String())
	}
	if view := viewOf(t, owner, url); view.Used != 0 {
		t.Fatal("a refused request consumed budget")
	}
}

type exaAgent struct {
	t      *testing.T
	failed bool
	calls  int
}

func (a *exaAgent) Execute(ctx context.Context, program []byte, hosts ...string) ([]byte, error) {
	a.calls++
	if a.calls == 1 {
		_, encoded, ok := strings.Cut(string(program), "\nsearch('")
		encoded, _, _ = strings.Cut(encoded, "')")
		data, err := base64.StdEncoding.DecodeString(encoded)
		if !ok || err != nil || string(data) != `{"gateway":"http://sprite.internal/v1/gateway/exa/conn_test","query":"public docs"}` {
			a.t.Fatal("unexpected search inputs")
		}
		if a.failed {
			return nil, errors.New("gateway unavailable")
		}
		return []byte("EXA:" + base64.StdEncoding.EncodeToString([]byte(`[{"title":"Guide","url":"https://example.org/guide","text":"EXTERNAL_CANARY"}]`)) + ":END"), nil
	}
	return (&scriptedAgent{run: func(_ context.Context, prompt string) ([]byte, error) {
		if strings.Contains(prompt, "EXTERNAL_CANARY") == a.failed || strings.Contains(prompt, "conn_test") {
			a.t.Fatal("unexpected Claude context")
		}
		return framed(goodReport), nil
	}}).Execute(ctx, program, hosts...)
}

func TestExaInvestigation(t *testing.T) {
	_, worker, owner, _, url := enabledInvestigation(t, 2)
	body := strings.Replace(settings, "{", `{"exa_gateway":"http://sprite.internal/v1/gateway/exa/conn_test","exa_query":"public docs",`, 1)
	if r := owner.request("PUT", url, body); r.Code != 200 {
		t.Fatal(r.Code)
	}
	for _, failed := range []bool{false, true} {
		if r := owner.request("POST", url, ""); r.Code != 202 {
			t.Fatal(r.Code)
		}
		a := &exaAgent{t: t, failed: failed}
		process(t, worker, a)
		v := viewOf(t, owner, url)
		report := string(v.History[0].Report)
		if a.calls != 2 || v.History[0].Status != "completed" || strings.Contains(report, "EXTERNAL_CANARY") || strings.Contains(report, "example.org/guide") == failed {
			t.Fatal("external references or fallback failed")
		}
	}
}
