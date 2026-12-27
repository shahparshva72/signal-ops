package workspace

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"
)

func TestDiagnosisRejectsUnsupportedClaims(t *testing.T) {
	valid := `{"evidence":["an error"],"hypothesis":"check parser","confidence":"low","steps":[],"fix":"unknown","references":[{"path":"main.go","line":1}]}`
	files := map[string]string{"main.go": "package main\n\n"}
	decode := func(body string) error {
		_, err := decodeDiagnosis([]byte("DIAGNOSIS:"+base64.StdEncoding.EncodeToString([]byte(body))+":END"), files)
		return err
	}
	if err := decode(valid); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{valid + "{}", strings.Replace(valid, "main.go", "invented.go", 1), strings.Replace(valid, "line\":1", "line\":2", 1), strings.Replace(valid, "line\":1", "line\":100", 1), strings.Replace(valid, "low", "certain", 1), strings.Replace(valid, "an error", " ", 1), strings.Replace(valid, "[]", "null", 1), strings.Replace(valid, "fix", "execute", 1)} {
		if decode(bad) == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestBoundedInvestigationPrompt(t *testing.T) {
	in := incident{Memory: map[string]string{"product": strings.Repeat("tracker", 2000)}, Files: map[string]string{"a.go": strings.Repeat("界", 6000)}}
	s, err := in.prompt(16384)
	if err != nil || len(s) > 16384 || !strings.Contains(s, in.Files["a.go"]) || len(in.Files["a.go"]) == 0 {
		t.Fatal("prompt did not preserve bounded evidence")
	}
	if _, err = in.prompt(32); err == nil {
		t.Fatal("accepted undersized prompt")
	}
}

// Test-only entrypoints keep live credentials out of the ordinary suite.
func (h *Handler) ProcessTestInvestigation(ctx context.Context, provider ExecutionProvider) error {
	if provider != nil {
		h.execution = provider
	}
	return h.processInvestigation(ctx)
}
func (h *Handler) SeedTestIncident(ctx context.Context, ws string) (string, error) {
	var id string
	err := h.service.store.db.QueryRow(ctx, `WITH source AS (
 INSERT INTO signal_sources(workspace_id,repository_id,kind,project,secret) VALUES($1,99,'mcp','orders','dummy') RETURNING id),
 events AS (INSERT INTO signals(workspace_id,source_id,title,severity,fingerprint)
 SELECT $1,id,title,'error',title FROM source CROSS JOIN (VALUES('checkout timeout'),('nearby order failure')) AS titles(title) RETURNING id,title),
 memory AS (INSERT INTO repository_analyses(workspace_id,github_repository_id,installation_id,commit_sha,status,memory)
 VALUES($1,99,42,repeat('b',40),'completed','{"product":"Parcel tracker"}'))
 SELECT id::text FROM events WHERE title='checkout timeout'`, ws).Scan(&id)
	return id, err
}
