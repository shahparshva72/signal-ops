package respond

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDecode(t *testing.T) {
	for _, tt := range []struct {
		name, body string
		valid      bool
	}{
		{"valid", `{"name":"x"}`, true},
		{"unknown", `{"name":"x","extra":true}`, false},
		{"trailing", `{"name":"x"} {}`, false},
		{"oversized", `{"name":"` + strings.Repeat("x", 17<<10) + `"}`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/", strings.NewReader(tt.body))
			w := httptest.NewRecorder()
			var body struct {
				Name string `json:"name"`
			}
			if err := Decode(w, r, &body); (err == nil) != tt.valid {
				t.Fatalf("err %v", err)
			}
		})
	}
}

func TestErrorShape(t *testing.T) {
	w := httptest.NewRecorder()
	Error(w, 400, "bad_request")
	if w.Code != 400 || strings.TrimSpace(w.Body.String()) != `{"error":"bad_request"}` || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}
