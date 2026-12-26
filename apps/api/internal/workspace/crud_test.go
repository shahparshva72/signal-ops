package workspace_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestWorkspaceCRUDValidationActiveAndDelete(t *testing.T) {
	h := newTestHarness(t)
	owner := h.login("owner")
	created := createWorkspace(t, owner, "Team Space")
	if created.Slug != "team-space" || created.Role != "owner" {
		t.Fatalf("bad creation: %#v", created)
	}
	_, active := listWorkspaces(t, owner)
	if active == nil || *active != created.ID {
		t.Fatalf("created workspace not active: %v", active)
	}
	result := owner.request("GET", "/api/workspaces/"+created.ID, "")
	if result.Code != 200 {
		t.Fatalf("detail: %d %s", result.Code, result.Body.String())
	}
	var detail struct {
		Slug            string `json:"slug"`
		MemberCount     int    `json:"member_count"`
		RepositoryCount int    `json:"repository_count"`
		Owner           struct {
			Login string `json:"login"`
		} `json:"owner"`
		Role string `json:"role"`
	}
	if err := json.Unmarshal(result.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Slug != "team-space" || detail.MemberCount != 1 || detail.RepositoryCount != 0 || detail.Owner.Login != "owner" || detail.Role != "owner" {
		t.Fatalf("bad detail: %s", result.Body.String())
	}
	result = owner.request("PATCH", "/api/workspaces/"+created.ID, `{"name":"Renamed Space","description":"line one\nline two"}`)
	if result.Code != 200 {
		t.Fatalf("patch: %d %s", result.Code, result.Body.String())
	}
	if !strings.Contains(result.Body.String(), `"name":"Renamed Space"`) || !strings.Contains(result.Body.String(), `"slug":"team-space"`) {
		t.Fatalf("patch did not preserve slug/update name: %s", result.Body.String())
	}
	for _, tt := range []struct {
		name, body, code string
	}{
		{"empty patch", `{}`, "invalid_request"},
		{"empty name", `{"name":"   "}`, "invalid_name"},
		{"long name", `{"name":"` + strings.Repeat("a", 81) + `"}`, "invalid_name"},
		{"control name", `{"name":"bad\u0001name"}`, "invalid_name"},
		{"long description", `{"description":"` + strings.Repeat("a", 501) + `"}`, "invalid_description"},
		{"control description", `{"description":"bad\u0001description"}`, "invalid_description"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			result := owner.request("PATCH", "/api/workspaces/"+created.ID, tt.body)
			if result.Code != 400 || responseError(result) != tt.code {
				t.Fatalf("got %d %s want %s", result.Code, result.Body.String(), tt.code)
			}
		})
	}
	second := createWorkspace(t, owner, "Second")
	if result := owner.request("PUT", "/api/auth/active-workspace", `{"workspace_id":"`+second.ID+`"}`); result.Code != 204 {
		t.Fatalf("set active: %d %s", result.Code, result.Body.String())
	}
	_, active = listWorkspaces(t, owner)
	if active == nil || *active != second.ID {
		t.Fatalf("static active route did not win mount or preference not saved: %v", active)
	}
	if result := owner.request("PUT", "/api/auth/active-workspace", `{"workspace_id":"12345678-1234-1234-1234-123456789012"}`); result.Code != 404 || responseError(result) != "workspace_not_found" {
		t.Fatalf("nonmember active preference: %d %s", result.Code, result.Body.String())
	}
	if result := owner.request("DELETE", "/api/workspaces/"+created.ID, `{"confirm_slug":"wrong"}`); result.Code != 400 || responseError(result) != "confirmation_mismatch" {
		t.Fatalf("delete confirmation: %d %s", result.Code, result.Body.String())
	}
	if result := owner.request("DELETE", "/api/workspaces/"+created.ID, `{"confirm_slug":"team-space"}`); result.Code != 204 {
		t.Fatalf("delete: %d %s", result.Code, result.Body.String())
	}
	if result := owner.request("GET", "/api/workspaces/"+created.ID, ""); result.Code != 404 {
		t.Fatalf("deleted workspace visible: %d", result.Code)
	}
	var count int
	if err := h.tx.QueryRow(context.Background(), `SELECT count(*) FROM auth_audit_events WHERE event_type='workspace_deleted'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("auth deletion audit missing: %d %v", count, err)
	}
}

func TestSlugCollisionsBeyondTen(t *testing.T) {
	h := newTestHarness(t)
	owner := h.login("owner")
	created := make([]workspaceSummary, 0, 12)
	for i := 0; i < 12; i++ {
		created = append(created, createWorkspace(t, owner, "Collision"))
	}
	slugs := map[string]bool{}
	for _, workspace := range created {
		if slugs[workspace.Slug] || len(workspace.Slug) > 60 {
			t.Fatalf("duplicate/overlong slug %q", workspace.Slug)
		}
		slugs[workspace.Slug] = true
	}
	for _, expected := range []string{"collision", "collision-2", "collision-10"} {
		if !slugs[expected] {
			t.Fatalf("missing %s in %#v", expected, slugs)
		}
	}
}

func TestMissingWorkspaceAndCSRF(t *testing.T) {
	h := newTestHarness(t)
	owner := h.login("owner")
	for _, path := range []string{
		"/api/workspaces/not-a-uuid",
		"/api/workspaces/12345678-1234-1234-1234-123456789012",
		"/api/workspaces/12345678-1234-1234-1234-123456789012/members",
		"/api/workspaces/12345678-1234-1234-1234-123456789012/repositories",
		"/api/workspaces/12345678-1234-1234-1234-123456789012/audit-events",
	} {
		if result := owner.request("GET", path, ""); result.Code != 404 || responseError(result) != "workspace_not_found" {
			t.Fatalf("%s: %d %s", path, result.Code, result.Body.String())
		}
	}
	id := "12345678-1234-1234-1234-123456789012"
	for _, tt := range []struct{ method, path, body string }{
		{"POST", "/api/workspaces", `{"name":"x"}`},
		{"PATCH", "/api/workspaces/" + id, `{"name":"x"}`},
		{"DELETE", "/api/workspaces/" + id, `{"confirm_slug":"x"}`},
		{"POST", "/api/workspaces/" + id + "/members", `{"username":"member"}`},
		{"PATCH", "/api/workspaces/" + id + "/members/" + id, `{"role":"member"}`},
		{"DELETE", "/api/workspaces/" + id + "/members/" + id, ``},
		{"POST", "/api/workspaces/" + id + "/transfer-ownership", `{"user_id":"` + id + `"}`},
		{"POST", "/api/workspaces/" + id + "/repositories", `{"repository_id":1,"installation_id":1}`},
		{"DELETE", "/api/workspaces/" + id + "/repositories/1", ``},
		{"PUT", "/api/auth/active-workspace", `{"workspace_id":"` + id + `"}`},
	} {
		result := owner.requestCSRF(tt.method, tt.path, tt.body, false)
		if result.Code != 403 || responseError(result) != "csrf_failed" {
			t.Fatalf("%s %s without CSRF: %d %s", tt.method, tt.path, result.Code, result.Body.String())
		}
	}
}

func TestCreateValidationAndMalformedJSON(t *testing.T) {
	h := newTestHarness(t)
	owner := h.login("owner")
	for _, tt := range []struct {
		name, body, code string
		want             int
	}{
		{"trailing data", `{"name":"x"} {}`, "invalid_request", 400},
		{"unknown field", `{"name":"x","hack":true}`, "invalid_request", 400},
		{"empty name", `{"name":"  "}`, "invalid_name", 400},
		{"control description", `{"name":"x","description":"bad\u0007"}`, "invalid_description", 400},
	} {
		t.Run(tt.name, func(t *testing.T) {
			result := owner.request("POST", "/api/workspaces", tt.body)
			if result.Code != tt.want || responseError(result) != tt.code {
				t.Fatalf("got %d %s", result.Code, result.Body.String())
			}
		})
	}
}
