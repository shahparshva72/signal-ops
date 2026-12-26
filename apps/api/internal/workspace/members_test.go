package workspace_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func addMember(t *testing.T, client *sessionClient, workspaceID, username, role string, want int) *json.RawMessage {
	t.Helper()
	body := `{"username":` + strconvQuote(username) + `,"role":` + strconvQuote(role) + `}`
	result := client.request("POST", "/api/workspaces/"+workspaceID+"/members", body)
	if result.Code != want {
		t.Fatalf("add %s as %s: %d %s", username, role, result.Code, result.Body.String())
	}
	if result.Code >= 300 {
		return nil
	}
	raw := json.RawMessage(result.Body.Bytes())
	return &raw
}

func TestMemberLifecycleResolutionAndValidation(t *testing.T) {
	h := newTestHarness(t)
	owner := h.login("owner")
	member := h.login("member")
	admin := h.login("admin")
	other := h.login("other")
	h.login("renamed")
	h.login("extra")
	team := createWorkspace(t, owner, "Members")
	memberID := userIDForGitHub(t, h.tx, 1002)
	otherID := userIDForGitHub(t, h.tx, 1004)

	for _, tt := range []struct {
		name, username, role, code string
		status                     int
	}{
		{"bad username", "bad user!", "member", "invalid_username", 400},
		{"owner role", "member", "owner", "invalid_role", 400},
		{"bad role", "member", "superuser", "invalid_role", 400},
		{"not on github", "not-on-github", "member", "user_not_found", 404},
		{"unregistered", "ghost", "member", "user_not_found", 404},
	} {
		t.Run(tt.name, func(t *testing.T) {
			result := owner.request("POST", "/api/workspaces/"+team.ID+"/members", `{"username":`+strconvQuote(tt.username)+`,"role":`+strconvQuote(tt.role)+`}`)
			if result.Code != tt.status || responseError(result) != tt.code {
				t.Fatalf("got %d %s want %d %s", result.Code, result.Body.String(), tt.status, tt.code)
			}
		})
	}

	added := addMember(t, owner, team.ID, "member", "member", 201)
	if !strings.Contains(string(*added), `"user_id":"`+memberID+`"`) || !strings.Contains(string(*added), `"role":"member"`) {
		t.Fatalf("bad member response %s", string(*added))
	}
	result := owner.request("POST", "/api/workspaces/"+team.ID+"/members", `{"username":"member","role":"member"}`)
	if result.Code != 409 || responseError(result) != "already_member" {
		t.Fatalf("duplicate: %d %s", result.Code, result.Body.String())
	}

	h.mock.renameLogin("old-name", "new-name")
	addMember(t, owner, team.ID, "new-name", "member", 201)

	if _, err := h.tx.Exec(context.Background(), `UPDATE users SET status='disabled' WHERE id=$1`, userIDForGitHub(t, h.tx, 1007)); err != nil {
		t.Fatal(err)
	}
	result = owner.request("POST", "/api/workspaces/"+team.ID+"/members", `{"username":"extra","role":"member"}`)
	if result.Code != 404 || responseError(result) != "user_not_found" {
		t.Fatalf("disabled user: %d %s", result.Code, result.Body.String())
	}

	addMember(t, owner, team.ID, "admin", "admin", 201)
	result = admin.request("POST", "/api/workspaces/"+team.ID+"/members", `{"username":"other","role":"admin"}`)
	if result.Code != 403 || responseError(result) != "insufficient_role" {
		t.Fatalf("admin added admin: %d %s", result.Code, result.Body.String())
	}
	addMember(t, admin, team.ID, "other", "member", 201)

	result = member.request("PATCH", "/api/workspaces/"+team.ID+"/members/"+otherID, `{"role":"admin"}`)
	if result.Code != 403 {
		t.Fatalf("member changed role: %d", result.Code)
	}
	result = owner.request("PATCH", "/api/workspaces/"+team.ID+"/members/"+memberID, `{"role":"admin"}`)
	if result.Code != 200 || !strings.Contains(result.Body.String(), `"role":"admin"`) {
		t.Fatalf("promote member: %d %s", result.Code, result.Body.String())
	}
	result = owner.request("PATCH", "/api/workspaces/"+team.ID+"/members/"+memberID, `{"role":"member"}`)
	if result.Code != 200 || !strings.Contains(result.Body.String(), `"role":"member"`) {
		t.Fatalf("demote member: %d %s", result.Code, result.Body.String())
	}
	ownerID := userIDForGitHub(t, h.tx, 1001)
	result = admin.request("DELETE", "/api/workspaces/"+team.ID+"/members/"+ownerID, "")
	if result.Code != 403 || responseError(result) != "insufficient_role" {
		t.Fatalf("admin removed owner: %d %s", result.Code, result.Body.String())
	}
	result = member.request("DELETE", "/api/workspaces/"+team.ID+"/members/"+otherID, "")
	if result.Code != 403 || responseError(result) != "insufficient_role" {
		t.Fatalf("plain member removed somebody: %d %s", result.Code, result.Body.String())
	}
	result = owner.request("PATCH", "/api/workspaces/"+team.ID+"/members/"+ownerID, `{"role":"member"}`)
	if result.Code != 409 || responseError(result) != "last_owner" {
		t.Fatalf("owner demote: %d %s", result.Code, result.Body.String())
	}
	result = owner.request("PATCH", "/api/workspaces/"+team.ID+"/members/12345678-1234-1234-1234-123456789012", `{"role":"member"}`)
	if result.Code != 404 || responseError(result) != "member_not_found" {
		t.Fatalf("missing target: %d %s", result.Code, result.Body.String())
	}

	renamedID := userIDForGitHub(t, h.tx, 1005)
	result = owner.request("PATCH", "/api/workspaces/"+team.ID+"/members/"+renamedID, `{"role":"admin"}`)
	if result.Code != 200 {
		t.Fatalf("promote renamed admin: %d %s", result.Code, result.Body.String())
	}
	result = admin.request("DELETE", "/api/workspaces/"+team.ID+"/members/"+renamedID, "")
	if result.Code != 403 || responseError(result) != "insufficient_role" {
		t.Fatalf("admin removed admin: %d %s", result.Code, result.Body.String())
	}
	result = owner.request("DELETE", "/api/workspaces/"+team.ID+"/members/"+renamedID, "")
	if result.Code != 204 {
		t.Fatalf("owner remove admin: %d %s", result.Code, result.Body.String())
	}
	result = admin.request("DELETE", "/api/workspaces/"+team.ID+"/members/"+userIDForGitHub(t, h.tx, 1003), "")
	if result.Code != 204 {
		t.Fatalf("admin self leave: %d %s", result.Code, result.Body.String())
	}
	result = owner.request("DELETE", "/api/workspaces/"+team.ID+"/members/"+otherID, "")
	if result.Code != 204 {
		t.Fatalf("owner remove member: %d %s", result.Code, result.Body.String())
	}
	if result := other.request("GET", "/api/workspaces/"+team.ID, ""); result.Code != 404 {
		t.Fatalf("revoked member retained access: %d", result.Code)
	}
}

func TestOwnershipTransferLeaveAndActiveFallback(t *testing.T) {
	h := newTestHarness(t)
	owner := h.login("owner")
	member := h.login("member")
	team := createWorkspace(t, owner, "Transfer")
	memberID := userIDForGitHub(t, h.tx, 1002)
	ownerID := userIDForGitHub(t, h.tx, 1001)
	addMember(t, owner, team.ID, "member", "member", 201)

	result := owner.request("POST", "/api/workspaces/"+team.ID+"/transfer-ownership", `{"user_id":"`+ownerID+`"}`)
	if result.Code != 400 || responseError(result) != "invalid_request" {
		t.Fatalf("self transfer: %d %s", result.Code, result.Body.String())
	}
	result = owner.request("POST", "/api/workspaces/"+team.ID+"/transfer-ownership", `{"user_id":"12345678-1234-1234-1234-123456789012"}`)
	if result.Code != 400 || responseError(result) != "invalid_request" {
		t.Fatalf("missing transfer target: %d %s", result.Code, result.Body.String())
	}
	result = owner.request("POST", "/api/workspaces/"+team.ID+"/transfer-ownership", `{"user_id":"`+memberID+`"}`)
	if result.Code != 204 {
		t.Fatalf("transfer: %d %s", result.Code, result.Body.String())
	}
	var roles []string
	rows, err := h.tx.Query(context.Background(), `SELECT role FROM workspace_members WHERE workspace_id=$1 ORDER BY user_id`, team.ID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var role string
		_ = rows.Scan(&role)
		roles = append(roles, role)
	}
	rows.Close()
	var ownerCount int
	if err := h.tx.QueryRow(context.Background(), `SELECT count(*) FROM workspace_members WHERE workspace_id=$1 AND role='owner'`, team.ID).Scan(&ownerCount); err != nil || ownerCount != 1 {
		t.Fatalf("owner count %d: %v", ownerCount, err)
	}
	result = owner.request("DELETE", "/api/workspaces/"+team.ID+"/members/"+ownerID, "")
	if result.Code != 204 {
		t.Fatalf("demoted owner leave: %d %s", result.Code, result.Body.String())
	}
	if result := owner.request("GET", "/api/workspaces/"+team.ID, ""); result.Code != 404 {
		t.Fatalf("former member retained access: %d", result.Code)
	}

	result = member.request("DELETE", "/api/workspaces/"+team.ID+"/members/"+memberID, "")
	if result.Code != 409 || responseError(result) != "last_owner" {
		t.Fatalf("last owner leave: %d %s", result.Code, result.Body.String())
	}

	other := h.login("other")
	otherID := userIDForGitHub(t, h.tx, 1004)
	addMember(t, member, team.ID, "other", "member", 201)
	personal := personalWorkspace(t, other)
	if result := other.request("PUT", "/api/auth/active-workspace", `{"workspace_id":"`+team.ID+`"}`); result.Code != 204 {
		t.Fatalf("set active before revoke: %d", result.Code)
	}
	if result := member.request("DELETE", "/api/workspaces/"+team.ID+"/members/"+otherID, ""); result.Code != 204 {
		t.Fatalf("remove other: %d %s", result.Code, result.Body.String())
	}
	_, active := listWorkspaces(t, other)
	if active == nil || *active != personal.ID {
		t.Fatalf("active preference did not fall back to personal workspace: %v want %s", active, personal.ID)
	}
}

func TestMemberPagination(t *testing.T) {
	h := newTestHarness(t)
	owner := h.login("owner")
	team := createWorkspace(t, owner, "Pagination")
	ctx := context.Background()
	for i := 0; i < 55; i++ {
		var userID string
		if err := txInsertPagingUser(ctx, h, i, &userID); err != nil {
			t.Fatal(err)
		}
	}
	first := owner.request("GET", "/api/workspaces/"+team.ID+"/members?limit=20", "")
	if first.Code != 200 {
		t.Fatalf("first page: %d %s", first.Code, first.Body.String())
	}
	var page struct {
		Members []struct {
			UserID string `json:"user_id"`
		} `json:"members"`
		Next *string `json:"next_cursor"`
	}
	if err := json.Unmarshal(first.Body.Bytes(), &page); err != nil || len(page.Members) != 20 || page.Next == nil {
		t.Fatalf("bad first page: %s", first.Body.String())
	}
	seen := map[string]bool{}
	for _, member := range page.Members {
		seen[member.UserID] = true
	}
	second := owner.request("GET", "/api/workspaces/"+team.ID+"/members?limit=20&cursor="+*page.Next, "")
	if err := json.Unmarshal(second.Body.Bytes(), &page); err != nil || len(page.Members) != 20 {
		t.Fatalf("bad second page: %s", second.Body.String())
	}
	for _, member := range page.Members {
		if seen[member.UserID] {
			t.Fatal("keyset page overlaps")
		}
		seen[member.UserID] = true
	}
	for _, query := range []string{"limit=0", "limit=101", "limit=abc", "cursor=bad"} {
		result := owner.request("GET", "/api/workspaces/"+team.ID+"/members?"+query, "")
		if result.Code != 400 || responseError(result) != "invalid_pagination" {
			t.Fatalf("%s: %d %s", query, result.Code, result.Body.String())
		}
	}
}

func txInsertPagingUser(ctx context.Context, h *testHarness, i int, userID *string) error {
	if err := h.tx.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ($1) RETURNING id::text`, fmt.Sprintf("Paging %02d", i)).Scan(userID); err != nil {
		return err
	}
	if _, err := h.tx.Exec(ctx, `INSERT INTO auth_identities (user_id,provider,provider_subject,provider_login) VALUES ($1,'github',$2,$3)`, *userID, 2000+i, fmt.Sprintf("paging-%02d", i)); err != nil {
		return err
	}
	var workspaceID string
	if err := h.tx.QueryRow(ctx, `SELECT id::text FROM workspaces WHERE slug='pagination'`).Scan(&workspaceID); err != nil {
		return err
	}
	_, err := h.tx.Exec(ctx, `INSERT INTO workspace_members (workspace_id,user_id,role,joined_at) VALUES ($1,$2,'member',now()+make_interval(secs => $3))`, workspaceID, *userID, i)
	return err
}
