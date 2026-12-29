package workspace_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

type issueTransport func(*http.Request) (*http.Response, error)

func (f issueTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestIssuePublication(t *testing.T) {
	h, worker, owner, ws, url := enabledInvestigation(t, 10)
	if r := owner.request("POST", url, ""); r.Code != 202 {
		t.Fatal(r.Code)
	}
	process(t, worker, &scriptedAgent{})
	id := viewOf(t, owner, url).History[0].ID
	path := "/api/workspaces/" + ws + "/investigations/" + id + "/issues"
	admin := h.login("admin")
	addMember(t, owner, ws, "admin", "admin", 201)
	const github = `{"approved":true,"provider":"github","title":"Timeout","body":"Reviewed draft","destination":"team/service"}`
	const linear = `{"approved":true,"provider":"linear","title":"Timeout","body":"Reviewed draft","destination":"12345678-abcd-1234-5678-123456789012","key":"dummy-private"}`
	var gh, li atomic.Int32
	client := h.auth.GitHub.HTTP
	original := client.Transport
	if original == nil {
		original = http.DefaultTransport
	}
	client.Transport = issueTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != "POST" || r.URL.Path == "/token" {
			return original.RoundTrip(r)
		}
		b, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(b), "Reviewed draft") || strings.Contains(string(b), "dummy-private") {
			t.Error("payload")
		}
		code, body := 201, `{"number":42}`
		switch r.URL.Path {
		case "/repos/team/service/issues":
			if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
				t.Error("github auth")
			}
			gh.Add(1)
		case "/graphql":
			if r.URL.Host != "api.linear.app" || r.Header.Get("Authorization") != "dummy-private" || !strings.Contains(string(b), "issueCreate") {
				t.Error("linear request")
			}
			code = 200
			body = `{"data":{"issueCreate":{"success":true,"issue":{"url":"https://linear.app/example/issue/OPS-1"}}}}`
			switch li.Add(1) {
			case 1:
				code = 401
			case 3:
				return nil, fmt.Errorf("lost response")
			}
		default:
			t.Error("unexpected request")
			return nil, fmt.Errorf("unexpected")
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})
	if r := admin.request("POST", path, github); r.Code != 404 {
		t.Fatal("private report", r.Code)
	}
	if r := owner.requestCSRF("POST", path, github, false); r.Code != 403 {
		t.Fatal("csrf")
	}
	for body, want := range map[string]int{strings.Replace(github, "true", "false", 1): 400, strings.Replace(github, "team/service", "team/other", 1): 403} {
		if r := owner.request("POST", path, body); r.Code != want {
			t.Fatal(r.Code)
		}
	}
	codes := concurrentRequests(5, func(int) (int, string) {
		r := owner.request("POST", path, github)
		return r.Code, r.Body.String()
	})
	for _, c := range codes {
		if c != 201 && c != 200 && c != 409 {
			t.Fatal(codes)
		}
	}
	r := owner.request("POST", path, github)
	var link struct{ URL string }
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &link) != nil || link.URL != "https://github.com/team/service/issues/42" || gh.Load() != 1 {
		t.Fatal(codes, r.Body.String(), gh.Load())
	}
	for _, want := range []int{422, 201, 200} {
		r := owner.request("POST", path, linear)
		if r.Code != want || strings.Contains(r.Body.String(), "dummy-private") {
			t.Fatal("linear", r.Code)
		}
	}
	for _, want := range []int{502, 409} {
		if r := owner.request("POST", path, strings.Replace(linear, "12345678-", "12345679-", 1)); r.Code != want {
			t.Fatal("ambiguous failure", r.Code)
		}
	}
	if li.Load() != 3 {
		t.Fatal("unexpected retries")
	}
	var count int
	if err := worker.TestDatabase().QueryRow(context.Background(), `SELECT count(*) FROM workspace_audit_events WHERE workspace_id=$1 AND metadata::text LIKE '%dummy-private%'`, ws).Scan(&count); err != nil || count != 0 {
		t.Fatal("audit", err)
	}
	h.mock.setRepositories(42)
	if r := owner.request("POST", path, github); r.Code != 403 {
		t.Fatal("revoked", r.Code)
	}
}

func TestAutomaticLinearSources(t *testing.T) {
	for _, tc := range []struct {
		kind string
		all  bool
		want int32
	}{
		{"sentry", false, 1}, {"grafana", false, 0}, {"grafana", true, 1}, {"otlp", true, 1}, {"mcp", true, 1},
	} {
		t.Run(fmt.Sprintf("%s/all=%t", tc.kind, tc.all), func(t *testing.T) { testAutomaticLinear(t, tc.kind, tc.all, tc.want) })
	}
}

func testAutomaticLinear(t *testing.T, kind string, all bool, want int32) {
	h, worker, owner, ws, url := enabledInvestigation(t, 10)
	ctx := context.Background()
	db := worker.TestDatabase()
	config := strings.Replace(settings, `"daily":2`, `"daily":2,"watch":"error","linear_key":"dummy-private","linear_team":"12345678-abcd-1234-5678-123456789012"`, 1)
	if all {
		config = strings.Replace(config, `"watch"`, `"linear_all":true,"watch"`, 1)
	}
	if r := owner.request("PUT", url, config); r.Code != 200 {
		t.Fatal(r.Code)
	}
	if strings.Contains(owner.request("GET", url, "").Body.String(), "dummy-private") {
		t.Fatal("key exposed")
	}
	for _, q := range []string{
		`UPDATE workspace_members SET joined_at=now()-interval '2 hours' WHERE workspace_id=$1`,
		`UPDATE workspace_repositories SET watch_since=now()-interval '1 hour' WHERE workspace_id=$1`,
		fmt.Sprintf(`UPDATE signal_sources SET kind='%s' WHERE workspace_id=$1`, kind),
		`WITH i AS (INSERT INTO incidents(workspace_id) VALUES($1) RETURNING id) UPDATE signals SET incident_id=i.id,severity='error' FROM i WHERE workspace_id=$1`,
	} {
		if _, err := db.Exec(ctx, q, ws); err != nil {
			t.Fatal(err)
		}
	}
	var calls atomic.Int32
	client := h.auth.GitHub.HTTP
	original := client.Transport
	if original == nil {
		original = http.DefaultTransport
	}
	client.Transport = issueTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.linear.app" {
			return original.RoundTrip(r)
		}
		calls.Add(1)
		b, _ := io.ReadAll(r.Body)
		if r.Header.Get("Authorization") != "dummy-private" || !strings.Contains(string(b), "Suggested fix") {
			t.Error("invalid publication")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":{"issueCreate":{"success":true,"issue":{"url":"https://linear.app/example/issue/OPS-1"}}}}`)), Header: http.Header{}}, nil
	})
	if err := worker.ScanTestWatch(ctx); err != nil {
		t.Fatal(err)
	}
	process(t, worker, &scriptedAgent{})
	if err := worker.ScanTestWatch(ctx); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != want {
		t.Fatal("publication count", calls.Load(), "want", want)
	}
}
