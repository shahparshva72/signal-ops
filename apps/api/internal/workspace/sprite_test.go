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
