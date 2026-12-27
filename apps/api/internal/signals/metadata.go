package signals

import (
	"strings"
	"time"
	"unicode"
)

// Only these normalized fields cross the provider boundary.
type Metadata struct {
	Service     string            `json:"service,omitempty"`
	Environment string            `json:"environment,omitempty"`
	Release     string            `json:"release,omitempty"`
	Trace       string            `json:"trace_id,omitempty"`
	Endpoint    string            `json:"endpoint,omitempty"`
	Error       string            `json:"error_type,omitempty"`
	Attributes  map[string]string `json:"attributes,omitempty"`
}

func (e *Event) normalize() bool {
	if len(e.Attributes) > 12 {
		return false
	}
	for k, v := range e.Attributes {
		if k == "" || len(k) > 48 || len(v) > 128 || strings.IndexFunc(k+v, unicode.IsControl) >= 0 {
			return false
		}
	}
	e.Endpoint, _, _ = strings.Cut(e.Endpoint, "?")
	e.Endpoint, _, _ = strings.Cut(e.Endpoint, "#")
	for _, v := range []*string{&e.Service, &e.Environment, &e.Release, &e.Trace, &e.Endpoint, &e.Error} {
		*v = strings.TrimSpace(*v)
		if len(*v) > 256 || strings.IndexFunc(*v, unicode.IsControl) >= 0 {
			return false
		}
	}
	if e.Timestamp != "" {
		t, err := time.Parse(time.RFC3339Nano, e.Timestamp)
		if err != nil || t.Year() < 1 {
			return false
		}
	}
	return true
}

func eventTime(value string) string {
	if _, err := time.Parse(time.RFC3339Nano, value); err != nil {
		return ""
	}
	return value
}

func labels(m map[string]string) Metadata {
	return Metadata{Service: m["service"], Environment: m["environment"], Release: m["release"], Trace: m["trace_id"], Endpoint: m["endpoint"], Error: m["error_type"]}
}
