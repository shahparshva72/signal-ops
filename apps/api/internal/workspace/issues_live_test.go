package workspace_test

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// TestLiveLinearIssue creates one real Linear issue through the publish handler.
// It needs SIGNALOPS_LIVE_LINEAR=1 and a dedicated test team in LINEAR_API_KEY
// and LINEAR_TEAM_ID. GitHub and the Sprite stay mocked. Trash the issue afterwards.
func TestLiveLinearIssue(t *testing.T) {
	key, team := os.Getenv("LINEAR_API_KEY"), os.Getenv("LINEAR_TEAM_ID")
	if os.Getenv("SIGNALOPS_LIVE_LINEAR") != "1" || key == "" || team == "" {
		t.Skip("requires SIGNALOPS_LIVE_LINEAR=1, LINEAR_API_KEY and LINEAR_TEAM_ID")
	}
	_, worker, owner, ws, url := enabledInvestigation(t, 10)
	if r := owner.request("POST", url, ""); r.Code != 202 {
		t.Fatal(r.Code)
	}
	process(t, worker, &scriptedAgent{})
	path := "/api/workspaces/" + ws + "/investigations/" + viewOf(t, owner, url).History[0].ID + "/issues"
	run := os.Getenv("SIGNALOPS_LIVE_RUN")
	if run == "" {
		run = fmt.Sprint(time.Now().Unix())
	}
	text := "This is a synthetic SignalOps end-to-end validation issue. No action is required."
	if file := os.Getenv("SIGNALOPS_LIVE_ISSUE_BODY"); file != "" {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		text = string(raw)
	}
	body, _ := json.Marshal(map[string]any{"approved": true, "provider": "linear", "destination": team, "key": key,
		"title": "[SignalOps E2E Test] Expired discount causes checkout failure – " + run, "body": text})
	var first, again struct{ URL string }
	r := owner.request("POST", path, string(body))
	if r.Code != 201 || json.Unmarshal(r.Body.Bytes(), &first) != nil || !strings.HasPrefix(first.URL, "https://linear.app/") {
		t.Fatalf("publish: %d %s", r.Code, responseError(r))
	}
	t.Log("created", first.URL)
	// The same destination again returns the saved link without another create.
	r = owner.request("POST", path, string(body))
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &again) != nil || again.URL != first.URL {
		t.Fatalf("repeat: %d", r.Code)
	}
	// An unknown team is refused by Linear and leaves the destination free.
	wrong, _ := json.Marshal(map[string]any{"approved": true, "provider": "linear", "destination": "11111111-aaaa-4aaa-8aaa-111111111111", "key": key, "title": "[SignalOps E2E Test] refused", "body": text})
	for range 2 {
		if r := owner.request("POST", path, string(wrong)); r.Code != 422 || responseError(r) != "issue_rejected" {
			t.Fatalf("unknown team: %d %s", r.Code, responseError(r))
		}
	}
	var stored int
	if err := worker.TestDatabase().QueryRow(t.Context(), `SELECT (SELECT count(*) FROM workspace_audit_events WHERE position($1 in metadata::text)>0)+(SELECT count(*) FROM issue_publications p WHERE position($1 in to_jsonb(p)::text)>0)`, key).Scan(&stored); err != nil || stored != 0 {
		t.Fatal("the key was stored", err)
	}
}
