package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/shahparshva72/signal-ops/apps/api/migrations"
	"golang.org/x/oauth2"
)

func integrationStore(t *testing.T) Store {
	t.Helper()
	connection := os.Getenv("AUTH_TEST_DATABASE_URL")
	if connection == "" {
		t.Skip("set AUTH_TEST_DATABASE_URL for transaction-isolated PostgreSQL tests")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, connection)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(ctx) })
	schema := pgx.Identifier{"auth_test_" + hashToken(randomToken())[:16]}.Sanitize()
	if _, err := tx.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "SET LOCAL search_path TO "+schema); err != nil {
		t.Fatal(err)
	}
	sql, err := migrations.Files.ReadFile("000002_auth.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, string(sql)); err != nil {
		t.Fatal(err)
	}
	return Store{DB: tx}
}

func TestPostgresAuthFlow(t *testing.T) {
	store := integrationStore(t)
	ctx := context.Background()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/token":
			_ = r.ParseForm()
			if r.Form.Get("code_verifier") == "" || r.Form.Get("client_secret") != "test-secret" {
				t.Error("missing PKCE or client authentication")
			}
			_, _ = w.Write([]byte(`{"access_token":"github-user-secret","token_type":"bearer","refresh_token":"refresh-secret","expires_in":28800}`))
		case "/user":
			_, _ = w.Write([]byte(`{"id":123,"login":"operator","name":"Operator"}`))
		case "/user/installations/42/repositories":
			_, _ = w.Write([]byte(`{"repositories":[{"id":99,"full_name":"team/service","private":true}]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer provider.Close()
	h := New(testConfig(), store.DB)
	h.GitHub.APIBase = provider.URL
	h.GitHub.HTTP = provider.Client()
	h.GitHub.OAuth.Endpoint.TokenURL = provider.URL + "/token"
	router := h.Routes()
	request := func(method, path, body string, cookie *http.Cookie, csrf bool) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if cookie != nil {
			r.AddCookie(cookie)
			if csrf {
				r.Header.Set("Origin", h.Config.BaseURL)
				r.Header.Set("X-CSRF-Token", csrfToken(h.Config.Key, cookie.Value))
			}
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	login := func() *http.Cookie {
		t.Helper()
		start := request("GET", "/github/start", "", nil, false)
		if start.Code != 302 {
			t.Fatalf("start: %d", start.Code)
		}
		redirect, err := url.Parse(start.Header().Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		if redirect.Query().Get("code_challenge_method") != "S256" {
			t.Fatal("missing PKCE challenge")
		}
		state := redirect.Query().Get("state")
		binding := start.Result().Cookies()[0]
		callback := request("GET", "/github/callback?code=valid&state="+url.QueryEscape(state), "", binding, false)
		if callback.Code != 303 {
			t.Fatalf("callback: %d", callback.Code)
		}
		var session *http.Cookie
		for _, cookie := range callback.Result().Cookies() {
			if cookie.Name == h.Config.sessionCookie() {
				session = cookie
			}
		}
		if session == nil {
			t.Fatalf("no session on callback: %s", callback.Header().Get("Location"))
		}
		replay := request("GET", "/github/callback?code=valid&state="+url.QueryEscape(state), "", binding, false)
		if !strings.Contains(replay.Header().Get("Location"), "auth_error") {
			t.Fatal("replayed OAuth state accepted")
		}
		return session
	}
	cookie := login()
	if result := request("GET", "/me", "", cookie, false); result.Code != 200 || strings.Contains(result.Body.String(), "github-user-secret") {
		t.Fatalf("me: %d %s", result.Code, result.Body.String())
	}
	if result := request("PUT", "/github/repositories/99", `{"installation_id":42}`, cookie, false); result.Code != 403 {
		t.Fatal("mutation accepted without CSRF")
	}
	if result := request("PUT", "/github/repositories/999", `{"installation_id":42}`, cookie, true); result.Code != 403 {
		t.Fatalf("inaccessible repository accepted: %d", result.Code)
	}
	if result := request("PUT", "/github/repositories/99", `{"installation_id":42}`, cookie, true); result.Code != 204 {
		t.Fatalf("selection: %d %s", result.Code, result.Body.String())
	}
	if result := request("GET", "/github/repositories?installation_id=42", "", cookie, false); result.Code != 200 || !strings.Contains(result.Body.String(), `"selected":true`) {
		t.Fatal("selection not persisted")
	}
	var userID string
	if err := store.DB.QueryRow(ctx, `SELECT id::text FROM users`).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec(ctx, `UPDATE users SET status='disabled' WHERE id=$1`, userID); err != nil {
		t.Fatal(err)
	}
	if result := request("GET", "/me", "", cookie, false); result.Code != 401 {
		t.Fatal("disabled user accepted")
	}
	if _, err := store.DB.Exec(ctx, `UPDATE users SET status='active' WHERE id=$1`, userID); err != nil {
		t.Fatal(err)
	}
	if result := request("POST", "/logout", "", cookie, true); result.Code != 204 {
		t.Fatal("logout failed")
	}
	if result := request("GET", "/me", "", cookie, false); result.Code != 401 {
		t.Fatal("revoked session accepted")
	}
	cookie = login()
	var count int
	if err := store.DB.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&count); err != nil || count != 1 {
		t.Fatal("duplicate user created")
	}
	body := `{"action":"revoked","sender":{"id":123}}`
	mac := hmac.New(sha256.New, []byte(h.Config.WebhookSecret))
	mac.Write([]byte(body))
	for i := 0; i < 2; i++ {
		r := httptest.NewRequest("POST", "/github/webhook", strings.NewReader(body))
		r.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		r.Header.Set("X-GitHub-Event", "github_app_authorization")
		r.Header.Set("X-GitHub-Delivery", "12345678-1234-1234-1234-123456789012")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != 204 {
			t.Fatalf("webhook: %d %s", w.Code, w.Body.String())
		}
	}
	if result := request("GET", "/me", "", cookie, false); result.Code != 401 {
		t.Fatal("webhook did not revoke session")
	}
}

func TestPostgresAttemptBindingAndExpiry(t *testing.T) {
	store := integrationStore(t)
	ctx := context.Background()
	if err := store.saveAttempt(ctx, "state", "binding", "encrypted"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.consumeAttempt(ctx, "state", "wrong"); err == nil {
		t.Fatal("wrong browser binding accepted")
	}
	if _, err := store.consumeAttempt(ctx, "state", "binding"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.consumeAttempt(ctx, "state", "binding"); err == nil {
		t.Fatal("replayed state accepted")
	}
	if err := store.saveAttempt(ctx, "expired", "binding", "encrypted"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec(ctx, `UPDATE oauth_login_attempts SET expires_at=now()-interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.consumeAttempt(ctx, "expired", "binding"); err == nil {
		t.Fatal("expired state accepted")
	}
	if err := store.Cleanup(ctx); err != nil {
		t.Fatal(fmt.Errorf("cleanup: %w", err))
	}
}

func TestPostgresTokenRefreshAndSessionIsolation(t *testing.T) {
	store := integrationStore(t)
	ctx := context.Background()
	c := testConfig()
	data, err := json.Marshal(&oauth2.Token{AccessToken: "old", RefreshToken: "old-refresh", TokenType: "bearer", Expiry: time.Now().Add(-time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	encrypted, err := seal(c.Key, "github-token", string(data))
	if err != nil {
		t.Fatal(err)
	}
	a, err := store.login(ctx, GitHubUser{ID: 1, Login: "alice", Name: "Alice"}, encrypted, hashToken("alice-session"), "", c)
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.login(ctx, GitHubUser{ID: 2, Login: "bob", Name: "Bob"}, encrypted, hashToken("bob-session"), "", c)
	if err != nil {
		t.Fatal(err)
	}
	alice, err := store.session(ctx, hashToken("alice-session"), c.IdleTTL)
	if err != nil {
		t.Fatal(err)
	}
	bob, err := store.session(ctx, hashToken("bob-session"), c.IdleTTL)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.revoke(ctx, a.ID, bob.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.session(ctx, hashToken("bob-session"), c.IdleTTL); err != nil {
		t.Fatal("cross-user session revocation")
	}
	if _, err := store.DB.Exec(ctx, `UPDATE sessions SET idle_expires_at=now()-interval '1 minute' WHERE id=$1`, alice.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.session(ctx, hashToken("alice-session"), c.IdleTTL); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("expired idle session accepted")
	}
	calls := 0
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "old-refresh" {
			t.Error("incorrect refresh request")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"new","refresh_token":"rotated-refresh","token_type":"bearer","expires_in":28800}`))
	}))
	defer provider.Close()
	g := NewGitHub(c)
	g.HTTP = provider.Client()
	g.OAuth.Endpoint.TokenURL = provider.URL
	for i := 0; i < 2; i++ {
		token, err := store.githubToken(ctx, b.ID, c, g)
		if err != nil || token != "new" {
			t.Fatalf("refresh: %v", err)
		}
	}
	if calls != 1 {
		t.Fatal("persisted credentials were not reused")
	}
	var stored string
	if err := store.DB.QueryRow(ctx, `SELECT token_encrypted FROM github_credentials WHERE user_id=$1`, b.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	plain, err := unseal(c.Key, "github-token", stored)
	if err != nil || !strings.Contains(plain, "rotated-refresh") {
		t.Fatal("rotated refresh token not saved")
	}
}
