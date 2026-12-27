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
