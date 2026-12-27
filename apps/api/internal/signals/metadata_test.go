package signals

import "testing"

func TestMetadataContracts(t *testing.T) {
	for _, k := range []string{"generic", "mcp"} {
		a, _ := Lookup(k)
		events, err := a.Prepare("", []byte(`{"id":"x","title":"bad","trace_id":"abc","release":"v2","endpoint":"/pay?token=private","attributes":{"region":"in"}}`))
		if err != nil || events[0].Endpoint != "/pay" || events[0].Trace != "abc" || events[0].Attributes["region"] != "in" {
			t.Fatal(k, events, err)
		}
		for _, bad := range []string{`"timestamp":"yesterday"`, `"attributes":{"x":true}`, `"service":"x\u0000"`} {
			if _, err := a.Prepare("", []byte(`{"id":"x","title":"error",`+bad+"}")); err == nil {
				t.Fatal(k, bad)
			}
		}
	}
	a, _ := Lookup("otlp")
	events, err := a.Prepare("", []byte(`{"resourceLogs":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"orders"}}]},"scopeLogs":[{"logRecords":[{"traceId":"abc","timeUnixNano":"1000000000","body":{"stringValue":"timeout"},"attributes":[{"key":"http.route","value":{"stringValue":"/pay"}}]}]}]}]}`))
	if err != nil || events[0].Service != "orders" || events[0].Endpoint != "/pay" || events[0].Timestamp != "1970-01-01T00:00:01Z" || events[0].Trace != "abc" {
		t.Fatal(events, err)
	}
}
