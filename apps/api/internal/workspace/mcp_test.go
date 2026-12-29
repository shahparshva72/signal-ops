package workspace

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/shahparshva72/signal-ops/apps/api/internal/auth"
	"github.com/shahparshva72/signal-ops/apps/api/internal/testdb"
)

type fakeMCP struct {
	output string
	calls  int
}

func (f *fakeMCP) Execute(_ context.Context, program []byte, _ ...string) ([]byte, error) {
	f.calls++
	return []byte("MCP_RESULT:" + base64.StdEncoding.EncodeToString([]byte(f.output)) + ":END"), nil
}

func TestManagedMCP(t *testing.T) {
	t.Setenv("SPRITES_TOKEN", "fake")
	t.Setenv("MCP_PROFILES", `{"alerts":{"url":"https://example.org/mcp","tools":["list"]}}`)
	ctx := context.Background()
	tx := testdb.Tx(t)
	var m membership
	var id string
	if err := tx.QueryRow(ctx, "INSERT INTO users(display_name) VALUES('owner') RETURNING id::text").Scan(&m.UserID); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, "INSERT INTO workspaces(name,slug) VALUES('Test','test') RETURNING id::text").Scan(&m.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO workspace_members(workspace_id,user_id,role) VALUES($1,$2,'owner')", m.WorkspaceID, m.UserID)
	exec("INSERT INTO workspace_repositories(workspace_id,github_repository_id,github_installation_id,private,full_name) VALUES($1,1,1,false,'org/api')", m.WorkspaceID)
	if err := tx.QueryRow(ctx, "INSERT INTO signal_sources(workspace_id,repository_id,kind,project,secret) VALUES($1,1,'mcp','alerts','x') RETURNING id::text", m.WorkspaceID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	h := New(tx, auth.New(auth.Config{Key: make([]byte, 32)}, tx))
	f := &fakeMCP{output: `["list","delete"]`}
	h.execution = f
	apply := func(req mcpRequest) {
		t.Helper()
		if err := h.changeMCP(ctx, tx, m, id, req); err != nil {
			t.Fatal(err)
		}
	}
	process := func() {
		t.Helper()
		if err := h.processMCP(ctx); err != nil {
			t.Fatal(err)
		}
	}
	apply(mcpRequest{Action: "discover", Profile: "alerts", mcpSettings: mcpSettings{Token: "private"}})
	if err := h.changeMCP(ctx, tx, m, id, mcpRequest{Action: "run"}); !errors.Is(err, errBusy) {
		t.Fatal(err)
	}
	process()
	var names string
	if err := tx.QueryRow(ctx, "SELECT tools::text FROM mcp_bindings WHERE source_id=$1", id).Scan(&names); err != nil || names != `["list"]` {
		t.Fatal(names, err)
	}
	req := mcpRequest{Action: "save", Tool: "delete", Minutes: 15, mcpSettings: mcpSettings{Arguments: map[string]any{}, Fields: map[string]string{"id": "id", "title": "title"}}}
	if err := h.changeMCP(ctx, tx, m, id, req); !errors.Is(err, errConfig) {
		t.Fatal("unauthorized tool")
	}
	req.Tool = "list"
	apply(req)
	f.output = `[{"id":"1","title":"Timeout"}]`
	apply(mcpRequest{Action: "run"})
	process()
	exec("UPDATE mcp_bindings SET next_run=now() WHERE source_id=$1", id)
	process()
	var n int
	if err := tx.QueryRow(ctx, "SELECT occurrences FROM signals WHERE source_id=$1", id).Scan(&n); err != nil || n != 1 || f.calls != 3 {
		t.Fatal(err, n, f.calls)
	}
	apply(mcpRequest{Action: "pause"})
	if err := h.processMCP(ctx); err == nil {
		t.Fatal("unexpected job")
	}
	apply(mcpRequest{Action: "run"})
	t.Setenv("MCP_PROFILES", "{}")
	process()
	if f.calls != 3 {
		t.Fatal("revoked profile used")
	}
	// Replace a legacy profile entirely from workspace settings.
	t.Setenv("MCP_PROFILES", "")
	exec("UPDATE mcp_policy SET hosts=ARRAY['mcp.example.org']")
	f.output = `["alerts"]`
	apply(mcpRequest{Action: "discover", mcpSettings: mcpSettings{Connection: &mcpConnection{Transport: "https", Endpoint: "https://mcp.example.org/mcp"}, Token: "protected"}})
	process()
	req.Tool = "alerts"
	if err := h.changeMCP(ctx, tx, m, id, req); !errors.Is(err, errConfig) {
		t.Fatal("missing approval")
	}
	req.Approved = true
	req.Connection = &mcpConnection{Transport: "https", Endpoint: "https://other.example.org/mcp"}
	apply(req)
	apply(mcpRequest{Action: "frequency", Minutes: 60})
	f.output = `[{"id":"2","title":"Timeout"}]`
	apply(mcpRequest{Action: "run"})
	process()
	if err := tx.QueryRow(ctx, "SELECT occurrences FROM signals WHERE source_id=$1", id).Scan(&n); err != nil || n != 2 || f.calls != 5 {
		t.Fatal(err, n, f.calls)
	}
	if err := tx.QueryRow(ctx, "SELECT interval_minutes FROM mcp_bindings WHERE source_id=$1", id).Scan(&n); err != nil || n != 60 {
		t.Fatal(err, n)
	}

	t.Setenv("SPRITES_TOKEN", "")
	for _, action := range []string{"save", "run", "frequency", "discover"} {
		if err := h.changeMCP(ctx, tx, m, id, mcpRequest{Action: action}); !errors.Is(err, errMCPDisabled) {
			t.Fatalf("disabled %s: %v", action, err)
		}
	}
	apply(mcpRequest{Action: "pause"})
	t.Setenv("SPRITES_TOKEN", "fake")
	apply(mcpRequest{Action: "run"})
	exec("UPDATE mcp_runs SET created_at=now()-interval '16 minutes' WHERE status='queued'")
	t.Setenv("SPRITES_TOKEN", "")
	process()
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM mcp_runs WHERE failure='mcp_disabled'").Scan(&n); err != nil || n != 1 {
		t.Fatal("disabled queue recovery failed", n, err)
	}
	t.Setenv("SPRITES_TOKEN", "fake")
	exec("UPDATE mcp_policy SET daily=1")
	if err := h.changeMCP(ctx, tx, m, id, mcpRequest{Action: "run"}); !errors.Is(err, errMCPBudget) {
		t.Fatal("manual quota bypass", err)
	}
	exec("UPDATE mcp_bindings SET interval_minutes=15,next_run=now()")
	if err := h.processMCP(ctx); err == nil || f.calls != 5 {
		t.Fatal("scheduled quota bypass", err, f.calls)
	}
	exec("UPDATE mcp_policy SET daily=100,global_daily=1")
	if err := h.changeMCP(ctx, tx, m, id, mcpRequest{Action: "discover", mcpSettings: mcpSettings{Connection: &mcpConnection{Transport: "https", Endpoint: "https://mcp.example.org/mcp"}}}); !errors.Is(err, errMCPBudget) {
		t.Fatal("global quota bypass", err)
	}
	exec("DELETE FROM signal_sources WHERE id=$1", id)
	if err := tx.QueryRow(ctx, "SELECT runs FROM mcp_usage WHERE workspace_id=$1", m.WorkspaceID).Scan(&n); err != nil || n < 5 {
		t.Fatal("source removal reset quota", n, err)
	}

}

type mockSpriteHTTP func(*http.Request) (*http.Response, error)

func (f mockSpriteHTTP) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
func TestSpriteCleanupAfterFailure(t *testing.T) {
	t.Setenv("SPRITES_TOKEN", "fake")
	var methods []string
	provider := spriteProvider{transport: mockSpriteHTTP(func(req *http.Request) (*http.Response, error) {
		methods = append(methods, req.Method)
		code := 200
		if strings.HasSuffix(req.URL.Path, "/exec") {
			code = 500
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	if _, err := provider.Execute(context.Background(), []byte("pass")); err == nil || strings.Join(methods, ",") != "POST,POST,DELETE" {
		t.Fatal(methods, err)
	}
}

func (h *Handler) DiscoverForTest(ctx context.Context, provider ExecutionProvider) error {
	h.execution = provider
	return h.processMCP(ctx)
}

func TestLookupLimits(t *testing.T) {
	p := investigationSettings{Timeout: 60, Model: "haiku", Daily: 10, Context: 16}
	for _, n := range []int{-1, 0, 1, 4, 5, 30, 31, 61} {
		p.MCPSeconds = n
		if p.valid() != (n == 0 || n == 5 || n == 30) {
			t.Fatal(n)
		}
	}
}
