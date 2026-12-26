package workspace_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	ghub "github.com/shahparshva72/signal-ops/apps/api/internal/integrations/github"
)

func sendWebhook(t *testing.T, h *testHarness, event string, payload map[string]any, delivery int, badSignature bool) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, []byte(strings.Repeat("w", 32)))
	mac.Write(body)
	signature := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if badSignature {
		signature = "sha256=" + strings.Repeat("0", 64)
	}
	r := httptest.NewRequest("POST", "/api/auth/github/webhook", strings.NewReader(string(body)))
	r.RemoteAddr = "10.9.9.9:1000"
	r.Header.Set("X-Hub-Signature-256", signature)
	r.Header.Set("X-GitHub-Event", event)
	r.Header.Set("X-GitHub-Delivery", fmt.Sprintf("12345678-1234-1234-1234-%012d", delivery))
	return h.serve(r)
}

func connectRepoForWebhook(t *testing.T, owner *sessionClient, workspaceID string, id, installation int64, name string) {
	t.Helper()
	owner.harness.mock.setRepositories(installation, ghub.Repository{ID: id, FullName: name, Private: true, DefaultBranch: "main"})
	result := owner.request("POST", "/api/workspaces/"+workspaceID+"/repositories", fmt.Sprintf(`{"repository_id":%d,"installation_id":%d}`, id, installation))
	if result.Code != 200 {
		t.Fatalf("connect webhook repo: %d %s", result.Code, result.Body.String())
	}
}

func repositoryStatus(t *testing.T, h *testHarness, workspaceID string, id int64) string {
	t.Helper()
	var status string
	if err := h.tx.QueryRow(context.Background(), `SELECT status FROM workspace_repositories WHERE workspace_id=$1 AND github_repository_id=$2`, workspaceID, id).Scan(&status); err != nil {
		t.Fatal(err)
	}
	return status
}

func auditCount(t *testing.T, h *testHarness, workspaceID, eventType string) int {
	t.Helper()
	var count int
	if err := h.tx.QueryRow(context.Background(), `SELECT count(*) FROM workspace_audit_events WHERE workspace_id=$1 AND event_type=$2`, workspaceID, eventType).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestInstallationAndRepositoryRemovalWebhooks(t *testing.T) {
	h := newTestHarness(t)
	owner := h.login("owner")
	team := createWorkspace(t, owner, "Hooks")
	connectRepoForWebhook(t, owner, team.ID, 99, 42, "team/service")

	payload := map[string]any{"action": "removed", "installation": map[string]any{"id": 42}, "repositories_removed": []map[string]any{{"id": 99}}}
	if result := sendWebhook(t, h, "installation_repositories", payload, 1, true); result.Code != 401 {
		t.Fatalf("bad signature: %d", result.Code)
	}
	if result := sendWebhook(t, h, "installation_repositories", payload, 1, false); result.Code != 204 {
		t.Fatalf("removed webhook: %d %s", result.Code, result.Body.String())
	}
	if status := repositoryStatus(t, h, team.ID, 99); status != "disconnected" {
		t.Fatalf("removed status %s", status)
	}
	if count := auditCount(t, h, team.ID, "repository_access_revoked"); count != 1 {
		t.Fatalf("revocation audit count %d", count)
	}
	if result := sendWebhook(t, h, "installation_repositories", payload, 1, false); result.Code != 204 {
		t.Fatalf("duplicate delivery: %d", result.Code)
	}
	if count := auditCount(t, h, team.ID, "repository_access_revoked"); count != 1 {
		t.Fatalf("duplicate delivery wrote audit: %d", count)
	}

	connectRepoForWebhook(t, owner, team.ID, 100, 42, "team/second")
	suspend := map[string]any{"action": "suspend", "installation": map[string]any{"id": 42}}
	if result := sendWebhook(t, h, "installation", suspend, 2, false); result.Code != 204 {
		t.Fatalf("suspend: %d", result.Code)
	}
	if status := repositoryStatus(t, h, team.ID, 100); status != "inaccessible" {
		t.Fatalf("suspend status %s", status)
	}
	if status := repositoryStatus(t, h, team.ID, 99); status != "disconnected" {
		t.Fatalf("disconnected repository downgraded/upgraded by suspend: %s", status)
	}
	unsuspend := map[string]any{"action": "unsuspend", "installation": map[string]any{"id": 42}}
	if result := sendWebhook(t, h, "installation", unsuspend, 3, false); result.Code != 204 {
		t.Fatalf("unsuspend: %d", result.Code)
	}
	if status := repositoryStatus(t, h, team.ID, 100); status != "inaccessible" {
		t.Fatalf("unsuspend failed open: %s", status)
	}
	deleted := map[string]any{"action": "deleted", "installation": map[string]any{"id": 42}}
	if result := sendWebhook(t, h, "installation", deleted, 4, false); result.Code != 204 {
		t.Fatalf("installation deleted: %d", result.Code)
	}
	if status := repositoryStatus(t, h, team.ID, 100); status != "disconnected" {
		t.Fatalf("installation deleted status %s", status)
	}
}

func TestRepositoryMetadataAndDeleteWebhooks(t *testing.T) {
	h := newTestHarness(t)
	owner := h.login("owner")
	team := createWorkspace(t, owner, "Metadata")
	connectRepoForWebhook(t, owner, team.ID, 99, 42, "team/service")
	if _, err := h.tx.Exec(context.Background(), `INSERT INTO selected_repositories (user_id,github_repository_id,github_installation_id,full_name,private) VALUES ($1,99,42,'team/service',true)`, userIDForGitHub(t, h.tx, 1001)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.tx.Exec(context.Background(), `UPDATE workspace_repositories SET status='inaccessible' WHERE workspace_id=$1`, team.ID); err != nil {
		t.Fatal(err)
	}
	rename := map[string]any{"action": "renamed", "repository": map[string]any{"id": 99, "full_name": "team/renamed", "private": false, "default_branch": "develop"}}
	for i := 0; i < 2; i++ {
		if result := sendWebhook(t, h, "repository", rename, 10, false); result.Code != 204 {
			t.Fatalf("rename delivery %d: %d", i, result.Code)
		}
	}
	var fullName, branch, status string
	var private bool
	if err := h.tx.QueryRow(context.Background(), `SELECT full_name,private,default_branch,status FROM workspace_repositories WHERE workspace_id=$1 AND github_repository_id=99`, team.ID).Scan(&fullName, &private, &branch, &status); err != nil {
		t.Fatal(err)
	}
	if fullName != "team/renamed" || private || branch != "develop" || status != "inaccessible" {
		t.Fatalf("metadata update wrong: %s private=%v branch=%s status=%s", fullName, private, branch, status)
	}
	if count := auditCount(t, h, team.ID, "repository_updated"); count != 1 {
		t.Fatalf("duplicate metadata audit count %d", count)
	}
	var actorNull bool
	if err := h.tx.QueryRow(context.Background(), `SELECT actor_id IS NULL FROM workspace_audit_events WHERE workspace_id=$1 AND event_type='repository_updated'`, team.ID).Scan(&actorNull); err != nil || !actorNull {
		t.Fatalf("webhook audit actor not null: %v %v", actorNull, err)
	}
	var legacyName string
	var legacyPrivate bool
	if err := h.tx.QueryRow(context.Background(), `SELECT full_name,private FROM selected_repositories WHERE github_repository_id=99`).Scan(&legacyName, &legacyPrivate); err != nil {
		t.Fatal(err)
	}
	if legacyName != "team/renamed" || legacyPrivate {
		t.Fatalf("legacy metadata not updated: %s %v", legacyName, legacyPrivate)
	}

	transferred := map[string]any{"action": "transferred", "repository": map[string]any{"id": 99, "full_name": "other/service", "private": false, "default_branch": "main"}}
	if result := sendWebhook(t, h, "repository", transferred, 11, false); result.Code != 204 {
		t.Fatalf("transfer webhook: %d", result.Code)
	}
	if status := repositoryStatus(t, h, team.ID, 99); status != "disconnected" {
		t.Fatalf("transferred status %s", status)
	}
	var selected int
	if err := h.tx.QueryRow(context.Background(), `SELECT count(*) FROM selected_repositories WHERE github_repository_id=99`).Scan(&selected); err != nil || selected != 0 {
		t.Fatalf("transferred repository retained legacy selection: %d %v", selected, err)
	}

	connectRepoForWebhook(t, owner, team.ID, 100, 42, "team/deleted")
	deleted := map[string]any{"action": "deleted", "repository": map[string]any{"id": 100, "full_name": "team/deleted", "private": true, "default_branch": "main"}}
	if result := sendWebhook(t, h, "repository", deleted, 12, false); result.Code != 204 {
		t.Fatalf("delete webhook: %d", result.Code)
	}
	if status := repositoryStatus(t, h, team.ID, 100); status != "disconnected" {
		t.Fatalf("deleted status %s", status)
	}
}
