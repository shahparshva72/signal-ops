// Package signals converts provider-specific deliveries into small, stable events.
// Adapters have no database access and cannot choose a workspace or repository.
package signals

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode"
)

type Event struct {
	Metadata
	Timestamp   string `json:"timestamp,omitempty"`
	ID          string `json:"id"`
	Title       string `json:"title"`
	Severity    string `json:"severity"`
	Fingerprint string `json:"fingerprint"`
}

type Adapter struct {
	Verify func(http.Header, []byte, []byte) bool
	Decode func(string, []byte) ([]Event, error)
}

var adapters = map[string]Adapter{
	"sentry":  {signed, sentry},
	"grafana": {bearer, grafana},
	"posthog": {bearer, posthog},
	"otlp":    {bearer, logs},
	"mcp":     {bearer, generic},
	"generic": {bearer, generic},
}

func Lookup(kind string) (Adapter, bool) {
	a, ok := adapters[kind]
	return a, ok
}

func signed(headers http.Header, body, secret []byte) bool {
	got, err := hex.DecodeString(headers.Get("Sentry-Hook-Signature"))
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	return err == nil && hmac.Equal(got, mac.Sum(nil))
}

func bearer(headers http.Header, _ []byte, secret []byte) bool {
	token, ok := strings.CutPrefix(headers.Get("Authorization"), "Bearer ")
	return ok && hmac.Equal([]byte(token), secret)
}

var invalid = errors.New("invalid delivery")

// Prepare validates a whole batch before any receipt is recorded.
func (a Adapter) Prepare(project string, body []byte) ([]Event, error) {
	events, err := a.Decode(project, body)
	if err != nil || len(events) == 0 || len(events) > 100 {
		return nil, invalid
	}
	for i := range events {
		e := &events[i]
		e.Title = strings.Join(strings.Fields(e.Title), " ")
		if !e.normalize() || e.Title == "" || len(e.Title) > 2048 || len(e.ID) > 512 || len(e.Fingerprint) > 512 ||
			strings.IndexFunc(e.Title+e.ID+e.Fingerprint, unicode.IsControl) >= 0 {
			return nil, invalid
		}
		if e.Fingerprint == "" {
			e.Fingerprint = strings.ToLower(e.Title)
		}
		if e.ID == "" {
			return nil, invalid
		}
		switch strings.ToLower(e.Severity) {
		case "fatal", "critical", "panic":
			e.Severity = "critical"
		case "error", "err":
			e.Severity = "error"
		case "warning", "warn":
			e.Severity = "warning"
		default:
			e.Severity = "info"
		}
	}
	return events, nil
}

func generic(_ string, body []byte) ([]Event, error) {
	var event Event
	if err := json.Unmarshal(body, &event); err != nil {
		return nil, err
	}
	if event.Severity == "" {
		event.Severity = logSeverity(event.Title)
	}
	return []Event{event}, nil
}
