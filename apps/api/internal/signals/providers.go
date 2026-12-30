package signals

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func digest(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// Sentry Integration Platform issue webhooks. Match the configured project,
// even if one internal integration signs events for several projects.
func sentry(project string, body []byte) ([]Event, error) {
	var payload struct {
		Action string
		Data   struct {
			Issue struct {
				Metadata
				// Sentry's own issue metadata: the exception class of the latest event.
				Details struct{ Type string } `json:"metadata"`
				ID      json.Number
				Title   string
				Level   string
				Project struct {
					ID   json.Number
					Slug string
				}
			}
		}
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	issue := payload.Data.Issue
	if issue.ID == "" || payload.Action == "" || (project != issue.Project.ID.String() && project != issue.Project.Slug) {
		return nil, invalid
	}
	if issue.Error == "" {
		issue.Error = issue.Details.Type
	}
	if payload.Action == "resolved" || payload.Action == "ignored" || payload.Action == "assigned" {
		issue.Level = "info"
	}
	return []Event{{ID: digest(body), Title: payload.Action + " · " + issue.Title, Severity: issue.Level, Fingerprint: issue.ID.String(), Metadata: issue.Metadata}}, nil
}

func grafana(_ string, body []byte) ([]Event, error) {
	var payload struct {
		Alerts []struct {
			Fingerprint string
			Status      string
			StartsAt    string
			Labels      map[string]string
			Annotations map[string]string
		}
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	var events []Event
	for _, a := range payload.Alerts {
		title := a.Annotations["summary"]
		if title == "" {
			title = a.Labels["alertname"]
		}
		if a.Fingerprint == "" || a.StartsAt == "" || title == "" {
			return nil, invalid
		}
		level := a.Labels["severity"]
		if a.Status == "resolved" {
			level = "info"
		} else if a.Status == "firing" && level == "" {
			level = logSeverity(title)
		}
		id := a.Fingerprint + ":" + a.StartsAt + ":" + a.Status
		events = append(events, Event{ID: id, Title: a.Status + " · " + title, Severity: level, Fingerprint: a.Fingerprint, Metadata: labels(a.Labels), Timestamp: eventTime(a.StartsAt)})
	}
	return events, nil
}

// PostHog webhook destinations may wrap the event or send the event directly.
func posthog(_ string, body []byte) ([]Event, error) {
	var wrapper struct{ Event json.RawMessage }
	if err := json.Unmarshal(body, &wrapper); err != nil {
		return nil, err
	}
	if len(wrapper.Event) > 0 && wrapper.Event[0] == '{' {
		body = wrapper.Event
	}
	var event struct {
		Timestamp  string
		UUID       string
		Event      string
		Properties struct {
			Service, Environment, Release, Endpoint string
			Trace                                   string `json:"trace_id"`
			Type                                    string `json:"$exception_type"`
		}
	}
	if err := json.Unmarshal(body, &event); err != nil {
		return nil, err
	}
	level := "info"
	if event.Event == "$exception" {
		level = "error"
	}
	p := event.Properties
	return []Event{{ID: event.UUID, Title: strings.TrimSpace(event.Event + " " + p.Type), Severity: level, Metadata: Metadata{Error: p.Type, Service: p.Service, Environment: p.Environment, Release: p.Release, Endpoint: p.Endpoint, Trace: p.Trace}, Timestamp: eventTime(event.Timestamp)}}, nil
}

// A deliberately small OTLP/HTTP JSON logs subset. Unmapped attributes and stack
// traces are not persisted. Protobuf and compressed payloads are unsupported.
func logs(_ string, body []byte) ([]Event, error) {
	var payload struct {
		ResourceLogs []struct {
			Resource  struct{ Attributes []otelAttribute }
			ScopeLogs []struct {
				LogRecords []json.RawMessage
			}
		}
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	var events []Event
	for _, resource := range payload.ResourceLogs {
		for _, scope := range resource.ScopeLogs {
			for _, raw := range scope.LogRecords {
				var record struct {
					TraceID        string
					TimeUnixNano   json.Number
					Attributes     []otelAttribute
					SeverityText   string
					SeverityNumber int
					Body           struct{ StringValue string }
				}
				if err := json.Unmarshal(raw, &record); err != nil {
					return nil, err
				}
				level := record.SeverityText
				switch {
				case record.SeverityNumber >= 21:
					level = "critical"
				case record.SeverityNumber >= 17:
					level = "error"
				case record.SeverityNumber >= 13:
					level = "warning"
				case record.SeverityNumber == 0 && level == "":
					level = logSeverity(record.Body.StringValue)
				}
				meta := Metadata{Trace: record.TraceID}
				for _, kv := range append(resource.Resource.Attributes, record.Attributes...) {
					v := kv.Value.StringValue
					switch kv.Key {
					case "service.name":
						meta.Service = v
					case "deployment.environment", "deployment.environment.name":
						meta.Environment = v
					case "service.version":
						meta.Release = v
					case "http.route":
						meta.Endpoint = v
					case "exception.type":
						meta.Error = v
					}
				}
				if level == "" && record.SeverityNumber == 0 && meta.Error != "" {
					level = "error"
				}
				var timestamp string
				if ns, err := strconv.ParseInt(record.TimeUnixNano.String(), 10, 64); err == nil && ns > 0 {
					timestamp = time.Unix(0, ns).UTC().Format(time.RFC3339Nano)
				}
				events = append(events, Event{ID: digest(raw), Title: record.Body.StringValue, Severity: level, Metadata: meta, Timestamp: timestamp})
			}
		}
	}
	return events, nil
}

type otelAttribute struct {
	Key   string
	Value struct{ StringValue string }
}

// Infer severity only for unlabelled log records. Do not match ordinary prose
// such as "error rate recovered" or "no errors".
var panicLog = regexp.MustCompile(`(?i)^\s*(?:panic:|fatal:|fatal error:|\[fatal\])`)
var errorLog = regexp.MustCompile(`(?i)(?:^\s*(?:error:|\[error\]|unhandled exception\b|uncaught \w*error\b|traceback \(most recent call last\))|\blevel=(?:err|error)\b|\bHTTP(?:/[0-9.]+)? 5[0-9]{2}\b)`)

func logSeverity(message string) string {
	switch {
	case panicLog.MatchString(message):
		return "critical"
	case errorLog.MatchString(message):
		return "error"
	default:
		return ""
	}
}
