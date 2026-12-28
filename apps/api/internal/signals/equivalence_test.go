package signals

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// The same incident described through each connector must normalize to the
// same metadata, so correlation never depends on the provider.
func TestProvidersNormalizeToTheSameMetadata(t *testing.T) {
	want := Metadata{Service: "checkout-api", Environment: "production", Release: "v1.4.2", Trace: "checkout-trace-001", Endpoint: "/checkout", Error: "TypeError"}
	for kind, body := range map[string]string{
		"generic": `{"id":"1","title":"t","service":"checkout-api","environment":"production","release":"v1.4.2","trace_id":"checkout-trace-001","endpoint":"/checkout?code=SPRING#pay","error_type":"TypeError","timestamp":"2026-10-01T10:00:00Z","password":"CANARY"}`,
		"mcp":     `{"id":"1","title":"t","service":" checkout-api ","environment":"production","release":"v1.4.2","trace_id":"checkout-trace-001","endpoint":"/checkout","error_type":"TypeError"}`,
		"grafana": `{"alerts":[{"fingerprint":"f","startsAt":"2026-10-01T10:00:00Z","status":"firing","annotations":{"secret":"CANARY"},"labels":{"alertname":"t","service":"checkout-api","environment":"production","release":"v1.4.2","trace_id":"checkout-trace-001","endpoint":"/checkout","error_type":"TypeError","pod":"CANARY"}}]}`,
		"posthog": `{"event":{"uuid":"1","event":"$exception","timestamp":"2026-10-01T10:00:00Z","distinct_id":"CANARY","properties":{"$exception_type":"TypeError","service":"checkout-api","environment":"production","release":"v1.4.2","trace_id":"checkout-trace-001","endpoint":"/checkout","$ip":"CANARY"}}}`,
		"otlp": `{"resourceLogs":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"checkout-api"}},{"key":"service.version","value":{"stringValue":"v1.4.2"}},{"key":"deployment.environment.name","value":{"stringValue":"production"}},{"key":"host.name","value":{"stringValue":"CANARY"}}]},
			"scopeLogs":[{"logRecords":[{"timeUnixNano":"1790848800000000000","traceId":"checkout-trace-001","severityNumber":17,"body":{"stringValue":"t"},"attributes":[{"key":"http.route","value":{"stringValue":"/checkout"}},{"key":"exception.type","value":{"stringValue":"TypeError"}},{"key":"exception.stacktrace","value":{"stringValue":"CANARY"}}]}]}]}]}`,
		"sentry": `{"action":"created","data":{"issue":{"id":"7","title":"t","level":"error","project":{"id":"1","slug":"p"},"service":"checkout-api","environment":"production","release":"v1.4.2","trace_id":"checkout-trace-001","endpoint":"/checkout","error_type":"TypeError","culprit":"CANARY"}}}`,
	} {
		adapter, _ := Lookup(kind)
		events, err := adapter.Prepare("p", []byte(body))
		if err != nil || len(events) != 1 {
			t.Fatalf("%s: %v", kind, err)
		}
		if !reflect.DeepEqual(events[0].Metadata, want) {
			t.Errorf("%s: %+v", kind, events[0].Metadata)
		}
		stored, _ := json.Marshal(events[0])
		if strings.Contains(string(stored), "CANARY") {
			t.Errorf("%s forwarded an unmapped field", kind)
		}
		if kind != "sentry" && kind != "mcp" && !strings.HasPrefix(events[0].Timestamp, "2026-10-01T10:00:00") {
			t.Errorf("%s: timestamp %q", kind, events[0].Timestamp)
		}
	}
}

func TestMetadataValidation(t *testing.T) {
	generic, _ := Lookup("generic")
	accept := func(body string) (Event, bool) {
		events, err := generic.Prepare("", []byte(body))
		if err != nil {
			return Event{}, false
		}
		return events[0], true
	}
	attributes := func(n, valueLength int) string {
		pairs := make([]string, n)
		for i := range pairs {
			pairs[i] = `"k` + string(rune('a'+i)) + `":"` + strings.Repeat("v", valueLength) + `"`
		}
		return `{"id":"1","title":"t","attributes":{` + strings.Join(pairs, ",") + `}}`
	}
	for name, body := range map[string]string{
		"minimal":              `{"id":"1","title":"t"}`,
		"all optional missing": `{"id":"1","title":"t","severity":"error","fingerprint":"f"}`,
		"UTF-8 values":         `{"id":"1","title":"Zahlung fehlgeschlagen 支払い","service":"kasse-ünï","attributes":{"région":"in-west"}}`,
		"12 attributes":        attributes(12, 128),
		"256 byte field":       `{"id":"1","title":"t","service":"` + strings.Repeat("s", 256) + `"}`,
		"fractional seconds":   `{"id":"1","title":"t","timestamp":"2026-10-01T10:00:00.123456789+05:30"}`,
	} {
		if _, ok := accept(body); !ok {
			t.Errorf("%s rejected", name)
		}
	}
	for name, body := range map[string]string{
		"13 attributes":         attributes(13, 1),
		"129 byte attribute":    attributes(1, 129),
		"49 byte attribute key": `{"id":"1","title":"t","attributes":{"` + strings.Repeat("k", 49) + `":"v"}}`,
		"empty attribute key":   `{"id":"1","title":"t","attributes":{"":"v"}}`,
		"nested attribute":      `{"id":"1","title":"t","attributes":{"a":{"b":"c"}}}`,
		"numeric attribute":     `{"id":"1","title":"t","attributes":{"a":5}}`,
		"attributes as a list":  `{"id":"1","title":"t","attributes":["a"]}`,
		"numeric service":       `{"id":"1","title":"t","service":5}`,
		"object endpoint":       `{"id":"1","title":"t","endpoint":{"path":"/x"}}`,
		"boolean trace":         `{"id":"1","title":"t","trace_id":true}`,
		"257 byte field":        `{"id":"1","title":"t","release":"` + strings.Repeat("r", 257) + `"}`,
		"control character":     `{"id":"1","title":"t","environment":"prod\u0007"}`,
		"date without time":     `{"id":"1","title":"t","timestamp":"2026-10-01"}`,
		"epoch number":          `{"id":"1","title":"t","timestamp":1790848800}`,
		"epoch string":          `{"id":"1","title":"t","timestamp":"1790848800"}`,
		"free text time":        `{"id":"1","title":"t","timestamp":"yesterday"}`,
		"missing id":            `{"title":"t","service":"s"}`,
		"control in attribute":  `{"id":"1","title":"t","attributes":{"a":"x\u0000y"}}`,
	} {
		if _, ok := accept(body); ok {
			t.Errorf("%s accepted", name)
		}
	}
	if e, _ := accept(`{"id":"1","title":"t","endpoint":" /checkout/pay?card=4111&token=CANARY#frag "}`); e.Endpoint != "/checkout/pay" {
		t.Errorf("endpoint %q", e.Endpoint)
	}
	if e, _ := accept(`{"id":"1","title":"t","endpoint":"#only-fragment"}`); e.Endpoint != "" {
		t.Errorf("endpoint %q", e.Endpoint)
	}
}

// A standard Sentry issue webhook carries the exception class in issue.metadata.type.
func TestSentryIssueExceptionType(t *testing.T) {
	sentry, _ := Lookup("sentry")
	body := `{"action":"created","data":{"issue":{"id":"7","title":"TypeError: Cannot read properties of null","culprit":"POST /checkout","level":"error","metadata":{"type":"TypeError","value":"Cannot read properties of null","filename":"handler.ts"},"project":{"id":"1","slug":"p"}}}}`
	events, err := sentry.Prepare("p", []byte(body))
	if err != nil || events[0].Error != "TypeError" || events[0].Service != "" || events[0].Endpoint != "" {
		t.Fatalf("%+v %v", events, err)
	}
	explicit := strings.Replace(body, `"level"`, `"error_type":"Custom","level"`, 1)
	if events, _ := sentry.Prepare("p", []byte(explicit)); events[0].Error != "Custom" {
		t.Fatal("an explicit error type must win")
	}
}
