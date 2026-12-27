package workspace_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	ghub "github.com/shahparshva72/signal-ops/apps/api/internal/integrations/github"
)

func TestSignalsLifecycle(t *testing.T) {
	h := newTestHarness(t)
	owner := h.login("owner")
	member := h.login("member")
	team := createWorkspace(t, owner, "Operations")
	root := "/api/workspaces/" + team.ID
	h.mock.setRepositories(42, ghub.Repository{ID: 99, FullName: "team/service"})
	if r := owner.request("POST", root+"/repositories", `{"repository_id":99,"installation_id":42}`); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	const secret = "test-secret-abcdefghijklmnopqrstuvwxyz"
	src := `{"kind":"mcp","project":"ops","repository_id":99,"secret":"` + secret + `"}`
	if r := member.request("GET", root+"/signals", ""); r.Code != 404 {
		t.Fatal("other workspace visible")
	}
	addMember(t, owner, team.ID, "member", "member", 201)
	if r := member.request("POST", root+"/sources", src); r.Code != 403 {
		t.Fatal("member added source")
	}
	if r := owner.requestCSRF("POST", root+"/sources", src, false); r.Code != 403 {
		t.Fatal("missing CSRF accepted")
	}
	r := owner.request("POST", root+"/sources", src)
	var created struct{ ID string }
	if r.Code != 201 || json.Unmarshal(r.Body.Bytes(), &created) != nil || created.ID == "" {
		t.Fatal(r.Code, r.Body.String())
	}
	if r := owner.request("POST", root+"/sources", src); r.Code != 409 {
		t.Fatal("duplicate source accepted")
	}
	t.Setenv("SPRITES_TOKEN", "fake")
	t.Setenv("MCP_PROFILES", `{"demo":{"url":"https://example.org/mcp","tools":["alerts"]}}`)
	custom := `{"kind":"mcp","project":"second","repository_id":99,"connection":{"transport":"https","endpoint":"https://mcp.example.org/service"},"token":"keep-private"}`
	if r := owner.request("POST", root+"/sources", strings.Replace(custom, "mcp.example.org", "127.0.0.1", 1)); r.Code != 400 {
		t.Fatal("invalid server accepted", r.Code)
	}
	t.Setenv("MCP_PROFILES", "")
	if r := owner.request("POST", root+"/sources", custom); r.Code != 403 {
		t.Fatal("unapproved endpoint accepted", r.Code)
	}
	policy := `{"hosts":["mcp.example.org"],"packages":[],"sources":5,"daily":100,"global_daily":1000}`
	t.Setenv("MCP_OPERATOR_GITHUB_ID", "1002")
	if r := owner.request("PUT", root+"/mcp-policy", policy); r.Code != 403 {
		t.Fatal("workspace owner escalated")
	}
	t.Setenv("MCP_OPERATOR_GITHUB_ID", "1001")
	if r := owner.request("PUT", root+"/mcp-policy", policy); r.Code != 200 {
		t.Fatal(r.Code, r.Body.String())
	}
	customResponse := owner.request("POST", root+"/sources", custom)
	var fresh struct{ ID string }
	if customResponse.Code != 201 || json.Unmarshal(customResponse.Body.Bytes(), &fresh) != nil {
		t.Fatal(customResponse.Code, customResponse.Body.String())
	}
	if r := owner.request("GET", root+"/sources/"+fresh.ID+"/mcp", ""); r.Code != 200 || !strings.Contains(r.Body.String(), "queued") || strings.Contains(r.Body.String(), "keep-private") {
		t.Fatal(r.Code)
	}
	t.Setenv("MCP_PROFILES", `{"demo":{"url":"https://example.org/mcp","tools":["alerts"]}}`)
	if r := owner.request("PUT", root+"/mcp-policy", strings.Replace(policy, `"sources":5`, `"sources":2`, 1)); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	if r := owner.request("POST", root+"/sources", strings.Replace(src, "ops", "third", 1)); r.Code != 409 || responseError(r) != "mcp_source_limit" {
		t.Fatal("source limit not enforced", r.Code, r.Body.String())
	}
	managed := root + "/sources/" + created.ID + "/mcp"
	discover := `{"action":"discover","profile":"demo","token":"do-not-return"}`
	if r := member.request("GET", managed, ""); r.Code != 403 {
		t.Fatal("member accessed configuration")
	}
	if r := member.request("POST", managed, discover); r.Code != 403 {
		t.Fatal("member started discovery")
	}
	if r := owner.requestCSRF("POST", managed, discover, false); r.Code != 403 {
		t.Fatal("CSRF missing")
	}
	if r := owner.request("POST", managed, `{"action":"discover","profile":"demo","command":"bad"}`); r.Code != 400 {
		t.Fatal("untrusted command accepted")
	}
	if r := owner.request("POST", managed, discover); r.Code != 200 {
		t.Fatal(r.Code, r.Body.String())
	}
	if r := owner.request("GET", managed, ""); r.Code != 200 || !strings.Contains(r.Body.String(), "queued") || strings.Contains(r.Body.String(), "do-not-return") {
		t.Fatal(r.Code, r.Body.String())
	}
	post := func(id, token string, want int) {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/ingest/"+created.ID, strings.NewReader(`{"title":"timeout","id":"`+id+`","payload":"raw-secret"}`))
		req.Header.Set("Authorization", "Bearer "+token)
		if r := h.serve(req); r.Code != want {
			t.Fatalf("delivery got %d %s", r.Code, r.Body.String())
		}
	}
	post("one", "wrong", 401)
	post("one", secret, 200)
	post("one", secret, 200)
	post("two", secret, 200)
	r = member.request("GET", root+"/signals", "")
	var feed struct {
		Events []struct {
			ID          string
			Occurrences int
		}
	}
	if r.Code != 200 || strings.Contains(r.Body.String(), secret) || strings.Contains(r.Body.String(), "raw-secret") || json.Unmarshal(r.Body.Bytes(), &feed) != nil || len(feed.Events) != 1 || feed.Events[0].Occurrences != 2 {
		t.Fatal(r.Body.String())
	}
	investigate := root + "/signals/" + feed.Events[0].ID + "/investigate"
	if r := member.request("POST", investigate, ""); r.Code != 403 {
		t.Fatal("member investigated")
	}
	if r := owner.request("POST", investigate, ""); r.Code != 409 {
		t.Fatal(r.Body.String())
	}
	_, err := h.tx.Exec(context.Background(), `INSERT INTO repository_analyses(workspace_id,github_repository_id,installation_id,commit_sha,status,memory) VALUES($1,99,42,repeat('a',40),'completed','{"product":"Parcel tracker"}')`, team.ID)
	if err != nil {
		t.Fatal(err)
	}
	if r := owner.request("POST", investigate, ""); r.Code != 200 || !strings.Contains(r.Body.String(), "Parcel tracker") {
		t.Fatal(r.Body.String())
	}
	h.mock.setRepositories(42)
	if r := owner.request("POST", investigate, ""); r.Code != 403 {
		t.Fatal("revoked access accepted")
	}
	if r := owner.request("DELETE", root+"/sources/"+created.ID, ""); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	post("three", secret, 401)
	if r := owner.request("GET", root+"/signals", ""); r.Code != 200 || strings.Contains(r.Body.String(), "timeout") {
		t.Fatal(r.Body.String())
	}
}
