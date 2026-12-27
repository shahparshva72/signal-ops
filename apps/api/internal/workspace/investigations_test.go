package workspace_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	ghub "github.com/shahparshva72/signal-ops/apps/api/internal/integrations/github"
	"github.com/shahparshva72/signal-ops/apps/api/internal/workspace"
)

const settings = `{"enabled":true,"model":"haiku","timeout":180,"daily":2,"context_kib":16,"instructions":"Focus on checkout","product":"Sales"}`

type testAgent struct {
	t     *testing.T
	calls int
}

func (a *testAgent) Execute(_ context.Context, program []byte, hosts ...string) ([]byte, error) {
	a.calls++
	_, encoded, ok := strings.Cut(string(program), "\ndiagnose('")
	encoded, _, _ = strings.Cut(encoded, "')")
	b, err := base64.StdEncoding.DecodeString(encoded)
	var input struct{ Prompt, Model, Token string }
	if !ok || err != nil || json.Unmarshal(b, &input) != nil || input.Token != "fake-claude" || input.Model != "haiku" || len(input.Prompt) > 16384 {
		a.t.Fatal("invalid agent invocation")
	}
	for _, s := range []string{"main.go", "checkout timeout", "nearby order failure", "Focus on checkout", "Sales", "Parcel tracker"} {
		if !strings.Contains(input.Prompt, s) {
			a.t.Fatalf("missing %q", s)
		}
	}
	if strings.Contains(input.Prompt, "CANARY") || strings.Contains(string(b), "fake-sprites") {
		a.t.Fatal("unexpected sensitive data")
	}
	if a.calls == 1 {
		return []byte("malformed CANARY"), nil
	}
	report := `{"evidence":["checkout timeout"],"hypothesis":"timeout","confidence":"low","steps":[],"fix":"unknown","references":[{"path":"main.go","line":1}]}`
	return []byte("DIAGNOSIS:" + base64.StdEncoding.EncodeToString([]byte(report)) + ":END"), nil
}

func setupInvestigation(t *testing.T) (*testHarness, *workspace.Handler, *sessionClient, string, string) {
	t.Helper()
	archive := tarball(t, map[string]string{"main.go": "package main\nfunc checkout() {}", "secrets.go": "CANARY", ".private/token.go": "CANARY", "vendor/code.go": "CANARY"})
	h, worker := analysisHarness(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, strings.Repeat("a", 40)) {
			w.WriteHeader(404)
			return
		}
		_, _ = w.Write(archive)
	})
	owner := h.login("owner")
	team := createWorkspace(t, owner, "Investigations")
	h.mock.setRepositories(42, ghub.Repository{ID: 99, FullName: "team/service"})
	root := "/api/workspaces/" + team.ID
	if r := owner.request("POST", root+"/repositories", `{"repository_id":99,"installation_id":42}`); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	id, err := worker.SeedTestIncident(context.Background(), team.ID)
	if err != nil {
		t.Fatal(err)
	}
	return h, worker, owner, team.ID, root + "/signals/" + id + "/investigations"
}

func TestInvestigationLifecycle(t *testing.T) {
	t.Setenv("SPRITES_TOKEN", "fake-sprites")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "")
	h, worker, owner, ws, url := setupInvestigation(t)
	member := h.login("member")
	for _, method := range []string{"GET", "PUT", "POST"} {
		if r := member.request(method, url, settings); r.Code != 404 {
			t.Fatal("other workspace visible")
		}
	}
	addMember(t, owner, ws, "member", "member", 201)
	for _, method := range []string{"GET", "PUT", "POST"} {
		if r := member.request(method, url, settings); r.Code != 403 {
			t.Fatal("member access")
		}
	}
	check := func(method, body string, status int, contains string) {
		t.Helper()
		r := owner.request(method, url, body)
		if r.Code != status || !strings.Contains(r.Body.String(), contains) || strings.Contains(r.Body.String(), "CANARY") {
			t.Fatalf("%s %d %s", method, r.Code, r.Body.String())
		}
	}
	check("POST", "", 503, "analysis_disabled")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "fake-claude")
	check("GET", "", 200, `"enabled":false`)
	check("POST", "", 409, "investigation_disabled")
	for _, v := range [][2]string{{"haiku", "arbitrary"}, {"180", "999"}, {"16", "1"}, {`"daily":2`, `"daily":0`}} {
		check("PUT", strings.Replace(settings, v[0], v[1], 1), 400, "invalid_investigation_settings")
	}
	check("PUT", settings, 200, "id")
	codes := concurrentRequests(4, func(_ int) (int, string) {
		r := owner.request("POST", url, "")
		return r.Code, r.Body.String()
	})
	for _, code := range codes {
		if code != 202 {
			t.Fatal(codes)
		}
	}
	check("GET", "", 200, `"used":1`)
	admin := h.login("admin")
	addMember(t, owner, ws, "admin", "admin", 201)
	if r := admin.request("POST", url, ""); r.Code != 409 || responseError(r) != "investigation_busy" {
		t.Fatal("active job not protected", r.Code)
	}
	agent := &testAgent{t: t}
	run := func() {
		t.Helper()
		if err := worker.ProcessTestInvestigation(context.Background(), agent); err != nil {
			t.Fatal(err)
		}
	}
	run()
	check("GET", "", 200, "invalid_report")
	check("POST", "", 202, "id")
	run()
	check("GET", "", 200, "main.go")
	if r := admin.request("GET", url, ""); r.Code != 200 || !strings.Contains(r.Body.String(), `"history":[]`) || strings.Contains(r.Body.String(), "main.go") {
		t.Fatal("private history visible to another manager", r.Code)
	}
	if r := owner.request("GET", "/api/workspaces/"+ws+"/signals", ""); r.Code != 200 || strings.Contains(r.Body.String(), "main.go") {
		t.Fatal("private report leaked to the feed")
	}
	check("GET", "", 200, strings.Repeat("b", 40))
	check("POST", "", 429, "investigation_budget")
	check("PUT", strings.Replace(settings, `"daily":2`, `"daily":3`, 1), 200, "id")
	check("POST", "", 202, "id")
	check("PUT", strings.Replace(settings, "true", "false", 1), 200, "id")
	run()
	check("GET", "", 200, "settings_changed")
	if agent.calls != 2 {
		t.Fatal("revoked settings reached agent")
	}
	h.mock.setRepositories(42)
	check("GET", "", 403, "")
	check("POST", "", 403, "")
}

func TestLiveSignalInvestigation(t *testing.T) {
	if os.Getenv("SIGNALOPS_LIVE_INVESTIGATION") != "1" || os.Getenv("SPRITES_TOKEN") == "" || os.Getenv("CLAUDE_CODE_OAUTH_TOKEN") == "" {
		t.Skip("requires opt-in and real Sprite and Claude credentials")
	}
	_, worker, owner, _, url := setupInvestigation(t)
	if r := owner.request("PUT", url, settings); r.Code != 200 {
		t.Fatal(r.Code)
	}
	if r := owner.request("POST", url, ""); r.Code != 202 {
		t.Fatal(r.Code)
	}
	if err := worker.ProcessTestInvestigation(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	var result struct {
		History []struct{ Status, Failure string }
	}
	r := owner.request("GET", url, "")
	if json.Unmarshal(r.Body.Bytes(), &result) != nil || len(result.History) != 1 || result.History[0].Status != "completed" {
		t.Fatalf("investigation failed: %+v", result)
	}
}
