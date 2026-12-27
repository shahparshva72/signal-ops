package workspace_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	ghub "github.com/shahparshva72/signal-ops/apps/api/internal/integrations/github"
	"github.com/shahparshva72/signal-ops/apps/api/internal/testdb"
)

func TestConcurrentSentryRetries(t *testing.T) {
	pool := testdb.Pool(t)
	h := harnessForDB(t, pool)
	owner := h.login("owner")
	team := createWorkspace(t, owner, "Alerts")
	root := "/api/workspaces/" + team.ID
	h.mock.setRepositories(42, ghub.Repository{ID: 99, FullName: "team/service"})
	if r := owner.request("POST", root+"/repositories", `{"repository_id":99,"installation_id":42}`); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	if r := owner.request("POST", root+"/sources/sentry/projects", `{"organization":"../","token":"no"}`); r.Code != 400 {
		t.Fatal("invalid organization")
	}
	const secret = "test-secret-abcdefghijklmnopqrstuvwxyz"
	src := `{"kind":"sentry","project":"api","repository_id":99,"secret":"` + secret + `"}`
	r := owner.request("POST", root+"/sources", src)
	var created struct{ ID string }
	if r.Code != 201 || json.Unmarshal(r.Body.Bytes(), &created) != nil || created.ID == "" {
		t.Fatal(r.Code, r.Body.String())
	}
	const body = `{"action":"created","data":{"issue":{"id":"10","title":"timeout","level":"error","project":{"slug":"api"}}}}`
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	sig := hex.EncodeToString(mac.Sum(nil))
	send := func(raw string) (int, string) {
		req := httptest.NewRequest("POST", "/api/ingest/"+created.ID, strings.NewReader(raw))
		req.Header.Set("Sentry-Hook-Signature", sig)
		response := h.serve(req)
		return response.Code, response.Body.String()
	}
	if code, _ := send(body + " "); code != 401 {
		t.Fatal("invalid signature accepted")
	}
	for _, status := range concurrentRequests(8, func(_ int) (int, string) { return send(body) }) {
		if status != 200 {
			t.Fatal(status)
		}
	}
	if poolCount(t, pool, `SELECT sum(occurrences) FROM signals WHERE workspace_id=$1`, team.ID) != 1 {
		t.Fatal("duplicate delivery counted")
	}
	if _, err := pool.Exec(context.Background(), `UPDATE workspace_repositories SET status='inaccessible' WHERE workspace_id=$1`, team.ID); err != nil {
		t.Fatal(err)
	}
	if code, _ := send(body); code != 401 {
		t.Fatal("inactive mapping accepted")
	}
}
