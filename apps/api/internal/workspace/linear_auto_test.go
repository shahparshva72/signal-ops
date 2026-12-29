package workspace

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func TestLinearDiagnosisTitle(t *testing.T) {
	const title = "Expired coupons crash checkout"
	for _, v := range []string{title, "", strings.Repeat("x", 111), "@everyone"} {
		raw, _ := json.Marshal(diagnosis{Title: v, Evidence: []string{"line 58"}, Hypothesis: strings.Repeat("long diagnosis ", 15), Confidence: "high", Steps: []string{}, Fix: "validate expiry"})
		var fields map[string]any
		json.Unmarshal(raw, &fields)
		fields["references"] = []any{}
		raw, _ = json.Marshal(fields)
		out, err := decodeDiagnosis([]byte("DIAGNOSIS:"+base64.StdEncoding.EncodeToString(raw)+":END"), nil)
		var d diagnosis
		if err != nil || json.Unmarshal(out, &d) != nil {
			t.Fatal(err)
		}
		draft := linearDraft(d, "abc", "grafana")
		if (v == title && draft.Title != title) || (v != title && draft.Title != "Investigate grafana failure") || !strings.Contains(draft.Body, d.Hypothesis) {
			t.Fatal(draft.Title)
		}
	}
}
