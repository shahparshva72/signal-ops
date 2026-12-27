package workspace_test

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	ghub "github.com/shahparshva72/signal-ops/apps/api/internal/integrations/github"
	"github.com/shahparshva72/signal-ops/apps/api/internal/testdb"
)

func poolCount(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var count int
	if err := pool.QueryRow(context.Background(), query, args...).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func concurrentRequests(count int, run func(i int) (int, string)) []int {
	results := make([]int, count)
	bodies := make([]string, count)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i], bodies[i] = run(i)
		}(i)
	}
	close(start)
	wg.Wait()
	_ = bodies
	return results
}

func TestConcurrentFirstLoginsCreateOneUserAndWorkspace(t *testing.T) {
	pool := testdb.Pool(t)
	h := harnessForDB(t, pool)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.login("owner")
		}()
	}
	wg.Wait()
	if count := poolCount(t, pool, `SELECT count(*) FROM users`); count != 1 {
		t.Fatalf("users: %d", count)
	}
	if count := poolCount(t, pool, `SELECT count(*) FROM workspaces`); count != 1 {
		t.Fatalf("workspaces: %d", count)
	}
	if count := poolCount(t, pool, `SELECT count(*) FROM workspace_members WHERE role='owner'`); count != 1 {
		t.Fatalf("owners: %d", count)
	}
}

func setupPoolWorkspace(t *testing.T) (*testHarness, *pgxpool.Pool, *sessionClient, *sessionClient, *sessionClient, workspaceSummary) {
	t.Helper()
	pool := testdb.Pool(t)
	h := harnessForDB(t, pool)
	owner := h.login("owner")
	member := h.login("member")
	admin := h.login("admin")
	team := createWorkspace(t, owner, "Concurrent")
	addMember(t, owner, team.ID, "member", "member", 201)
	addMember(t, owner, team.ID, "admin", "admin", 201)
	return h, pool, owner, member, admin, team
}

func TestConcurrentTransfersLeaveExactlyOneOwner(t *testing.T) {
	_, pool, owner, _, _, team := setupPoolWorkspace(t)
	memberID := queryPoolUserID(t, pool, 1002)
	adminID := queryPoolUserID(t, pool, 1003)
	targets := []string{memberID, adminID}
	statuses := concurrentRequests(2, func(i int) (int, string) {
		result := owner.request("POST", "/api/workspaces/"+team.ID+"/transfer-ownership", fmt.Sprintf(`{"user_id":%q}`, targets[i]))
		return result.Code, result.Body.String()
	})
	var successes int
	for _, status := range statuses {
		if status == 204 {
			successes++
		} else if status != 403 && status != 400 {
			t.Fatalf("unexpected transfer status %d", status)
		}
	}
	if successes != 1 {
		t.Fatalf("successful transfers %d (%v)", successes, statuses)
	}
	if count := poolCount(t, pool, `SELECT count(*) FROM workspace_members WHERE workspace_id=$1 AND role='owner'`, team.ID); count != 1 {
		t.Fatalf("owners after race: %d", count)
	}
	if count := poolCount(t, pool, `SELECT count(*) FROM workspace_members WHERE workspace_id=$1`, team.ID); count != 3 {
		t.Fatalf("members after race: %d", count)
	}
}

func TestTransferRacingTargetRemovalIsConsistent(t *testing.T) {
	_, pool, owner, _, admin, team := setupPoolWorkspace(t)
	memberID := queryPoolUserID(t, pool, 1002)
	statuses := concurrentRequests(2, func(i int) (int, string) {
		if i == 0 {
			result := owner.request("POST", "/api/workspaces/"+team.ID+"/transfer-ownership", fmt.Sprintf(`{"user_id":%q}`, memberID))
			return result.Code, result.Body.String()
		}
		result := admin.request("DELETE", "/api/workspaces/"+team.ID+"/members/"+memberID, "")
		return result.Code, result.Body.String()
	})
	transfer, removal := statuses[0], statuses[1]
	if removal != 204 && removal != 409 && removal != 403 {
		t.Fatalf("unexpected removal status %d", removal)
	}
	if transfer != 204 && transfer != 400 {
		t.Fatalf("unexpected transfer status %d", transfer)
	}
	if count := poolCount(t, pool, `SELECT count(*) FROM workspace_members WHERE workspace_id=$1 AND role='owner'`, team.ID); count != 1 {
		t.Fatalf("owners after transfer/removal race: %d", count)
	}
	var targetRole string
	err := pool.QueryRow(context.Background(), `SELECT role FROM workspace_members WHERE workspace_id=$1 AND user_id=$2`, team.ID, memberID).Scan(&targetRole)
	if removal == 204 && err == nil {
		t.Fatal("removed target still present")
	}
	if transfer == 204 && (err != nil || targetRole != "owner") {
		t.Fatalf("successful transfer target role %q err %v", targetRole, err)
	}
}

func TestConcurrentDuplicateAddOneCreatedOneConflict(t *testing.T) {
	pool := testdb.Pool(t)
	h := harnessForDB(t, pool)
	owner := h.login("owner")
	admin := h.login("admin")
	h.login("other")
	team := createWorkspace(t, owner, "Duplicate Add")
	addMember(t, owner, team.ID, "admin", "admin", 201)
	actors := []*sessionClient{owner, admin}
	statuses := concurrentRequests(2, func(i int) (int, string) {
		result := actors[i].request("POST", "/api/workspaces/"+team.ID+"/members", `{"username":"other","role":"member"}`)
		return result.Code, result.Body.String()
	})
	var created, conflict int
	for _, status := range statuses {
		switch status {
		case 201:
			created++
		case 409:
			conflict++
		}
	}
	if created != 1 || conflict != 1 {
		t.Fatalf("statuses %v", statuses)
	}
	if count := poolCount(t, pool, `SELECT count(*) FROM workspace_members WHERE workspace_id=$1 AND user_id=(SELECT user_id FROM auth_identities WHERE provider_subject=1004)`, team.ID); count != 1 {
		t.Fatalf("duplicate memberships: %d", count)
	}
}

func TestRevokeAdminRacingAdminMutationIsConsistent(t *testing.T) {
	_, pool, owner, _, admin, team := setupPoolWorkspace(t)
	adminID := queryPoolUserID(t, pool, 1003)
	statuses := concurrentRequests(2, func(i int) (int, string) {
		if i == 0 {
			result := admin.request("PATCH", "/api/workspaces/"+team.ID, `{"description":"raced"}`)
			return result.Code, result.Body.String()
		}
		result := owner.request("DELETE", "/api/workspaces/"+team.ID+"/members/"+adminID, "")
		return result.Code, result.Body.String()
	})
	mutation, removal := statuses[0], statuses[1]
	if removal != 204 {
		t.Fatalf("removal: %d", removal)
	}
	if mutation != 200 && mutation != 403 && mutation != 404 {
		t.Fatalf("mutation: %d", mutation)
	}
	if count := poolCount(t, pool, `SELECT count(*) FROM workspace_members WHERE workspace_id=$1 AND user_id=$2`, team.ID, adminID); count != 0 {
		t.Fatalf("admin membership remains: %d", count)
	}
	if result := admin.request("PATCH", "/api/workspaces/"+team.ID, `{"description":"after"}`); result.Code != 404 {
		t.Fatalf("revoked admin can still mutate: %d", result.Code)
	}
}

func queryPoolUserID(t *testing.T, pool *pgxpool.Pool, githubID int64) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), `SELECT user_id::text FROM auth_identities WHERE provider_subject=$1`, githubID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestConcurrentMCPGlobalLimit(t *testing.T) {
	t.Setenv("SPRITES_TOKEN", "fake")
	pool := testdb.Pool(t)
	h := harnessForDB(t, pool)
	owner := h.login("owner")
	h.mock.setRepositories(42, ghub.Repository{ID: 99, FullName: "team/service"})
	roots := []string{}
	for _, name := range []string{"First", "Second"} {
		root := "/api/workspaces/" + createWorkspace(t, owner, name).ID
		if r := owner.request("POST", root+"/repositories", `{"repository_id":99,"installation_id":42}`); r.Code != 200 {
			t.Fatal(r.Body.String())
		}
		roots = append(roots, root)
	}
	if _, err := pool.Exec(context.Background(), "UPDATE mcp_policy SET hosts=ARRAY['mcp.example.org'],global_daily=1"); err != nil {
		t.Fatal(err)
	}
	codes := concurrentRequests(2, func(i int) (int, string) {
		r := owner.request("POST", roots[i]+"/sources", `{"kind":"mcp","project":"demo","repository_id":99,"connection":{"transport":"https","endpoint":"https://mcp.example.org/mcp"}}`)
		return r.Code, r.Body.String()
	})
	if !(codes[0] == 201 && codes[1] == 429 || codes[1] == 201 && codes[0] == 429) {
		t.Fatal(codes)
	}
	for _, table := range []string{"signal_sources", "mcp_runs"} {
		if poolCount(t, pool, "SELECT count(*) FROM "+table) != 1 {
			t.Fatal(table)
		}
	}
}
