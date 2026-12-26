package workspace_test

import (
	"context"
	"fmt"
	"net/http/httptest"
	"testing"

	ghub "github.com/shahparshva72/signal-ops/apps/api/internal/integrations/github"
)

func setupRoles(t *testing.T, h *testHarness) (*sessionClient, *sessionClient, *sessionClient, workspaceSummary) {
	t.Helper()
	owner := h.login("owner")
	member := h.login("member")
	admin := h.login("admin")
	team := createWorkspace(t, owner, "Matrix")
	addMember(t, owner, team.ID, "member", "member", 201)
	addMember(t, owner, team.ID, "admin", "admin", 201)
	return owner, member, admin, team
}

func TestPermissionMatrix(t *testing.T) {
	h := newTestHarness(t)
	owner, member, admin, team := setupRoles(t, h)
	h.login("other")
	h.login("extra")
	h.mock.setRepositories(42, ghub.Repository{ID: 99, FullName: "team/service", Private: true, DefaultBranch: "main"})
	memberID := userIDForGitHub(t, h.tx, 1002)

	clients := map[string]*sessionClient{"member": member, "admin": admin, "owner": owner}
	for _, endpoint := range []string{"", "/members", "/repositories", "/audit-events"} {
		for role, client := range clients {
			if result := client.request("GET", "/api/workspaces/"+team.ID+endpoint, ""); result.Code != 200 {
				t.Errorf("%s GET %s: %d %s", role, endpoint, result.Code, result.Body.String())
			}
		}
	}
	for _, tt := range []struct {
		name       string
		method     string
		path       string
		body       string
		memberWant int
		adminWant  int
		ownerWant  int
	}{
		{"update settings", "PATCH", "", `{"description":"changed"}`, 403, 200, 200},
		{"connect repository", "POST", "/repositories", `{"repository_id":99,"installation_id":42}`, 403, 200, 200},
		{"change role", "PATCH", "/members/" + memberID, `{"role":"member"}`, 403, 403, 200},
		{"transfer validation", "POST", "/transfer-ownership", `{"user_id":"` + userIDForGitHub(t, h.tx, 1001) + `"}`, 403, 403, 400},
	} {
		for role, client := range clients {
			want := tt.memberWant
			if role == "admin" {
				want = tt.adminWant
			} else if role == "owner" {
				want = tt.ownerWant
			}
			// The transfer case changes the owner, so run it last and only once per role in table order.
			result := client.request(tt.method, "/api/workspaces/"+team.ID+tt.path, tt.body)
			if result.Code != want {
				t.Errorf("%s %s %s: got %d want %d (%s)", role, tt.method, tt.name, result.Code, want, result.Body.String())
			}
		}
	}

	for role, client := range clients {
		username := "other"
		if role == "owner" {
			username = "extra"
		}
		result := client.request("POST", "/api/workspaces/"+team.ID+"/members", `{"username":"`+username+`","role":"member"}`)
		want := 403
		if role == "admin" || role == "owner" {
			want = 201
		}
		if result.Code != want {
			t.Errorf("%s add member: got %d want %d (%s)", role, result.Code, want, result.Body.String())
		}
	}
	for role, client := range clients {
		result := client.request("DELETE", "/api/workspaces/"+team.ID, `{"confirm_slug":"wrong"}`)
		want := 400
		if role != "owner" {
			want = 403
		}
		if result.Code != want {
			t.Errorf("%s delete workspace permission: got %d want %d", role, result.Code, want)
		}
	}
}

func TestCrossWorkspaceIsolation(t *testing.T) {
	h := newTestHarness(t)
	owner := h.login("owner")
	member := h.login("member")
	workspaceA := createWorkspace(t, owner, "Workspace A")
	workspaceB := createWorkspace(t, owner, "Workspace B")
	addMember(t, owner, workspaceA.ID, "member", "member", 201)
	memberID := userIDForGitHub(t, h.tx, 1002)
	h.mock.setRepositories(42, ghub.Repository{ID: 99, FullName: "team/service", Private: true, DefaultBranch: "main"})
	if result := owner.request("POST", "/api/workspaces/"+workspaceA.ID+"/repositories", `{"repository_id":99,"installation_id":42}`); result.Code != 200 {
		t.Fatalf("connect A: %d", result.Code)
	}

	for _, tt := range []struct{ method, path, body string }{
		{"GET", "", ""},
		{"PATCH", "", `{"name":"x"}`},
		{"DELETE", "", `{"confirm_slug":"workspace-b"}`},
		{"GET", "/members", ""},
		{"POST", "/members", `{"username":"other","role":"member"}`},
		{"PATCH", "/members/" + memberID, `{"role":"admin"}`},
		{"DELETE", "/members/" + memberID, ""},
		{"POST", "/transfer-ownership", `{"user_id":"` + memberID + `"}`},
		{"GET", "/repositories", ""},
		{"POST", "/repositories", `{"repository_id":99,"installation_id":42}`},
		{"DELETE", "/repositories/99", ""},
		{"GET", "/audit-events", ""},
	} {
		result := member.request(tt.method, "/api/workspaces/"+workspaceB.ID+tt.path, tt.body)
		if result.Code != 404 || responseError(result) != "workspace_not_found" {
			t.Errorf("member cross-workspace %s %s: %d %s", tt.method, tt.path, result.Code, result.Body.String())
		}
	}
	if result := member.request("PUT", "/api/auth/active-workspace", `{"workspace_id":"`+workspaceB.ID+`"}`); result.Code != 404 {
		t.Fatalf("nonmember active B: %d", result.Code)
	}

	for _, tt := range []struct {
		method, path, body, code string
		status                   int
	}{
		{"PATCH", "/members/" + memberID, `{"role":"admin"}`, "member_not_found", 404},
		{"DELETE", "/members/" + memberID, "", "member_not_found", 404},
		{"DELETE", "/repositories/99", "", "repository_not_found", 404},
	} {
		result := owner.request(tt.method, "/api/workspaces/"+workspaceB.ID+tt.path, tt.body)
		if result.Code != tt.status || responseError(result) != tt.code {
			t.Errorf("owner object-cross %s %s: %d %s", tt.method, tt.path, result.Code, result.Body.String())
		}
	}
	var role string
	if err := h.tx.QueryRow(context.Background(), `SELECT role FROM workspace_members WHERE workspace_id=$1 AND user_id=$2`, workspaceA.ID, memberID).Scan(&role); err != nil || role != "member" {
		t.Fatalf("workspace A member changed through B: %s %v", role, err)
	}
	var repositories int
	if err := h.tx.QueryRow(context.Background(), `SELECT count(*) FROM workspace_repositories WHERE workspace_id=$1 AND github_repository_id=99`, workspaceA.ID).Scan(&repositories); err != nil || repositories != 1 {
		t.Fatalf("workspace A repository changed through B: %d %v", repositories, err)
	}
}

func TestDisabledUserImmediatelyUnauthorized(t *testing.T) {
	h := newTestHarness(t)
	member := h.login("member")
	personal := personalWorkspace(t, member)
	if _, err := h.tx.Exec(context.Background(), `UPDATE users SET status='disabled' WHERE id=$1`, userIDForGitHub(t, h.tx, 1002)); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ method, path, body string }{
		{"GET", "/api/workspaces", ""},
		{"GET", "/api/workspaces/" + personal.ID, ""},
		{"POST", "/api/workspaces", `{"name":"x"}`},
	} {
		if result := member.request(tt.method, tt.path, tt.body); result.Code != 401 {
			t.Fatalf("disabled user %s %s: %d", tt.method, tt.path, result.Code)
		}
	}
}

func TestRateLimiterIsPerClientAddress(t *testing.T) {
	h := newTestHarness(t)
	addr := fmt.Sprintf("10.3.0.%d:1000", h.nextIP.Add(1))
	limited := false
	for i := 0; i < 150; i++ {
		r := httptest.NewRequest("GET", "/api/auth/config", nil)
		r.RemoteAddr = addr
		result := h.serve(r)
		if result.Code == 429 {
			limited = true
			break
		}
		if result.Code != 200 {
			t.Fatalf("request %d: got %d", i, result.Code)
		}
	}
	if !limited {
		t.Fatal("client bucket never exhausted")
	}
	r := httptest.NewRequest("GET", "/api/auth/config", nil)
	r.RemoteAddr = fmt.Sprintf("10.3.1.%d:1000", h.nextIP.Add(1))
	if result := h.serve(r); result.Code != 200 {
		t.Fatalf("new client address rate limited by old address: %d", result.Code)
	}
}
