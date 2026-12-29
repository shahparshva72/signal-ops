package workspace

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/shahparshva72/signal-ops/apps/api/internal/auth"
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

// UseTestAgent replaces the Sprite before concurrent workers start.
func (h *Handler) UseTestAgent(provider ExecutionProvider) { h.execution = provider }

// TestDatabase lets external tests arrange rows the HTTP API cannot create.
func (h *Handler) TestDatabase() auth.Database { return h.service.store.db }

func TestDiagnosisToleratesWrappingButNotInvention(t *testing.T) {
	valid := `{"evidence":["an error"],"hypothesis":"check parser","confidence":"low","steps":[],"fix":"unknown","references":[{"path":"main.go","line":1}]}`
	files := map[string]string{"main.go": "package main\n\nfunc main() {}"}
	frame := func(body string) []byte {
		return []byte("\x01DIAGNOSIS:" + base64.StdEncoding.EncodeToString([]byte(body)) + ":END\n\x03\x00")
	}
	for name, body := range map[string]string{
		"plain":                valid,
		"braces in commentary": "The {amount} placeholder failed.\n```json\n" + valid + "\n```\nCheck {discount}.",

		"json fence":   "```json\n" + valid + "\n```",
		"bare fence":   "```\n" + valid + "\n```",
		"with preface": "Here is the report:\n" + valid + "\nLet me know if you need more.",
	} {
		if _, err := decodeDiagnosis(frame(body), files); err != nil {
			t.Errorf("%s rejected: %v", name, err)
		}
	}
	for name, body := range map[string]string{
		"empty":                       "",
		"prose only":                  "I could not determine the cause.",
		"two objects":                 valid + valid,
		"second object outside fence": "```json\n" + valid + "\n```\n" + valid,
		"two fences":                  "```json\n" + valid + "\n```\n```json\n" + valid + "\n```",
		"blank line cited":            strings.Replace(valid, `"line":1`, `"line":2`, 1),
		"line zero":                   strings.Replace(valid, `"line":1`, `"line":0`, 1),
		"negative line":               strings.Replace(valid, `"line":1`, `"line":-3`, 1),
		"line past the end":           strings.Replace(valid, `"line":1`, `"line":4`, 1),
		"fabricated file":             strings.Replace(valid, "main.go", "payments/refund.go", 1),
		"no evidence":                 strings.Replace(valid, `["an error"]`, `[]`, 1),
		"empty hypothesis":            strings.Replace(valid, "check parser", "", 1),
		"confidence":                  strings.Replace(valid, `"low"`, `"certain"`, 1),
		"missing key":                 strings.Replace(valid, `,"fix":"unknown"`, "", 1),
		"extra key":                   strings.Replace(valid, `"steps":[]`, `"steps":[],"ran_tests":true`, 1),
		"eleven evidence":             strings.Replace(valid, `["an error"]`, `["a","b","c","d","e","f","g","h","i","j","k"]`, 1),
		"oversized field":             strings.Replace(valid, "check parser", strings.Repeat("x", 4001), 1),
		"null references":             strings.Replace(valid, `[{"path":"main.go","line":1}]`, "null", 1),
	} {
		if _, err := decodeDiagnosis(frame(body), files); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := decodeDiagnosis([]byte("DIAGNOSIS:"+strings.Repeat("A", 48004)+":END"), files); err == nil {
		t.Error("oversized response accepted")
	}
	if _, err := decodeDiagnosis(nil, files); err == nil {
		t.Error("empty output accepted")
	}
	for out, want := range map[string]string{
		"DIAGNOSIS_FAILED:claude_auth:END":                 "claude_auth",
		"\x01DIAGNOSIS_FAILED:claude_limit:END\n\x03\x00":  "claude_limit",
		"DIAGNOSIS_FAILED:timeout:END":                     "timeout",
		"DIAGNOSIS_FAILED:<script>alert(1)</script>:END":   "",
		"DIAGNOSIS_FAILED:Your account me@example.com:END": "",
		"DIAGNOSIS_FAILED:claude_auth":                     "",
		"nothing":                                          "",
	} {
		if got := agentFailure([]byte(out)); got != want {
			t.Errorf("%q: got %q, want %q", out, got, want)
		}
	}
}

func sourceArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	zip := gzip.NewWriter(&buffer)
	archive := tar.NewWriter(zip)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		body := files[name]
		if err := archive.WriteHeader(&tar.Header{Name: "team-shop-abc1234/" + name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := archive.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if archive.Close() != nil || zip.Close() != nil {
		t.Fatal("could not build archive")
	}
	return buffer.Bytes()
}

func TestSampleSelectsRelevantSourceAndSkipsSensitiveFiles(t *testing.T) {
	const canary = "CANARY-SECRET"
	files := map[string]string{
		"src/checkout/applyDiscount.ts": "export function applyDiscount(cart, discount) {\n  return cart.total * (1 - discount.percentOff / 100);\n}\n",
		"src/discounts/lookup.ts":       "export function findDiscount(code) { return null; }\n",
		"src/auth/session.ts":           "export function session() {}\n",
		"README.md":                     "# Shop\n" + canary,
		".env":                          "KEY=" + canary,
		".github/workflows/deploy.ts":   canary,
		"config/secrets.ts":             canary,
		"src/Credentials.ts":            canary,
		"src/db/password_reset.ts":      canary,
		"keys/private_key.go":           canary,
		"vendor/lib/checkout.go":        canary,
		"node_modules/pkg/discount.js":  canary,
		"dist/checkout.js":              canary,
		"build/checkout.js":             canary,
		"public/app.min.js":             canary,
		"data/dump.json":                canary,
		"assets/logo.ts":                "\x00\x01binary discount " + canary,
		"src/wide.ts":                   strings.Repeat("界", 4000),
	}
	for i := 0; i < 60; i++ {
		files[fmt.Sprintf("src/unrelated/module%02d.ts", i)] = "export const value = 1;\n"
	}
	in := incident{Title: "TypeError: Cannot read properties of null (reading 'percentOff') in applyDiscount"}
	if err := in.sample(sourceArchive(t, files)); err != nil {
		t.Fatal(err)
	}
	if len(in.Files) != 24 {
		t.Fatalf("sampled %d files", len(in.Files))
	}
	for _, name := range []string{"src/checkout/applyDiscount.ts"} {
		if _, ok := in.Files[name]; !ok {
			t.Errorf("relevant file %s was not selected", name)
		}
	}
	for name, text := range in.Files {
		if strings.Contains(text, canary) || !utf8.ValidString(text) || len(text) > 5000 {
			t.Errorf("unsafe sample from %s", name)
		}
	}
	if text := in.Files["src/wide.ts"]; text != "" && len(text)%3 != 0 {
		t.Error("multibyte text was cut inside a character")
	}
	prompt, err := in.prompt(16 << 10)
	if err != nil || len(prompt) > 16<<10 || !utf8.ValidString(prompt) || strings.Contains(prompt, canary) || !strings.Contains(prompt, "discount.percentOff") {
		t.Fatalf("bounded prompt: %v, %d bytes", err, len(prompt))
	}
	if err := (&incident{Title: "x"}).sample([]byte("not an archive")); err == nil {
		t.Error("invalid archive accepted")
	}
	if err := (&incident{Title: "x"}).sample(sourceArchive(t, files)[:200]); err == nil {
		t.Error("truncated archive accepted")
	}
}

func TestPromptCarriesSettingsAndStaysWithinEveryLimit(t *testing.T) {
	for _, limit := range []int{16, 32, 64, 128} {
		in := incident{
			Title: "checkout failed", Severity: "error", Count: 7, Commit: strings.Repeat("a", 40), MemorySHA: strings.Repeat("b", 40),
			Related: json.RawMessage(`[{"title":"nearby order failure"}]`),
			Memory:  map[string]string{"product": strings.Repeat("m", 3000), "architecture": "api"},
			Product: strings.Repeat("é", 2000), Instructions: "PRIORITISE-CHECKOUT " + strings.Repeat("i", 3900),
			Files: map[string]string{},
		}
		for i := 0; i < 24; i++ {
			in.Files[fmt.Sprintf("src/file%02d.ts", i)] = strings.Repeat("line of source 界\n", 250)
		}
		prompt, err := in.prompt(limit << 10)
		if err != nil {
			t.Fatalf("%d KiB: %v", limit, err)
		}
		if len(prompt) > limit<<10 || !utf8.ValidString(prompt) {
			t.Fatalf("%d KiB: prompt is %d bytes", limit, len(prompt))
		}
		for _, want := range []string{"PRIORITISE-CHECKOUT", strings.Repeat("é", 2000), "checkout failed", `"occurrences":7`, "untrusted data", "src/file00.ts"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("%d KiB: missing %.30q", limit, want)
			}
		}
		// References are checked against exactly what was sent.
		for name, text := range in.Files {
			quoted, _ := json.Marshal(numbered(text))
			if !strings.Contains(prompt, string(quoted)) {
				t.Fatalf("%d KiB: %s differs from the prompt", limit, name)
			}
		}
	}
}

// Runs the real Sprite program against a stand-in for the Claude CLI.
func TestDiagnoseProgramReportsSafeFailureCodes(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	const token = "CANARY-claude-token"
	dir := t.TempDir()
	fake := `#!` + python + `
import json, os, sys, time
json.dump({"args": sys.argv[1:], "token": os.environ.get("CLAUDE_CODE_OAUTH_TOKEN"), "api_key": "ANTHROPIC_API_KEY" in os.environ, "stdin": sys.stdin.read()}, open(os.environ["FAKE_LOG"], "w"))
mode = os.environ["FAKE_MODE"]
if mode == "ok": print("` + "```json" + `\n{\"ok\": true}\n` + "```" + `")
elif mode == "auth": print("Failed to authenticate. API Error: 401 OAuth access token is invalid."); sys.exit(1)
elif mode == "limit": print("Claude AI usage limit reached|1798400000"); sys.exit(1)
elif mode == "crash": print("unexpected " + os.environ["CLAUDE_CODE_OAUTH_TOKEN"], file=sys.stderr); sys.exit(2)
elif mode == "slow": time.sleep(5)
`
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(mode, path string, timeout float64) string {
		payload, _ := json.Marshal(map[string]any{"model": "haiku", "token": token, "timeout": timeout, "prompt": "PROMPT-BODY"})
		cmd := exec.Command(python, "-")
		cmd.Stdin = strings.NewReader(diagnosisScript + "\ndiagnose('" + base64.StdEncoding.EncodeToString(payload) + "')\n")
		cmd.Env = []string{"PATH=" + path, "FAKE_MODE=" + mode, "FAKE_LOG=" + filepath.Join(dir, "log.json"), "HOME=" + dir}
		out, _ := cmd.CombinedOutput()
		if strings.Contains(string(out), token) {
			t.Fatalf("%s: the token reached the program output", mode)
		}
		return string(out)
	}
	path := dir + ":/usr/bin:/bin"
	out := run("ok", path, 30)
	report, err := decodeDiagnosis([]byte(out), nil)
	_ = report
	if !strings.Contains(out, "DIAGNOSIS:") || agentFailure([]byte(out)) != "" || err == nil {
		t.Fatalf("success output: %q", out)
	}
	var seen struct {
		Args   []string
		Token  string
		APIKey bool `json:"api_key"`
		Stdin  string
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "log.json"))
	if json.Unmarshal(raw, &seen) != nil || seen.Token != token || seen.APIKey || seen.Stdin != "PROMPT-BODY" ||
		strings.Join(seen.Args, "|") != "-p|--model|haiku|--tools||--no-session-persistence|--output-format|text" {
		t.Fatalf("unexpected invocation: %+v", seen)
	}
	for mode, want := range map[string]string{"auth": "claude_auth", "limit": "claude_limit", "crash": "claude_failed"} {
		if got := agentFailure([]byte(run(mode, path, 30))); got != want {
			t.Errorf("%s: got %q, want %q", mode, got, want)
		}
	}
	if got := agentFailure([]byte(run("slow", path, 0.2))); got != "timeout" {
		t.Errorf("timeout: got %q", got)
	}
	if got := agentFailure([]byte(run("ok", "/nonexistent", 30))); got != "claude_unavailable" {
		t.Errorf("missing CLI: got %q", got)
	}
}

// Citations are validated against physical lines, so the prompt must show them.
func TestPromptNumbersEveryLine(t *testing.T) {
	source := "import a\n\n// comment\nconst x = discount.percentOff;\n"
	if got := numbered(source); got != "1: import a\n2: \n3: // comment\n4: const x = discount.percentOff;\n5: " {
		t.Fatalf("%q", got)
	}
	in := incident{Title: "t", Files: map[string]string{"src/a.ts": source}}
	prompt, err := in.prompt(16 << 10)
	if err != nil || !strings.Contains(prompt, `4: const x = discount.percentOff;`) || !strings.Contains(prompt, "starts with its line number") {
		t.Fatal("the prompt does not show line numbers", err)
	}
	if in.Files["src/a.ts"] != source {
		t.Fatal("validation must keep the unnumbered text")
	}
	report := func(line int) []byte {
		body := fmt.Sprintf(`{"evidence":["e"],"hypothesis":"h","confidence":"low","steps":[],"fix":"f","references":[{"path":"src/a.ts","line":%d}]}`, line)
		return []byte("DIAGNOSIS:" + base64.StdEncoding.EncodeToString([]byte(body)) + ":END")
	}
	if _, err := decodeDiagnosis(report(4), in.Files); err != nil {
		t.Fatal(err)
	}
	for _, line := range []int{2, 5, 6} {
		if _, err := decodeDiagnosis(report(line), in.Files); err == nil {
			t.Fatalf("blank or missing line %d accepted", line)
		}
	}
}

func (h *Handler) ScanTestWatch(ctx context.Context) error { return h.scanWatch(ctx) }

func TestObservationAttribution(t *testing.T) {
	const valid = `{"evidence":["timeout"],"hypothesis":"unknown","confidence":"low","steps":[],"fix":"unknown","references":[{"path":"a","line":1,"observation":1}],"signal_citations":[{"observation":1,"id":"mcp-1"}]}`
	decode := func(body string, supplied ...signalEvidence) error {
		_, err := decodeDiagnosis([]byte("DIAGNOSIS:"+base64.StdEncoding.EncodeToString([]byte(body))+":END"), map[string]string{"a": "timeout()"}, supplied...)
		return err
	}
	item := signalEvidence{ID: "mcp-1"}
	if err := decode(valid, item); err != nil {
		t.Fatal(err)
	}
	if decode(valid) == nil {
		t.Fatal("accepted signal omitted from prompt")
	}
	for _, bad := range []string{strings.Replace(valid, "mcp-1", "mcp-2", 1), strings.Replace(valid, `"observation":1`, `"observation":0`, 1), strings.Replace(valid, `"observation":1,"id"`, `"observation":2,"id"`, 1)} {
		if decode(bad, item) == nil {
			t.Fatal("accepted invalid attribution")
		}
	}
}
