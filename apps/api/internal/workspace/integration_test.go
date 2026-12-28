package workspace_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/shahparshva72/signal-ops/apps/api/internal/auth"
	"github.com/shahparshva72/signal-ops/apps/api/internal/httpapi"
	ghub "github.com/shahparshva72/signal-ops/apps/api/internal/integrations/github"
	"github.com/shahparshva72/signal-ops/apps/api/internal/testdb"
	"github.com/shahparshva72/signal-ops/apps/api/internal/workspace"
)

type mockUser struct {
	ID    int64
	Login string
	Name  string
}

type mockGitHub struct {
	mu            sync.Mutex
	users         map[string]mockUser
	logins        map[string]int64
	repositories  map[int64][]ghub.Repository
	statuses      map[int64]int
	refreshStatus int
	server        *httptest.Server
	authorization string
}

func newMockGitHub(t *testing.T) *mockGitHub {
	t.Helper()
	mock := &mockGitHub{
		users: map[string]mockUser{
			"owner":   {1001, "owner", "Owner"},
			"member":  {1002, "member", "Member"},
			"admin":   {1003, "admin", "Admin"},
			"other":   {1004, "other", "Other"},
			"renamed": {1005, "old-name", "Renamed"},
			"ghost":   {1006, "ghost", "Ghost"},
			"extra":   {1007, "extra", "Extra"},
		},
		logins:       make(map[string]int64),
		repositories: make(map[int64][]ghub.Repository),
		statuses:     make(map[int64]int),
	}
	for _, user := range mock.users {
		mock.logins[user.Login] = user.ID
	}
	mock.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mock.mu.Lock()
		defer mock.mu.Unlock()
		switch {
		case r.URL.Path == "/token":
			_ = r.ParseForm()
			if r.Form.Get("grant_type") == "refresh_token" {
				if mock.refreshStatus != 0 {
					w.WriteHeader(mock.refreshStatus)
					return
				}
				code := strings.TrimPrefix(r.Form.Get("refresh_token"), "refresh-")
				if _, ok := mock.users[code]; !ok {
					w.WriteHeader(401)
					return
				}
				_, _ = fmt.Fprintf(w, `{"access_token":"token-%s","refresh_token":"refresh-%s","token_type":"bearer","expires_in":28800}`, code, code)
				return
			}
			code := r.Form.Get("code")
			if _, ok := mock.users[code]; !ok {
				w.WriteHeader(401)
				return
			}
			_, _ = fmt.Fprintf(w, `{"access_token":"token-%s","refresh_token":"refresh-%s","token_type":"bearer","expires_in":-3600}`, code, code)
		case r.URL.Path == "/user":
			token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			code := strings.TrimPrefix(token, "token-")
			user, ok := mock.users[code]
			if !ok {
				w.WriteHeader(401)
				return
			}
			_ = json.NewEncoder(w).Encode(ghub.User{ID: user.ID, Login: user.Login, Name: user.Name})
		case strings.HasPrefix(r.URL.Path, "/users/"):
			login := strings.TrimPrefix(r.URL.Path, "/users/")
			id, ok := mock.logins[login]
			if !ok {
				w.WriteHeader(404)
				return
			}
			for _, user := range mock.users {
				if user.ID == id {
					_ = json.NewEncoder(w).Encode(ghub.User{ID: user.ID, Login: login, Name: user.Name})
					return
				}
			}
			w.WriteHeader(404)
		case strings.HasPrefix(r.URL.Path, "/user/installations/") && strings.HasSuffix(r.URL.Path, "/repositories"):
			var installation int64
			_, _ = fmt.Sscanf(strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/user/installations/"), "/repositories"), "%d", &installation)
			if status := mock.statuses[installation]; status != 0 {
				w.WriteHeader(status)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"repositories": mock.repositories[installation]})
		case r.URL.Path == "/repositories/99/commits/HEAD", r.URL.Path == "/repositories/98/commits/HEAD":
			_ = json.NewEncoder(w).Encode(map[string]string{"sha": strings.Repeat("a", 40)})
		case r.URL.Path == "/user/installations":
			_ = json.NewEncoder(w).Encode(map[string]any{"installations": []any{}})
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(mock.server.Close)
	return mock
}

func (m *mockGitHub) renameLogin(oldLogin, newLogin string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.logins[oldLogin]
	delete(m.logins, oldLogin)
	m.logins[newLogin] = id
}

func (m *mockGitHub) setRepositories(installation int64, repositories ...ghub.Repository) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.repositories[installation] = repositories
}

func (m *mockGitHub) setStatus(installation int64, status int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.statuses[installation] = status
}

func (m *mockGitHub) setRefreshStatus(status int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.refreshStatus = status
}

type testHarness struct {
	t       *testing.T
	tx      pgx.Tx
	router  http.Handler
	mock    *mockGitHub
	auth    *auth.Handler
	nextIP  atomic.Int64
	baseURL string
}

func testConfig() auth.Config {
	return auth.Config{BaseURL: "http://localhost:8080", ClientID: "test-client", ClientSecret: "test-secret", AppSlug: "signalops-test", Key: []byte("0123456789abcdef0123456789abcdef"), WebhookSecret: strings.Repeat("w", 32), OpenRegistration: true, IdleTTL: time.Hour, AbsoluteTTL: 24 * time.Hour}
}

func newTestHarness(t *testing.T) *testHarness {
	t.Helper()
	tx := testdb.Tx(t)
	return harnessForDB(t, tx)
}

func harnessForDB(t *testing.T, db auth.Database) *testHarness {
	t.Helper()
	mock := newMockGitHub(t)
	config := testConfig()
	authentication := auth.New(config, db)
	authentication.GitHub.APIBase = mock.server.URL
	authentication.GitHub.HTTP = mock.server.Client()
	authentication.GitHub.OAuth.Endpoint.TokenURL = mock.server.URL + "/token"
	workspaces := workspace.New(db, authentication)
	h := &testHarness{t: t, router: httpapi.Router(func(context.Context) error { return nil }, authentication, workspaces), mock: mock, auth: authentication, baseURL: config.BaseURL}
	if tx, ok := db.(pgx.Tx); ok {
		h.tx = tx
	}
	return h
}

type sessionClient struct {
	harness *testHarness
	user    mockUser
	cookie  *http.Cookie
	csrf    string
	addr    string
}

func (h *testHarness) serve(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.router.ServeHTTP(w, r)
	return w
}

func (h *testHarness) login(code string) *sessionClient {
	t := h.t
	t.Helper()
	start := httptest.NewRequest("GET", "/api/auth/github/start", nil)
	start.RemoteAddr = fmt.Sprintf("10.0.0.%d:1000", h.nextIP.Add(1))
	startResult := h.serve(start)
	if startResult.Code != 302 {
		t.Fatalf("start %s: %d %s", code, startResult.Code, startResult.Body.String())
	}
	redirect, err := url.Parse(startResult.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	var flow *http.Cookie
	for _, cookie := range startResult.Result().Cookies() {
		if cookie.Name == "signalops_oauth_dev" {
			flow = cookie
		}
	}
	callback := httptest.NewRequest("GET", "/api/auth/github/callback?code="+url.QueryEscape(code)+"&state="+url.QueryEscape(redirect.Query().Get("state")), nil)
	callback.RemoteAddr = start.RemoteAddr
	callback.AddCookie(flow)
	callbackResult := h.serve(callback)
	if callbackResult.Code != 303 {
		t.Fatalf("callback %s: %d %s", code, callbackResult.Code, callbackResult.Body.String())
	}
	var session *http.Cookie
	for _, cookie := range callbackResult.Result().Cookies() {
		if cookie.Name == "signalops_session_dev" {
			session = cookie
		}
	}
	if session == nil {
		t.Fatal("missing session cookie")
	}
	client := &sessionClient{harness: h, user: h.mock.users[code], cookie: session, addr: fmt.Sprintf("10.1.0.%d:1000", h.nextIP.Add(1))}
	me := client.request("GET", "/api/auth/me", "")
	if me.Code != 200 {
		t.Fatalf("me: %d %s", me.Code, me.Body.String())
	}
	var body struct {
		CSRF string `json:"csrf_token"`
	}
	if json.Unmarshal(me.Body.Bytes(), &body) != nil || body.CSRF == "" {
		t.Fatal("missing csrf token")
	}
	client.csrf = body.CSRF
	return client
}

func (c *sessionClient) request(method, path, body string) *httptest.ResponseRecorder {
	return c.requestCSRF(method, path, body, true)
}

func (c *sessionClient) requestCSRF(method, path, body string, withCSRF bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr = c.addr
	r.AddCookie(c.cookie)
	if withCSRF && method != "GET" && method != "HEAD" {
		r.Header.Set("Origin", c.harness.baseURL)
		r.Header.Set("X-CSRF-Token", c.csrf)
	}
	return c.harness.serve(r)
}

func responseError(w *httptest.ResponseRecorder) string {
	var body struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	return body.Error
}

func TestPersonalWorkspaceOnFirstLoginOnly(t *testing.T) {
	h := newTestHarness(t)
	client := h.login("owner")
	result := client.request("GET", "/api/workspaces", "")
	if result.Code != 200 {
		t.Fatalf("list: %d %s", result.Code, result.Body.String())
	}
	var body struct {
		Workspaces []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			Slug string `json:"slug"`
			Role string `json:"role"`
		} `json:"workspaces"`
		Active *string `json:"active_workspace_id"`
	}
	if err := json.Unmarshal(result.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Workspaces) != 1 || body.Workspaces[0].Name != "owner's workspace" || body.Workspaces[0].Slug != "owner" || body.Workspaces[0].Role != "owner" || body.Active == nil || *body.Active != body.Workspaces[0].ID {
		t.Fatalf("bad personal workspace response: %s", result.Body.String())
	}
	if strings.Contains(result.Body.String(), "token-owner") {
		t.Fatal("response leaks token")
	}
	h.login("owner")
	var users, workspaces int
	if err := h.tx.QueryRow(context.Background(), `SELECT count(*) FROM users`).Scan(&users); err != nil {
		t.Fatal(err)
	}
	if err := h.tx.QueryRow(context.Background(), `SELECT count(*) FROM workspaces`).Scan(&workspaces); err != nil {
		t.Fatal(err)
	}
	if users != 1 || workspaces != 1 {
		t.Fatalf("second login duplicated data: users=%d workspaces=%d", users, workspaces)
	}
	var firstLoginAudits int
	if err := h.tx.QueryRow(context.Background(), `SELECT count(*) FROM workspace_audit_events WHERE event_type='workspace_created' AND metadata->>'source'='first_login'`).Scan(&firstLoginAudits); err != nil || firstLoginAudits != 1 {
		t.Fatalf("first login audit source count %d: %v", firstLoginAudits, err)
	}
}

type workspaceSummary struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Slug        string `json:"slug"`
	Description string `json:"description"`
	Role        string `json:"role"`
}

func listWorkspaces(t *testing.T, client *sessionClient) ([]workspaceSummary, *string) {
	t.Helper()
	result := client.request("GET", "/api/workspaces", "")
	if result.Code != 200 {
		t.Fatalf("list workspaces: %d %s", result.Code, result.Body.String())
	}
	var body struct {
		Workspaces []workspaceSummary `json:"workspaces"`
		Active     *string            `json:"active_workspace_id"`
	}
	if err := json.Unmarshal(result.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.Workspaces, body.Active
}

func personalWorkspace(t *testing.T, client *sessionClient) workspaceSummary {
	t.Helper()
	workspaces, _ := listWorkspaces(t, client)
	for _, item := range workspaces {
		if item.Name == client.user.Login+"'s workspace" {
			return item
		}
	}
	t.Fatalf("personal workspace missing in %#v", workspaces)
	return workspaceSummary{}
}

func createWorkspace(t *testing.T, client *sessionClient, name string) workspaceSummary {
	t.Helper()
	result := client.request("POST", "/api/workspaces", `{"name":`+strconvQuote(name)+`,"description":"created"}`)
	if result.Code != 201 {
		t.Fatalf("create workspace: %d %s", result.Code, result.Body.String())
	}
	var created workspaceSummary
	if err := json.Unmarshal(result.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	return created
}

func strconvQuote(value string) string {
	data, _ := json.Marshal(value)
	return string(data)
}

func userIDForGitHub(t *testing.T, tx pgx.Tx, githubID int64) string {
	t.Helper()
	var id string
	if err := tx.QueryRow(context.Background(), `SELECT user_id::text FROM auth_identities WHERE provider_subject=$1`, githubID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}
