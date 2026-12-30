package signals

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"testing"
)

func TestProviderContracts(t *testing.T) {
	for _, tc := range []struct{ kind, body, level string }{
		{"sentry", `{"action":"created","data":{"issue":{"id":"9","title":"panic","level":"fatal","project":{"id":123,"slug":"api"}}}}`, "critical"},
		{"grafana", `{"alerts":[{"status":"firing","startsAt":"2026-12-25","fingerprint":"a","labels":{"alertname":"CPU","severity":"warn"}}]}`, "warning"},
		{"posthog", `{"event":{"uuid":"abc","event":"$exception","properties":{"$exception_type":"Oops"}}}`, "error"},
		{"otlp", `{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"severityNumber":17,"body":{"stringValue":"broken"}}]}]}]}`, "error"},
		{"mcp", `{"id":"abc","title":"latency","severity":"warning"}`, "warning"},
		{"generic", `{"id":"a","title":"slow"}`, "info"},
		{"mcp", `{"id":"x","title":"level=error connection refused"}`, "error"},
		{"generic", `{"id":"x","title":"no errors detected"}`, "info"},
		{"grafana", `{"alerts":[{"status":"resolved","startsAt":"2026-12-25","fingerprint":"a","labels":{"alertname":"CPU","severity":"critical"}}]}`, "info"},
		{"otlp", `{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"body":{"stringValue":"panic: invalid memory address"}}]}]}]}`, "critical"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			a, ok := Lookup(tc.kind)
			if !ok {
				t.Fatal("missing adapter")
			}
			secret := []byte("example key")
			body := []byte(tc.body)
			headers := make(http.Header)
			if a.Verify(headers, body, secret) {
				t.Fatal("missing credentials accepted")
			}
			if tc.kind == "sentry" {
				mac := hmac.New(sha256.New, secret)
				mac.Write(body)
				headers.Set("Sentry-Hook-Signature", hex.EncodeToString(mac.Sum(nil)))
				if a.Verify(headers, append(body, ' '), secret) {
					t.Fatal("altered body accepted")
				}
				if _, err := a.Prepare("other", body); err == nil {
					t.Fatal("wrong project accepted")
				}
			} else {
				headers.Set("Authorization", "Bearer "+string(secret))
			}
			if !a.Verify(headers, body, secret) {
				t.Fatal("valid credentials rejected")
			}
			events, err := a.Prepare("123", body)
			if err != nil || len(events) != 1 || events[0].Severity != tc.level || events[0].Fingerprint == "" {
				t.Fatalf("events %+v, err %v", events, err)
			}
			if _, err := a.Prepare("123", []byte("{}")); err == nil {
				t.Fatal("empty delivery accepted")
			}
		})
	}
}
