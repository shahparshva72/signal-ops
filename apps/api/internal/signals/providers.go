package signals

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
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
	return []Event{{digest(body), payload.Action + " · " + issue.Title, issue.Level, issue.ID.String()}}, nil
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
		id := a.Fingerprint + ":" + a.StartsAt + ":" + a.Status
		events = append(events, Event{id, a.Status + " · " + title, a.Labels["severity"], a.Fingerprint})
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
		UUID       string
		Event      string
		Properties struct {
			Type string `json:"$exception_type"`
		}
	}
	if err := json.Unmarshal(body, &event); err != nil {
		return nil, err
	}
	level := "info"
	if event.Event == "$exception" {
		level = "error"
	}
	return []Event{{event.UUID, strings.TrimSpace(event.Event + " " + event.Properties.Type), level, ""}}, nil
}

// A deliberately small OTLP/HTTP JSON logs subset. Attributes and stack
// traces are not persisted. Protobuf and compressed payloads are unsupported.
func logs(_ string, body []byte) ([]Event, error) {
	var payload struct {
		ResourceLogs []struct {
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
				}
				events = append(events, Event{digest(raw), record.Body.StringValue, level, ""})
			}
		}
	}
	return events, nil
}
