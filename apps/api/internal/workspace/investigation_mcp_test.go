package workspace_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"
)

type lookupAgent struct {
	scriptedAgent
	tools int
	t     *testing.T
}

func (a *lookupAgent) Execute(ctx context.Context, b []byte, hosts ...string) ([]byte, error) {
	if len(hosts) == 0 {
		return a.scriptedAgent.Execute(ctx, b)
	}
	a.tools++
	if !strings.Contains(strings.Join(hosts, ","), "logs.example.org") {
		a.t.Fatal("missing network policy")
	}
	out := `["read_logs"]`
	if a.tools == 3 {
		return []byte("invalid provider result"), nil
	}
	if a.tools > 1 {
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 15*time.Second {
			a.t.Fatal("timeout")
		}
		out = fmt.Sprintf(`[{"id":"1","title":"STAGING","service":"shop","environment":"staging","timestamp":%q},{"id":"2","title":"Queue saturated","service":"shop","environment":"prod","timestamp":%q}]`, time.Now().UTC().Format(time.RFC3339), time.Now().UTC().Format(time.RFC3339))
	}
	return []byte("MCP_RESULT:" + base64.StdEncoding.EncodeToString([]byte(out)) + ":END"), nil
}
func TestInvestigationMCP(t *testing.T) {
	f := newWatchFixture(t)
	f.exec("update mcp_policy set hosts=ARRAY['logs.example.org'],daily=2")
	src := f.source(f.owner, f.root, "mcp", 99)
	path := f.root + "/sources/" + src + "/mcp"
	post := func(body string) {
		t.Helper()
		if r := f.owner.request("POST", path, body); r.Code >= 300 {
			t.Fatal(r.Code, r.Body.String())
		}
	}
	post(`{"action":"discover","connection":{"transport":"https","endpoint":"https://logs.example.org/mcp"},"token":"SECRET_CANARY"}`)
	a := &lookupAgent{t: t}
	if err := f.worker.DiscoverForTest(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	save := `{"action":"save","tool":"read_logs","arguments":{},"fields":{"id":"id","title":"title","service":"service","environment":"environment","timestamp":"timestamp"},"approved":true,"evidence_service":"shop","evidence_environment":"prod"}`
	for _, bad := range []string{strings.Replace(save, `"approved":true`, `"approved":false`, 1), strings.Replace(save, `"timestamp":"timestamp"`, `"timestamp":""`, 1), strings.Replace(save, `"prod"`, `""`, 1)} {
		if r := f.owner.request("POST", path, bad); r.Code != 400 {
			t.Fatal("unsafe approval", r.Code)
		}
	}
	post(save)
	f.put(`{"enabled":true,"model":"haiku","timeout":60,"daily":10,"context_kib":16,"watch":"critical","mcp_seconds":15}`)
	for i, env := range []string{"test", "prod", "prod", "prod", "prod"} {
		if i == 3 {
			f.exec("update mcp_policy set daily=10")
		}
		if i == 4 {
			post(strings.ReplaceAll(strings.ReplaceAll(save, `"evidence_environment":"prod"`, `"evidence_environment":""`), `"evidence_service":"shop"`, `"evidence_service":""`))
		}
		s, _ := f.send(f.src, fmt.Sprintf("payment %d", i), "critical", map[string]any{"service": "shop", "environment": env})
		if err := f.scan(); err != nil {
			t.Fatal(err)
		}
		if err := f.worker.ProcessTestInvestigation(context.Background(), a); err != nil {
			t.Fatal(err)
		}
		report := f.scalar("select timeline::text || report::text from investigations where workspace_id=$1 and signal_id=$2", f.ws, s)
		if !strings.Contains(report, []string{"No approved match", "read_logs · completed", "Busy or daily limit reached", "tool_failed", "No approved match"}[i]) {
			t.Fatal(report)
		}
		for _, v := range []string{report, a.prompts[i]} {
			if strings.Contains(v, "SECRET_CANARY") || strings.Contains(v, "STAGING") || strings.Contains(v, "Queue saturated") != (i == 1) {
				t.Fatal("unsafe lookup")
			}
		}
	}
	if f.scalar("select count(*)::text from mcp_runs where workspace_id=$1 and action='evidence' and status='completed' and records=1", f.ws) != "1" {
		t.Fatal("incorrect evidence usage")
	}
	if a.tools != 3 || f.scalar("select count(*)::text from signals where workspace_id=$1 and source_id=$2", f.ws, src) != "0" {
		t.Fatal("extra call or ingestion")
	}
}
