package workspace

import (
	"encoding/base64"
	"testing"
)

func TestDecodeMemory(t *testing.T) {
	frame := func(s string) []byte {
		return []byte("SIGNALOPS_RESULT:" + base64.StdEncoding.EncodeToString([]byte(s)) + ":END")
	}
	valid := `{"product":"app","architecture":"api","directories":"src","workflows":"login","endpoints":"GET /","database":"pg","dependencies":"react","authentication":"oauth","references":"README.md"}`
	if raw, err := decodeMemory(frame(valid)); err != nil || string(raw) != valid {
		t.Fatal("valid result rejected")
	}
	for _, bad := range [][]byte{nil, frame("{}"), frame("null"), frame("garbage"), frame(valid)[:40]} {
		if _, err := decodeMemory(bad); err == nil {
			t.Fatal("malformed result accepted")
		}
	}
}

func TestAnalysisModel(t *testing.T) {
	for value, want := range map[string]string{"": "haiku", "sonnet": "sonnet", "opus[1m]": "opus[1m]", "claude-opus-4-5-20251101": "claude-opus-4-5-20251101"} {
		t.Setenv("CLAUDE_CODE_MODEL", value)
		if got, err := AnalysisModel(); err != nil || got != want {
			t.Fatalf("%q: got %q, %v", value, got, err)
		}
	}
	for _, value := range []string{"--dangerously-skip-permissions", "son net", "opus'", " "} {
		t.Setenv("CLAUDE_CODE_MODEL", value)
		if _, err := AnalysisModel(); err == nil {
			t.Fatalf("%q accepted", value)
		}
	}
}
