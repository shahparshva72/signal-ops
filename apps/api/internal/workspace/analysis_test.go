package workspace_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	ghub "github.com/shahparshva72/signal-ops/apps/api/internal/integrations/github"
)

func TestAnalysisAccessAndDeduplication(t *testing.T) {
	h := newTestHarness(t)
	owner := h.login("owner")
	member := h.login("member")
	team := createWorkspace(t, owner, "Analysis")
	addMember(t, owner, team.ID, "member", "member", 201)
	h.mock.setRepositories(42, ghub.Repository{ID: 99, FullName: "team/service", Private: true})
	root := "/api/workspaces/" + team.ID + "/repositories"
	path := root + "/99/analysis"
	if r := owner.request("POST", root, `{"repository_id":99,"installation_id":42}`); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	t.Setenv("SPRITES_TOKEN", "")
	if r := owner.request("POST", path, ""); r.Code != 503 {
		t.Fatalf("disabled: %d", r.Code)
	}
	t.Setenv("SPRITES_TOKEN", "fake")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "fake")
	if r := member.request("POST", path, ""); r.Code != 403 {
		t.Fatalf("member submitted job: %d", r.Code)
	}
	var id string
	for range 2 {
		r := owner.request("POST", path, "")
		var job map[string]string
		if r.Code != 202 || json.Unmarshal(r.Body.Bytes(), &job) != nil || job["id"] == "" || job["commit_sha"] != strings.Repeat("a", 40) {
			t.Fatal(r.Body.String())
		}
		if id != "" && id != job["id"] {
			t.Fatal("duplicate job")
		}
		id = job["id"]
	}
	if r := member.request("GET", path, ""); r.Code != 200 || !strings.Contains(r.Body.String(), "queued") {
		t.Fatal(r.Body.String())
	}
	h.mock.setRepositories(42)
	if r := owner.request("GET", path, ""); r.Code != 403 {
		t.Fatalf("revoked viewer: %d", r.Code)
	}
	if r := owner.request("DELETE", root+"/99", ""); r.Code != 204 {
		t.Fatalf("disconnect: %d", r.Code)
	}
	var count int
	if err := h.tx.QueryRow(context.Background(), "SELECT count(*) FROM repository_analyses WHERE id=$1", id).Scan(&count); err != nil || count != 0 {
		t.Fatalf("job survived disconnect: %v", err)
	}
}
