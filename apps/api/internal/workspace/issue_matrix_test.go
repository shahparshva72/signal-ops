package workspace_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"encoding/json"

	ghub "github.com/shahparshva72/signal-ops/apps/api/internal/integrations/github"
)

const (
	rawCanary = "RAW-PROVIDER-CANARY"
	keyCanary = "lin_api_CANARY-not-a-secret"
	teamA     = "11111111-aaaa-4aaa-8aaa-111111111111"
	teamB     = "22222222-bbbb-4bbb-8bbb-222222222222"
	linearOK  = `{"data":{"issueCreate":{"success":true,"issue":{"url":"https://linear.app/acme/issue/OPS-7/checkout"}}}}`
	githubURL = "https://github.com/team/service/issues/42"
	linearURL = "https://linear.app/acme/issue/OPS-7/checkout"
)

// issueFixture has one completed incident-level report and stands in for both trackers.
type issueFixture struct {
	*incidentFixture
	mu             sync.Mutex
	respond        func(r *http.Request, body string) (*http.Response, error)
	stray          []string
	github, linear atomic.Int32
	requests       atomic.Int32
	src            string
	incident       string
	anchor         string
	url            string
	run            string
	path           string
}

func reply(code int, body string) (*http.Response, error) {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
}

func newIssueFixture(t *testing.T) *issueFixture {
	t.Helper()
	f := &issueFixture{incidentFixture: newIncidentFixture(t)}
	f.src = f.source("generic")
	f.send(f.src, "checkout exception", day(11), map[string]any{"service": "checkout", "endpoint": "/checkout", "environment": "production"})
	f.incident = f.incidentOf("checkout exception")
	f.anchor = f.scalar(`SELECT id::text FROM signals WHERE title='checkout exception'`)
	f.url = f.root + "/signals/" + f.anchor + "/investigations?incident=" + f.incident
	f.run = f.investigate(f.owner, f.url)
	f.path = f.root + "/investigations/" + f.run + "/issues"
	client := f.h.auth.GitHub.HTTP
	original := client.Transport
	if original == nil {
		original = http.DefaultTransport
	}
	client.Transport = issueTransport(func(r *http.Request) (*http.Response, error) {
		linear := r.URL.Host == "api.linear.app"
		if !linear && !strings.HasSuffix(r.URL.Path, "/issues") {
			if !strings.HasPrefix(f.h.mock.server.URL, "http://"+r.URL.Host) {
				f.mu.Lock()
				f.stray = append(f.stray, r.URL.String())
				f.mu.Unlock()
				return nil, errors.New("unexpected destination")
			}
			return original.RoundTrip(r)
		}
		raw, _ := io.ReadAll(r.Body)
		body := string(raw)
		if linear {
			f.linear.Add(1)
			if r.URL.String() != "https://api.linear.app/graphql" || r.Header.Get("Authorization") != keyCanary || strings.Contains(body, keyCanary) {
				t.Error("linear request")
			}
		} else {
			f.github.Add(1)
			if r.URL.Path != "/repos/team/service/issues" || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") || strings.Contains(r.Header.Get("Authorization"), keyCanary) {
				t.Error("github request")
			}
		}
		f.mu.Lock()
		respond := f.respond
		f.mu.Unlock()
		if respond != nil {
			return respond(r, body)
		}
		if linear {
			return reply(200, linearOK)
		}
		return reply(201, `{"number":42}`)
	})
	return f
}

func (f *issueFixture) answer(respond func(r *http.Request, body string) (*http.Response, error)) {
	f.mu.Lock()
	f.respond = respond
	f.mu.Unlock()
}

func (f *issueFixture) investigate(client *sessionClient, url string) string {
	f.t.Helper()
	if r := client.request("POST", url, ""); r.Code != 202 {
		f.t.Fatal("investigate", r.Code, r.Body.String())
	}
	process(f.t, f.worker, &scriptedAgent{})
	view := viewOf(f.t, client, url)
	if len(view.History) == 0 || view.History[0].Status != "completed" {
		f.t.Fatal("investigation did not complete")
	}
	return view.History[0].ID
}

func githubIssue(title string) string {
	return fmt.Sprintf(`{"approved":true,"provider":"github","title":%q,"body":"Reviewed draft","destination":"team/service"}`, title)
}

func linearIssue(team string) string {
	return fmt.Sprintf(`{"approved":true,"provider":"linear","title":"Timeout","body":"Reviewed draft","destination":%q,"key":%q}`, team, keyCanary)
}

// publish returns the status, error code and link, and fails on any leaked provider detail.
func (f *issueFixture) publish(client *sessionClient, path, body string) (int, string, string) {
	f.t.Helper()
	// The API limits requests per client address; this matrix would exhaust one.
	from := *client
	n := f.requests.Add(1)
	from.addr = fmt.Sprintf("10.9.%d.%d:1000", n/250, n%250+1)
	r := from.request("POST", path, body)
	if strings.Contains(r.Body.String(), rawCanary) || strings.Contains(r.Body.String(), keyCanary) {
		f.t.Fatal("provider detail or key in the response:", r.Body.String())
	}
	var out struct{ URL, Error string }
	_ = json.Unmarshal(r.Body.Bytes(), &out)
	return r.Code, out.Error, out.URL
}

func (f *issueFixture) state() string {
	return f.scalar(`SELECT coalesce(string_agg(provider||' '||destination||' '||coalesce(url,'pending'),', ' ORDER BY provider,destination),'') FROM issue_publications WHERE workspace_id=$1`, f.ws)
}

func (f *issueFixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.worker.TestDatabase().Exec(context.Background(), query, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *issueFixture) audits(action string) string {
	return f.scalar(`SELECT count(*)::text FROM workspace_audit_events WHERE workspace_id=$1 AND event_type=$2`, f.ws, action)
}

func TestIssueProviderOutcomes(t *testing.T) {
	f := newIssueFixture(t)
	fixed := func(code int, body string) func(*http.Request, string) (*http.Response, error) {
		return func(*http.Request, string) (*http.Response, error) { return reply(code, body) }
	}
	failing := func(err error) func(*http.Request, string) (*http.Response, error) {
		return func(*http.Request, string) (*http.Response, error) { return nil, err }
	}
	problem := `{"message":"` + rawCanary + `","errors":[{"message":"` + rawCanary + `"}]}`
	const published, refused, unknown = 201, 422, 502
	cases := []struct {
		name, provider string
		respond        func(*http.Request, string) (*http.Response, error)
		want           int
	}{
		{"created", "github", fixed(201, `{"number":42,"html_url":"https://evil.example/`+rawCanary+`"}`), published},
		{"bad request", "github", fixed(400, problem), refused},
		{"unauthorized", "github", fixed(401, problem), refused},
		{"forbidden", "github", fixed(403, problem), refused},
		{"repository unavailable", "github", fixed(404, problem), refused},
		{"issues disabled", "github", fixed(410, problem), refused},
		{"validation failed", "github", fixed(422, problem), refused},
		{"rate limited", "github", fixed(429, problem), refused},
		{"request timeout status", "github", fixed(408, problem), unknown},
		{"server error", "github", fixed(500, problem), unknown},
		{"bad gateway", "github", fixed(502, problem), unknown},
		{"redirect", "github", func(*http.Request, string) (*http.Response, error) {
			r, _ := reply(302, "")
			r.Header.Set("Location", "https://evil.example/collect")
			return r, nil
		}, unknown},
		{"invalid JSON", "github", fixed(201, `<html>`+rawCanary), unknown},
		{"missing number", "github", fixed(201, `{"id":7}`), unknown},
		{"accepted but not created", "github", fixed(202, `{"number":42}`), unknown},
		{"timeout", "github", failing(context.DeadlineExceeded), unknown},
		{"interrupted", "github", failing(errors.New("connection reset: " + rawCanary)), unknown},

		{"created", "linear", fixed(200, linearOK), published},
		{"unauthorized", "linear", fixed(401, `{"errors":[{"message":"`+rawCanary+`","extensions":{"code":"AUTHENTICATION_ERROR"}}]}`), refused},
		{"invalid team", "linear", fixed(400, problem), refused},
		{"insufficient permissions", "linear", fixed(403, problem), refused},
		{"rate limited", "linear", fixed(429, problem), refused},
		{"unknown team as a user error with success status", "linear", fixed(200, `{"errors":[{"message":"`+rawCanary+`","extensions":{"code":"INPUT_ERROR","userError":true}}],"data":null}`), refused},
		{"mixed errors with success status", "linear", fixed(200, `{"errors":[{"extensions":{"userError":true}},{"message":"internal"}],"data":null}`), unknown},
		{"errors with success status", "linear", fixed(200, `{"errors":[{"message":"`+rawCanary+`"}],"data":null}`), unknown},
		{"errors beside an issue", "linear", fixed(200, `{"errors":[{"message":"x"}],"data":{"issueCreate":{"success":true,"issue":{"url":"`+linearURL+`"}}}}`), unknown},
		{"unsuccessful", "linear", fixed(200, `{"data":{"issueCreate":{"success":false,"issue":null}}}`), unknown},
		{"missing issue", "linear", fixed(200, `{"data":{"issueCreate":{"success":true}}}`), unknown},
		{"missing link", "linear", fixed(200, `{"data":{"issueCreate":{"success":true,"issue":{}}}}`), unknown},
		{"plain HTTP link", "linear", fixed(200, strings.Replace(linearOK, "https://", "http://", 1)), unknown},
		{"foreign link", "linear", fixed(200, strings.Replace(linearOK, "linear.app", "linear.app.evil.example", 1)), unknown},
		{"link with credentials", "linear", fixed(200, strings.Replace(linearOK, "https://", "https://user:pass@", 1)), unknown},
		{"script link", "linear", fixed(200, `{"data":{"issueCreate":{"success":true,"issue":{"url":"javascript:alert(1)//linear.app/issue/"}}}}`), unknown},
		{"partial response", "linear", fixed(200, `{"data":{"issueCreate":{"succ`), unknown},
		{"server error", "linear", fixed(500, problem), unknown},
		{"timeout", "linear", failing(context.DeadlineExceeded), unknown},
	}
	for _, tc := range cases {
		t.Run(tc.provider+"/"+tc.name, func(t *testing.T) {
			f.exec(`DELETE FROM issue_publications WHERE workspace_id=$1`, f.ws)
			f.github.Store(0)
			f.linear.Store(0)
			f.answer(tc.respond)
			body, calls, row, link := githubIssue("Timeout"), &f.github, "github team/service ", githubURL
			if tc.provider == "linear" {
				body, calls, row, link = linearIssue(teamA), &f.linear, "linear "+teamA+" ", linearURL
			}
			code, failure, got := f.publish(f.owner, f.path, body)
			if code != tc.want {
				t.Fatalf("status %d (%s), want %d", code, failure, tc.want)
			}
			// A second identical submission must never reach the tracker unless the first was refused.
			again, _, repeated := f.publish(f.owner, f.path, body)
			switch tc.want {
			case published:
				if got != link || f.state() != row+link || again != 200 || repeated != link || calls.Load() != 1 {
					t.Fatal(got, f.state(), again, calls.Load())
				}
			case refused:
				if failure != "issue_rejected" || again != refused || f.state() != "" || calls.Load() != 2 {
					t.Fatal(failure, again, f.state(), calls.Load())
				}
			case unknown:
				if failure != "issue_uncertain" || again != 409 || f.state() != row+"pending" || calls.Load() != 1 {
					t.Fatal(failure, again, f.state(), calls.Load())
				}
			}
		})
	}
	if len(f.stray) != 0 {
		t.Fatal("followed a redirect or contacted another host:", f.stray)
	}
	if n := f.scalar(`SELECT count(*)::text FROM workspace_audit_events WHERE workspace_id=$1 AND (metadata::text LIKE '%CANARY%' OR metadata::text LIKE '%Reviewed draft%')`, f.ws); n != "0" {
		t.Fatal("audit metadata holds provider details, the key or the draft")
	}
	if f.scalar(`SELECT count(*)::text FROM workspace_audit_events WHERE workspace_id=$1 AND event_type='issue_published' AND metadata ? 'url'`, f.ws) != "0" {
		t.Fatal("publication link in shared audit metadata")
	}
}

func TestIssueValidationAndAccess(t *testing.T) {
	f := newIssueFixture(t)
	edit := func(base string, change map[string]any) string {
		var m map[string]any
		_ = json.Unmarshal([]byte(base), &m)
		for k, v := range change {
			if v == nil {
				delete(m, k)
			} else {
				m[k] = v
			}
		}
		out, _ := json.Marshal(m)
		return string(out)
	}
	gh, li := githubIssue("Timeout"), linearIssue(teamA)
	type fields = map[string]any
	for name, body := range map[string]string{
		"not approved":         edit(gh, fields{"approved": false}),
		"approval missing":     edit(gh, fields{"approved": nil}),
		"approval as text":     edit(gh, fields{"approved": "true"}),
		"empty title":          edit(gh, fields{"title": ""}),
		"blank title":          edit(gh, fields{"title": " \t "}),
		"multiline title":      edit(gh, fields{"title": "a\nb"}),
		"oversized title":      edit(gh, fields{"title": strings.Repeat("a", 513)}),
		"empty body":           edit(gh, fields{"body": ""}),
		"blank body":           edit(gh, fields{"body": "\n \n"}),
		"oversized body":       edit(gh, fields{"body": strings.Repeat("a", 12001)}),
		"oversized multibyte":  edit(gh, fields{"body": strings.Repeat("é", 6001)}),
		"unknown provider":     edit(gh, fields{"provider": "jira"}),
		"URL as repository":    edit(gh, fields{"destination": "https://evil.example/x"}),
		"path in repository":   edit(gh, fields{"destination": "team/service/../../x"}),
		"key sent to GitHub":   edit(gh, fields{"key": keyCanary}),
		"team is not a UUID":   edit(li, fields{"destination": "ENG"}),
		"URL as team":          edit(li, fields{"destination": "https://evil.example"}),
		"missing key":          edit(li, fields{"key": ""}),
		"blank key":            edit(li, fields{"key": "  "}),
		"header injection key": edit(li, fields{"key": "k\r\nX-Other: 1"}),
		"endpoint override":    edit(li, fields{"endpoint": "https://evil.example/graphql"}),
		"not an object":        `[]`,
	} {
		if code, _, _ := f.publish(f.owner, f.path, body); code != 400 {
			t.Fatalf("%s: %d", name, code)
		}
	}
	if code, failure, _ := f.publish(f.owner, f.path, edit(gh, fields{"destination": "team/other"})); code != 403 {
		t.Fatal("another repository:", code, failure)
	}
	// Outside the workspace, below manager, or not the requester.
	member, admin, outsider := f.h.login("member"), f.h.login("admin"), f.h.login("other")
	addMember(t, f.owner, f.ws, "member", "member", 201)
	addMember(t, f.owner, f.ws, "admin", "admin", 201)
	elsewhere := createWorkspace(t, outsider, "Elsewhere")
	for name, got := range map[string]int{
		"member":                 member.request("POST", f.path, gh).Code,
		"member release":         member.request("DELETE", f.path, `{"provider":"github","destination":"team/service","confirmed":true}`).Code,
		"outsider":               outsider.request("POST", f.path, gh).Code,
		"outsider release":       outsider.request("DELETE", f.path, `{"provider":"github","destination":"team/service","confirmed":true}`).Code,
		"another workspace":      outsider.request("POST", "/api/workspaces/"+elsewhere.ID+"/investigations/"+f.run+"/issues", gh).Code,
		"another manager":        admin.request("POST", f.path, gh).Code,
		"no CSRF token":          f.owner.requestCSRF("POST", f.path, gh, false).Code,
		"malformed run":          f.owner.request("POST", f.root+"/investigations/nope/issues", gh).Code,
		"unknown run":            f.owner.request("POST", f.root+"/investigations/"+teamA+"/issues", gh).Code,
		"signed out":             f.h.serve(httptest.NewRequest("POST", f.path, strings.NewReader(gh))).Code,
		"foreign origin":         f.crossOrigin(gh, "https://evil.example", f.owner.csrf).Code,
		"another session's CSRF": f.crossOrigin(gh, f.h.baseURL, admin.csrf).Code,
	} {
		want := map[string]int{"member": 403, "member release": 403, "outsider": 404, "outsider release": 404, "another workspace": 404, "another manager": 404,
			"no CSRF token": 403, "malformed run": 400, "unknown run": 404, "signed out": 401, "foreign origin": 403, "another session's CSRF": 403}[name]
		if got != want {
			t.Fatalf("%s: %d, want %d", name, got, want)
		}
	}
	// Only a finished report can be published.
	for _, status := range []string{"queued", "running", "failed"} {
		f.exec(`UPDATE investigations SET status=$2,report=NULL,failure=CASE WHEN $2='failed' THEN 'timeout' END,finished_at=CASE WHEN $2='failed' THEN now() END WHERE id=$1`, f.run, status)
		if code, failure, _ := f.publish(f.owner, f.path, gh); code != 404 || failure != "issue_missing" {
			t.Fatal(status, code, failure)
		}
	}
	f.exec(`UPDATE investigations SET status='completed',failure=NULL,finished_at=now(),report=$2 WHERE id=$1`, f.run, goodReport)
	// A workspace role is not repository access: GitHub is asked every time.
	f.h.mock.setRepositories(42)
	if code, _, _ := f.publish(f.owner, f.path, gh); code != 403 {
		t.Fatal("revoked GitHub access:", code)
	}
	if code, _, _ := f.publish(f.owner, f.path, li); code != 403 {
		t.Fatal("revoked GitHub access still reached Linear:", code)
	}
	f.h.mock.setRepositories(42, ghub.Repository{ID: 99, FullName: "team/renamed"})
	if code, _, _ := f.publish(f.owner, f.path, gh); code != 403 {
		t.Fatal("renamed repository:", code)
	}
	f.h.mock.setRepositories(42, ghub.Repository{ID: 99, FullName: "team/service"})
	if f.github.Load()+f.linear.Load() != 0 || f.state() != "" || f.audits("issue_requested") != "0" {
		t.Fatal("a refused request reached a tracker or left a reservation", f.github.Load(), f.linear.Load(), f.state())
	}
	// Size limits are in bytes and inclusive.
	if code, _, _ := f.publish(f.owner, f.path, edit(li, fields{"title": strings.Repeat("a", 512), "body": strings.Repeat("é", 6000)})); code != 201 {
		t.Fatal("largest allowed draft:", code)
	}
	// A report whose signal left the incident no longer speaks for it.
	f.send(f.src, "second member", day(11), map[string]any{"service": "checkout", "endpoint": "/checkout", "environment": "production"})
	if f.incidentOf("second member") != f.incident {
		t.Fatal("fixture grouping")
	}
	if code, _ := f.edit(fmt.Sprintf(`{"action":"split","id":%q,"signal":%q}`, f.incident, f.anchor)); code != 200 {
		t.Fatal("split", code)
	}
	if code, failure, _ := f.publish(f.owner, f.path, gh); code != 409 || failure != "issue_missing" || f.github.Load() != 0 {
		t.Fatal("stale incident membership:", code, failure)
	}
}

func (f *issueFixture) crossOrigin(body, origin, csrf string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", f.path, strings.NewReader(body))
	r.RemoteAddr = f.owner.addr
	r.AddCookie(f.owner.cookie)
	r.Header.Set("Origin", origin)
	r.Header.Set("X-CSRF-Token", csrf)
	return f.h.serve(r)
}

func TestIssueDeduplicationScopes(t *testing.T) {
	f := newIssueFixture(t)
	gh := githubIssue("Timeout")
	if code, _, link := f.publish(f.owner, f.path, gh); code != 201 || link != githubURL {
		t.Fatal(code, link)
	}
	// The same destination again, also with other text, returns the saved link.
	for _, body := range []string{gh, githubIssue("A different title")} {
		if code, _, link := f.publish(f.owner, f.path, body); code != 200 || link != githubURL || f.github.Load() != 1 {
			t.Fatal(code, link, f.github.Load())
		}
	}
	// Linear teams and GitHub are separate destinations of the same incident.
	for _, team := range []string{teamA, teamB, teamA} {
		if code, _, link := f.publish(f.owner, f.path, linearIssue(team)); code/100 != 2 || link != linearURL {
			t.Fatal(team, code)
		}
	}
	if f.linear.Load() != 2 {
		t.Fatal("linear creates:", f.linear.Load())
	}
	// A newer report of the same incident shares its scope.
	second := f.investigate(f.owner, f.url)
	if code, _, link := f.publish(f.owner, f.root+"/investigations/"+second+"/issues", gh); code != 200 || link != githubURL || f.github.Load() != 1 {
		t.Fatal("second report:", code, link)
	}
	// The signal itself is a separate scope from its incident.
	single := f.investigate(f.owner, f.root+"/signals/"+f.anchor+"/investigations")
	if code, _, _ := f.publish(f.owner, f.root+"/investigations/"+single+"/issues", gh); code != 201 || f.github.Load() != 2 {
		t.Fatal("signal scope:", code, f.github.Load())
	}
	// Another manager cannot publish the incident there again, and does not get the link.
	admin := f.h.login("admin")
	addMember(t, f.owner, f.ws, "admin", "admin", 201)
	theirs := f.investigate(admin, f.url)
	r := admin.request("POST", f.root+"/investigations/"+theirs+"/issues", gh)
	if r.Code != 409 || responseError(r) != "issue_reserved" || strings.Contains(r.Body.String(), "issues/42") || f.github.Load() != 2 {
		t.Fatal("another manager:", r.Code, r.Body.String())
	}
	var mine, others struct {
		Issues []struct {
			Provider, Destination string
			URL                   *string
			Pending               bool
		}
	}
	_ = json.Unmarshal(f.owner.request("GET", f.url, "").Body.Bytes(), &mine)
	_ = json.Unmarshal(admin.request("GET", f.url, "").Body.Bytes(), &others)
	if len(mine.Issues) != 3 || mine.Issues[0].URL == nil || *mine.Issues[0].URL != githubURL || mine.Issues[0].Pending {
		t.Fatalf("publisher's view: %+v", mine.Issues)
	}
	if len(others.Issues) != 3 || others.Issues[0].URL != nil || others.Issues[0].Destination != "team/service" {
		t.Fatalf("another manager's view: %+v", others.Issues)
	}
	// Older publication events included the private link.
	f.exec(`UPDATE workspace_audit_events SET metadata=metadata || jsonb_build_object('url',$2::text) WHERE workspace_id=$1 AND event_type='issue_published'`, f.ws, linearURL)
	audit := admin.request("GET", f.root+"/audit-events?limit=100", "")
	if audit.Code != 200 || !strings.Contains(audit.Body.String(), "issue_published") || strings.Contains(audit.Body.String(), linearURL) {
		t.Fatal("legacy publication audit visibility", audit.Code, audit.Body.String())
	}
	// The same repository in another workspace is unrelated.
	other := createWorkspace(t, f.owner, "Second")
	root := "/api/workspaces/" + other.ID
	if r := f.owner.request("POST", root+"/repositories", `{"repository_id":99,"installation_id":42}`); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	signal, err := f.worker.SeedTestIncident(context.Background(), other.ID)
	if err != nil {
		t.Fatal(err)
	}
	url := root + "/signals/" + signal + "/investigations"
	if r := f.owner.request("PUT", url, settings); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	foreign := f.investigate(f.owner, url)
	for path, want := range map[string]int{root + "/investigations/" + f.run + "/issues": 404, f.root + "/investigations/" + foreign + "/issues": 404, root + "/investigations/" + foreign + "/issues": 201} {
		if code, _, _ := f.publish(f.owner, path, gh); code != want {
			t.Fatal(path, code)
		}
	}
	if f.github.Load() != 3 || f.scalar(`SELECT count(*)::text FROM issue_publications WHERE workspace_id=$1`, other.ID) != "1" || strings.Count(f.state(), "github team/service") != 2 {
		t.Fatal("workspace scopes:", f.github.Load(), f.state())
	}
}

func TestIssueRacesAndRecovery(t *testing.T) {
	gh := githubIssue("Timeout")
	only := func(t *testing.T, codes []int, calls int32) {
		t.Helper()
		created := 0
		for _, c := range codes {
			if c == 201 {
				created++
			} else if c != 200 && c != 409 {
				t.Fatal(codes)
			}
		}
		if created != 1 || calls != 1 {
			t.Fatal(codes, calls)
		}
	}
	t.Run("twenty submissions create one issue", func(t *testing.T) {
		f := newIssueFixture(t)
		only(t, concurrentRequests(20, func(int) (int, string) { c, e, _ := f.publish(f.owner, f.path, gh); return c, e }), f.github.Load())
		if f.state() != "github team/service "+githubURL || f.audits("issue_requested") != "1" || f.audits("issue_published") != "1" {
			t.Fatal(f.state(), f.audits("issue_requested"), f.audits("issue_published"))
		}
	})
	t.Run("two managers and two trackers at once", func(t *testing.T) {
		f := newIssueFixture(t)
		admin := f.h.login("admin")
		addMember(t, f.owner, f.ws, "admin", "admin", 201)
		theirs := f.root + "/investigations/" + f.investigate(admin, f.url) + "/issues"
		codes := concurrentRequests(24, func(i int) (int, string) {
			client, path, body := f.owner, f.path, gh
			if i%2 == 1 {
				client, path = admin, theirs
			}
			if i%3 == 0 {
				body = linearIssue(teamA)
			}
			c, e, _ := f.publish(client, path, body)
			return c, e
		})
		for _, c := range codes {
			if c != 201 && c != 200 && c != 409 {
				t.Fatal(codes)
			}
		}
		if f.github.Load() != 1 || f.linear.Load() != 1 || strings.Contains(f.state(), "pending") || strings.Count(f.state(), "https://") != 2 {
			t.Fatal(codes, f.github.Load(), f.linear.Load(), f.state())
		}
	})
	t.Run("lost response blocks retries until a manager releases it", func(t *testing.T) {
		f := newIssueFixture(t)
		f.answer(func(*http.Request, string) (*http.Response, error) { return nil, errors.New("response lost") })
		release := `{"provider":"github","destination":"team/service","confirmed":true}`
		for _, want := range []int{502, 409, 409} {
			if code, _, _ := f.publish(f.owner, f.path, gh); code != want || f.github.Load() != 1 {
				t.Fatal("blind retry:", code, f.github.Load())
			}
		}
		if r := f.owner.request("DELETE", f.path, release); r.Code != 409 || responseError(r) != "issue_not_pending" {
			t.Fatal("released a request that may still be in flight:", r.Code)
		}
		f.exec(`UPDATE issue_publications SET created_at=now()-interval '3 minutes' WHERE workspace_id=$1`, f.ws)
		admin := f.h.login("admin")
		addMember(t, f.owner, f.ws, "admin", "admin", 201)
		for name, r := range map[string]*httptest.ResponseRecorder{
			"unconfirmed":         f.owner.request("DELETE", f.path, strings.Replace(release, "true", "false", 1)),
			"another destination": f.owner.request("DELETE", f.path, strings.Replace(release, "github", "linear", 1)),
			"another's report":    admin.request("DELETE", f.path, release),
			"no CSRF token":       f.owner.requestCSRF("DELETE", f.path, release, false),
		} {
			if r.Code/100 == 2 || f.state() != "github team/service pending" {
				t.Fatal(name, r.Code, f.state())
			}
		}
		f.h.mock.setRepositories(42)
		if r := f.owner.request("DELETE", f.path, release); r.Code != 403 || f.state() != "github team/service pending" || f.audits("issue_released") != "0" {
			t.Fatal("release after revocation", r.Code, f.state())
		}
		f.h.mock.setRepositories(42, ghub.Repository{ID: 99, FullName: "team/service"})
		if r := f.owner.request("DELETE", f.path, release); r.Code != 200 || f.state() != "" || f.audits("issue_released") != "1" {
			t.Fatal("release:", r.Code, f.state())
		}
		f.answer(nil)
		if code, _, link := f.publish(f.owner, f.path, gh); code != 201 || link != githubURL {
			t.Fatal("after release:", code)
		}
		f.exec(`UPDATE issue_publications SET created_at=now()-interval '3 minutes' WHERE workspace_id=$1`, f.ws)
		if r := f.owner.request("DELETE", f.path, release); r.Code != 409 || f.state() != "github team/service "+githubURL {
			t.Fatal("released a published issue:", r.Code)
		}
	})
	t.Run("a reservation left by a crash is never retried", func(t *testing.T) {
		f := newIssueFixture(t)
		f.exec(`INSERT INTO issue_publications(workspace_id,repository_id,subject,provider,destination) VALUES($1,99,$2,'github','team/service')`, f.ws, f.incident)
		if code, failure, _ := f.publish(f.owner, f.path, gh); code != 409 || failure != "issue_reserved" || f.github.Load() != 0 {
			t.Fatal(code, failure, f.github.Load())
		}
	})
	t.Run("a refusal frees the destination", func(t *testing.T) {
		f := newIssueFixture(t)
		f.answer(func(*http.Request, string) (*http.Response, error) { return reply(403, rawCanary) })
		if code, _, _ := f.publish(f.owner, f.path, gh); code != 422 || f.state() != "" || f.audits("issue_rejected") != "1" {
			t.Fatal(code, f.state())
		}
		f.answer(nil)
		if code, _, _ := f.publish(f.owner, f.path, gh); code != 201 {
			t.Fatal(code)
		}
	})
	// Each change below lands while the tracker is answering.
	during := func(name string, change func(f *issueFixture), check func(t *testing.T, f *issueFixture, code int, link string)) {
		t.Run(name, func(t *testing.T) {
			f := newIssueFixture(t)
			f.send(f.src, "unrelated incident", day(11), map[string]any{"service": "billing", "environment": "production"})
			f.answer(func(*http.Request, string) (*http.Response, error) {
				change(f)
				return reply(201, `{"number":42}`)
			})
			code, _, link := f.publish(f.owner, f.path, gh)
			check(t, f, code, link)
		})
	}
	saved := func(t *testing.T, f *issueFixture, code int, link string) {
		t.Helper()
		if code != 201 || link != githubURL || f.state() != "github team/service "+githubURL || f.audits("issue_published") != "1" {
			t.Fatal(code, link, f.state())
		}
	}
	merge := func(f *issueFixture) {
		if code, failure := f.edit(fmt.Sprintf(`{"action":"merge","id":%q,"target":%q}`, f.incident, f.incidentOf("unrelated incident"))); code != 200 {
			f.t.Error("merge", code, failure)
		}
	}
	during("incident merged away", merge, func(t *testing.T, f *issueFixture, code int, link string) {
		saved(t, f, code, link)
		// The same report now belongs to the merged incident and must not go out twice.
		if f.scalar(`SELECT subject::text FROM issue_publications WHERE workspace_id=$1`, f.ws) != f.incidentOf("unrelated incident") {
			t.Fatal("the publication stayed with the deleted incident")
		}
		if code, _, link := f.publish(f.owner, f.path, gh); code != 200 || link != githubURL || f.github.Load() != 1 {
			t.Fatal("published again after the merge:", code, f.github.Load())
		}
	})
	during("signal split out", func(f *issueFixture) {
		f.send(f.src, "second member", day(11), map[string]any{"service": "checkout", "endpoint": "/checkout", "environment": "production"})
		if code, _ := f.edit(fmt.Sprintf(`{"action":"split","id":%q,"signal":%q}`, f.incident, f.anchor)); code != 200 {
			f.t.Error("split", code)
		}
	}, saved)
	during("incident resolved", func(f *issueFixture) {
		if code, _ := f.edit(fmt.Sprintf(`{"action":"status","id":%q,"status":"resolved"}`, f.incident)); code != 200 {
			f.t.Error("status", code)
		}
	}, saved)
	during("source removed", func(f *issueFixture) {
		if r := f.owner.request("DELETE", f.root+"/sources/"+f.src, ""); r.Code/100 != 2 {
			f.t.Error("delete source", r.Code)
		}
	}, saved)
	during("repository disconnected", func(f *issueFixture) {
		if r := f.owner.request("DELETE", f.root+"/repositories/99", ""); r.Code/100 != 2 {
			f.t.Error("disconnect", r.Code)
		}
	}, func(t *testing.T, f *issueFixture, code int, link string) {
		if code != 201 || link != githubURL {
			t.Fatal(code, link)
		}
	})
	during("workspace deleted", func(f *issueFixture) {
		slug := f.scalar(`SELECT slug FROM workspaces WHERE id=$1`, f.ws)
		if r := f.owner.request("DELETE", f.root+"/", fmt.Sprintf(`{"confirm_slug":%q}`, slug)); r.Code/100 != 2 {
			f.t.Error("delete workspace", r.Code, r.Body.String())
		}
	}, func(t *testing.T, f *issueFixture, code int, link string) {
		// The issue exists, so its link is still handed over; nothing is left to record it against.
		if code != 201 || link != githubURL || f.scalar(`SELECT count(*)::text FROM issue_publications`) != "0" {
			t.Fatal(code, link)
		}
	})
	during("reservation row lost", func(f *issueFixture) {
		f.exec(`UPDATE issue_publications SET destination='team/gone' WHERE workspace_id=$1`, f.ws)
	}, func(t *testing.T, f *issueFixture, code int, link string) {
		if code != 201 || link != githubURL {
			t.Fatal("a confirmed link was withheld:", code)
		}
	})
	t.Run("publisher removed meanwhile", func(t *testing.T) {
		f := newIssueFixture(t)
		admin := f.h.login("admin")
		addMember(t, f.owner, f.ws, "admin", "admin", 201)
		theirs := f.root + "/investigations/" + f.investigate(admin, f.url) + "/issues"
		id := f.scalar(`SELECT user_id::text FROM auth_identities WHERE provider_login='admin'`)
		f.answer(func(*http.Request, string) (*http.Response, error) {
			if r := f.owner.request("DELETE", f.root+"/members/"+id, ""); r.Code/100 != 2 {
				t.Error("remove member", r.Code)
			}
			return reply(201, `{"number":42}`)
		})
		code, _, link := f.publish(admin, theirs, gh)
		saved(t, f, code, link)
		if code, _, _ := f.publish(admin, theirs, gh); code != 404 {
			t.Fatal("a removed member could still read the link:", code)
		}
	})
	t.Run("merged incidents keep earlier publications", func(t *testing.T) {
		f := newIssueFixture(t)
		f.send(f.src, "unrelated incident", day(11), map[string]any{"service": "billing", "environment": "production"})
		if code, _, _ := f.publish(f.owner, f.path, gh); code != 201 {
			t.Fatal(code)
		}
		merge(f)
		target := f.incidentOf("unrelated incident")
		again := f.investigate(f.owner, f.root+"/signals/"+f.anchor+"/investigations?incident="+target)
		for _, path := range []string{f.path, f.root + "/investigations/" + again + "/issues"} {
			if code, _, link := f.publish(f.owner, path, gh); code != 200 || link != githubURL || f.github.Load() != 1 {
				t.Fatal("published again after the merge:", code, f.github.Load())
			}
		}
	})
}

func TestWorkspaceWithIncidentsCanBeDeleted(t *testing.T) {
	f := newIssueFixture(t)
	if code, _, _ := f.publish(f.owner, f.path, githubIssue("Timeout")); code != 201 {
		t.Fatal(code)
	}
	slug := f.scalar(`SELECT slug FROM workspaces WHERE id=$1`, f.ws)
	if r := f.owner.request("DELETE", f.root+"/", fmt.Sprintf(`{"confirm_slug":%q}`, slug)); r.Code != 204 {
		t.Fatal(r.Code, r.Body.String())
	}
	if n := f.scalar(`SELECT ((SELECT count(*) FROM incidents)+(SELECT count(*) FROM signals)+(SELECT count(*) FROM issue_publications))::text`); n != "0" {
		t.Fatal("rows left behind:", n)
	}
}

func TestLinearDestinationCase(t *testing.T) {
	f := newIssueFixture(t)
	upper := strings.ToUpper(teamA)
	f.answer(func(_ *http.Request, body string) (*http.Response, error) {
		if !strings.Contains(body, teamA) {
			t.Error("team UUID was not normalized")
		}
		return reply(200, linearOK)
	})
	if code, _, link := f.publish(f.owner, f.path, linearIssue(upper)); code != 201 || link != linearURL || f.state() != "linear "+teamA+" "+linearURL {
		t.Fatal(code, f.state())
	}
	for _, stored := range []string{teamA, upper} {
		f.exec(`UPDATE issue_publications SET destination=$2 WHERE workspace_id=$1`, f.ws, stored)
		if code, _, link := f.publish(f.owner, f.path, linearIssue(teamA)); code != 200 || link != linearURL || f.linear.Load() != 1 {
			t.Fatal("duplicate publication", code, f.linear.Load())
		}
	}
	f.exec(`UPDATE issue_publications SET url=NULL,created_at=now()-interval '3 minutes' WHERE workspace_id=$1`, f.ws)
	release := fmt.Sprintf(`{"provider":"linear","destination":%q,"confirmed":true}`, strings.ToUpper(teamA[:12])+teamA[12:])
	if r := f.owner.request("DELETE", f.path, release); r.Code != 200 || f.state() != "" {
		t.Fatal("mixed-case recovery", r.Code, f.state())
	}
}
