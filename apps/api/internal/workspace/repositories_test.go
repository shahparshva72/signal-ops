package workspace_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	ghub "github.com/shahparshva72/signal-ops/apps/api/internal/integrations/github"
)

func TestRepositoryConnectListAndDisconnect(t *testing.T) {
	h := newTestHarness(t)
	owner := h.login("owner")
	member := h.login("member")
	team := createWorkspace(t, owner, "Repositories")
	addMember(t, owner, team.ID, "member", "member", 201)
	h.mock.setRepositories(42,
		ghub.Repository{ID: 99, FullName: "team/service", Private: true, DefaultBranch: "main"},
		ghub.Repository{ID: 100, FullName: "team/other", Private: false, DefaultBranch: "trunk"},
	)
	h.mock.setRepositories(43, ghub.Repository{ID: 88, FullName: "team/second", Private: false, DefaultBranch: "main"})

	result := member.request("POST", "/api/workspaces/"+team.ID+"/repositories", `{"repository_id":99,"installation_id":42}`)
	if result.Code != 403 || responseError(result) != "insufficient_role" {
		t.Fatalf("member connect: %d %s", result.Code, result.Body.String())
	}
	result = owner.request("POST", "/api/workspaces/"+team.ID+"/repositories", `{"repository_id":99,"installation_id":42,"full_name":"forged/repo","private":false,"default_branch":"evil"}`)
	if result.Code != 400 || responseError(result) != "invalid_request" {
		t.Fatalf("forged metadata accepted: %d %s", result.Code, result.Body.String())
	}
	result = owner.request("POST", "/api/workspaces/"+team.ID+"/repositories", `{"repository_id":999,"installation_id":42}`)
	if result.Code != 403 || responseError(result) != "repository_not_accessible" {
		t.Fatalf("inaccessible repository: %d %s", result.Code, result.Body.String())
	}
	result = owner.request("POST", "/api/workspaces/"+team.ID+"/repositories", `{"repository_id":99,"installation_id":42}`)
	if result.Code != 200 {
		t.Fatalf("connect: %d %s", result.Code, result.Body.String())
	}
	if !strings.Contains(result.Body.String(), `"full_name":"team/service"`) || !strings.Contains(result.Body.String(), `"private":true`) || !strings.Contains(result.Body.String(), `"default_branch":"main"`) || !strings.Contains(result.Body.String(), `"status":"active"`) {
		t.Fatalf("stored client or wrong metadata: %s", result.Body.String())
	}
	if strings.Contains(result.Body.String(), "token-owner") {
		t.Fatal("repository response leaks token")
	}
	result = owner.request("POST", "/api/workspaces/"+team.ID+"/repositories", `{"repository_id":88,"installation_id":43}`)
	if result.Code != 200 || !strings.Contains(result.Body.String(), `"installation_id":43`) {
		t.Fatalf("second installation: %d %s", result.Code, result.Body.String())
	}
	result = owner.request("GET", "/api/workspaces/"+team.ID+"/repositories", "")
	if result.Code != 200 {
		t.Fatalf("list repositories: %d", result.Code)
	}
	var list struct {
		Repositories []struct {
			ID             int64   `json:"id"`
			InstallationID int64   `json:"installation_id"`
			FullName       string  `json:"full_name"`
			DefaultBranch  *string `json:"default_branch"`
			Status         string  `json:"status"`
		} `json:"repositories"`
	}
	if err := json.Unmarshal(result.Body.Bytes(), &list); err != nil || len(list.Repositories) != 2 {
		t.Fatalf("bad repository list: %s", result.Body.String())
	}
	if list.Repositories[0].FullName != "team/second" || list.Repositories[1].FullName != "team/service" {
		t.Fatalf("repositories not ordered case-insensitively by full name: %s", result.Body.String())
	}

	if _, err := h.tx.Exec(context.Background(), `UPDATE workspace_repositories SET status='disconnected' WHERE workspace_id=$1 AND github_repository_id=99`, team.ID); err != nil {
		t.Fatal(err)
	}
	result = owner.request("GET", "/api/workspaces/"+team.ID, "")
	if result.Code != 200 || !strings.Contains(result.Body.String(), `"repository_count":1`) {
		t.Fatalf("inactive repository counted: %d %s", result.Code, result.Body.String())
	}
	if _, err := h.tx.Exec(context.Background(), `UPDATE workspace_repositories SET status='active' WHERE workspace_id=$1 AND github_repository_id=99`, team.ID); err != nil {
		t.Fatal(err)
	}

	h.mock.setStatus(50, 401)
	result = owner.request("POST", "/api/workspaces/"+team.ID+"/repositories", `{"repository_id":1,"installation_id":50}`)
	if result.Code != 409 || responseError(result) != "github_reauthorization_required" {
		t.Fatalf("github 401: %d %s", result.Code, result.Body.String())
	}
	h.mock.setStatus(51, 500)
	result = owner.request("POST", "/api/workspaces/"+team.ID+"/repositories", `{"repository_id":1,"installation_id":51}`)
	if result.Code != 502 || responseError(result) != "github_unavailable" {
		t.Fatalf("github 500: %d %s", result.Code, result.Body.String())
	}

	result = member.request("DELETE", "/api/workspaces/"+team.ID+"/repositories/99", "")
	if result.Code != 403 {
		t.Fatalf("member disconnect: %d", result.Code)
	}
	result = owner.request("DELETE", "/api/workspaces/"+team.ID+"/repositories/not-a-number", "")
	if result.Code != 404 || responseError(result) != "repository_not_found" {
		t.Fatalf("malformed repository id: %d %s", result.Code, result.Body.String())
	}
	result = owner.request("DELETE", "/api/workspaces/"+team.ID+"/repositories/99", "")
	if result.Code != 204 {
		t.Fatalf("disconnect: %d %s", result.Code, result.Body.String())
	}
	result = owner.request("DELETE", "/api/workspaces/"+team.ID+"/repositories/99", "")
	if result.Code != 404 || responseError(result) != "repository_not_found" {
		t.Fatalf("repeat disconnect: %d %s", result.Code, result.Body.String())
	}
}

func TestRepositoryGitHubCredentialFailures(t *testing.T) {
	h := newTestHarness(t)
	owner := h.login("owner")
	team := personalWorkspace(t, owner)
	h.mock.setRepositories(42, ghub.Repository{ID: 99, FullName: "team/service"})

	h.mock.setRefreshStatus(500)
	result := owner.request("POST", "/api/workspaces/"+team.ID+"/repositories", `{"repository_id":99,"installation_id":42}`)
	if result.Code != 502 || responseError(result) != "github_unavailable" {
		t.Fatalf("token endpoint 500: %d %s", result.Code, result.Body.String())
	}
	h.mock.setRefreshStatus(0)

	ownerID := userIDForGitHub(t, h.tx, 1001)
	if _, err := h.tx.Exec(context.Background(), `DELETE FROM github_credentials WHERE user_id=$1`, ownerID); err != nil {
		t.Fatal(err)
	}
	result = owner.request("POST", "/api/workspaces/"+team.ID+"/members", `{"username":"member","role":"member"}`)
	if result.Code != 409 || responseError(result) != "github_reauthorization_required" {
		t.Fatalf("member add without credentials: %d %s", result.Code, result.Body.String())
	}
	result = owner.request("POST", "/api/workspaces/"+team.ID+"/repositories", `{"repository_id":99,"installation_id":42}`)
	if result.Code != 409 || responseError(result) != "github_reauthorization_required" {
		t.Fatalf("connect without credentials: %d %s", result.Code, result.Body.String())
	}
}

func TestRepositoryReconnectRevalidatesAndReactivates(t *testing.T) {
	h := newTestHarness(t)
	owner := h.login("owner")
	team := personalWorkspace(t, owner)
	h.mock.setRepositories(42, ghub.Repository{ID: 99, FullName: "team/service", Private: true, DefaultBranch: "main"})
	result := owner.request("POST", "/api/workspaces/"+team.ID+"/repositories", `{"repository_id":99,"installation_id":42}`)
	if result.Code != 200 {
		t.Fatalf("connect: %d %s", result.Code, result.Body.String())
	}
	if _, err := h.tx.Exec(context.Background(), `UPDATE workspace_repositories SET status='disconnected' WHERE workspace_id=$1`, team.ID); err != nil {
		t.Fatal(err)
	}
	result = owner.request("POST", "/api/workspaces/"+team.ID+"/repositories", `{"repository_id":99,"installation_id":42}`)
	if result.Code != 200 || !strings.Contains(result.Body.String(), `"status":"active"`) {
		t.Fatalf("reconnect: %d %s", result.Code, result.Body.String())
	}
}

func TestAuditFilteringAndPagination(t *testing.T) {
	h := newTestHarness(t)
	owner := h.login("owner")
	member := h.login("member")
	team := createWorkspace(t, owner, "Audit")
	addMember(t, owner, team.ID, "member", "member", 201)
	for i := 0; i < 25; i++ {
		eventType := "member_added"
		if i%2 == 0 {
			eventType = "repository_updated"
		}
		if _, err := h.tx.Exec(context.Background(), `INSERT INTO workspace_audit_events (workspace_id,event_type,metadata) VALUES ($1,$2,'{}')`, team.ID, eventType); err != nil {
			t.Fatal(err)
		}
	}
	adminResult := owner.request("GET", "/api/workspaces/"+team.ID+"/audit-events?limit=10", "")
	if adminResult.Code != 200 {
		t.Fatalf("admin audit: %d", adminResult.Code)
	}
	var page struct {
		Events []struct {
			ID        int64  `json:"id"`
			EventType string `json:"event_type"`
			Actor     any    `json:"actor"`
		} `json:"events"`
		Next *string `json:"next_cursor"`
	}
	if err := json.Unmarshal(adminResult.Body.Bytes(), &page); err != nil || len(page.Events) != 10 || page.Next == nil {
		t.Fatalf("bad audit first page: %s", adminResult.Body.String())
	}
	for i := 1; i < len(page.Events); i++ {
		if page.Events[i-1].ID <= page.Events[i].ID {
			t.Fatal("audit events are not id descending")
		}
	}
	memberResult := member.request("GET", "/api/workspaces/"+team.ID+"/audit-events?limit=100", "")
	if memberResult.Code != 200 {
		t.Fatalf("member audit: %d", memberResult.Code)
	}
	var memberPage struct {
		Events []struct {
			EventType string `json:"event_type"`
		} `json:"events"`
	}
	if err := json.Unmarshal(memberResult.Body.Bytes(), &memberPage); err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{"workspace_created": true, "workspace_updated": true, "repository_connected": true, "repository_disconnected": true, "repository_access_revoked": true, "repository_updated": true}
	for _, event := range memberPage.Events {
		if !allowed[event.EventType] {
			t.Fatalf("member saw filtered event %s", event.EventType)
		}
	}
	second := owner.request("GET", "/api/workspaces/"+team.ID+"/audit-events?limit=10&cursor="+*page.Next, "")
	if second.Code != 200 {
		t.Fatalf("second audit page: %d %s", second.Code, second.Body.String())
	}
	for _, query := range []string{"limit=0", "limit=101", "cursor=bad"} {
		result := owner.request("GET", "/api/workspaces/"+team.ID+"/audit-events?"+query, "")
		if result.Code != 400 || responseError(result) != "invalid_pagination" {
			t.Fatalf("%s: %d %s", query, result.Code, result.Body.String())
		}
	}
}
