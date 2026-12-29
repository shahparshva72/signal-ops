package workspace_test

import (
	"strings"
	"testing"
	"time"
)

func TestAutomaticSignalEvidence(t *testing.T) {
	f := newWatchFixture(t)
	other := f.secondRepository()
	src := f.source(f.owner, f.root, "generic", 99)
	f.put(`{"enabled":true,"watch":"critical","model":"haiku","timeout":180,"daily":10,"context_kib":16,"gather":true}`)
	trace := map[string]any{"trace_id": "PRIVATE_TRACE", "environment": "prod"}
	f.send(other, "Other repo", "error", trace)
	f.send(src, "Wrong environment", "error", map[string]any{"trace_id": "PRIVATE_TRACE", "environment": "dev"})
	f.send(src, "Too old", "error", map[string]any{"trace_id": "PRIVATE_TRACE", "environment": "prod", "timestamp": time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)})
	f.send(src, "Matched request", "error", trace)
	f.send(src, "Release warning", "warning", map[string]any{"service": "shop", "release": "v1", "environment": "prod"})
	f.send(src, "Route error", "error", map[string]any{"service": "shop", "endpoint": "/pay", "environment": "prod"})
	f.send(f.src, "Checkout failed", "critical", map[string]any{"trace_id": "PRIVATE_TRACE", "service": "shop", "endpoint": "/pay", "release": "v1", "environment": "prod"})
	if err := f.scan(); err != nil {
		t.Fatal(err)
	}
	a := &searchAgent{}
	f.drain(a)
	if len(a.prompts) != 1 {
		t.Fatal("missing diagnosis")
	}
	report := f.scalar(`select (report->'gather')::text from investigations where workspace_id=$1 and automatic`, f.ws)
	for _, s := range []string{a.prompts[0], report} {
		first, second, third := strings.Index(s, "Matched request"), strings.Index(s, "Route error"), strings.Index(s, "Release warning")
		if first < 0 || second <= first || third <= second {
			t.Fatal("missing or misranked evidence")
		}
		for _, bad := range []string{"PRIVATE_TRACE", "Wrong environment", "Other repo", "Too old"} {
			if strings.Contains(s, bad) {
				t.Fatal(bad)
			}
		}
	}
}

func TestEvidenceDemo(t *testing.T) {
	f := newWatchFixture(t)
	f.correlate(true)
	src := f.source(f.owner, f.root, "generic", 99)
	fields := map[string]any{"service": "checkout", "environment": "demo", "release": "v42"}
	_, warning := f.send(src, "Connection wait time rising", "warning", fields)
	signal, critical := f.send(f.src, "Payment requests timing out", "critical", fields)
	if critical == warning {
		t.Fatal("demo incidents merged")
	}
	run := func() string {
		t.Helper()
		if f.manual(f.owner, signal, critical) != 202 {
			t.Fatal("admission")
		}
		a := &searchAgent{}
		f.drain(a)
		if len(a.prompts) != 1 {
			t.Fatal("expected one diagnosis")
		}
		return a.prompts[0]
	}
	if strings.Contains(run(), "Connection wait time rising") {
		t.Fatal("gathered without opt-in")
	}
	f.put(`{"enabled":true,"model":"haiku","timeout":180,"daily":10,"context_kib":16,"gather":true}`)
	if prompt := run(); !strings.Contains(prompt, "Same service and release") || !strings.Contains(prompt, "Connection wait time rising") {
		t.Fatal("missing demo context")
	}
}
