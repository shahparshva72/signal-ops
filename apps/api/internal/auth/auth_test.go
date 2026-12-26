package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testConfig() Config {
	return Config{BaseURL: "http://localhost:8080", ClientID: "test-client", ClientSecret: "test-secret", AppSlug: "signalops-test", Key: bytes.Repeat([]byte{1}, 32), WebhookSecret: strings.Repeat("w", 32), OpenRegistration: true, IdleTTL: time.Hour, AbsoluteTTL: 24 * time.Hour}
}

func TestConfig(t *testing.T) {
	for _, name := range []string{"APP_BASE_URL", "GITHUB_CLIENT_ID", "GITHUB_CLIENT_SECRET", "GITHUB_APP_SLUG", "AUTH_ENCRYPTION_KEY", "AUTH_REGISTRATION_MODE", "AUTH_ALLOWED_GITHUB_IDS", "GITHUB_WEBHOOK_SECRET", "AUTH_SESSION_IDLE_TTL", "AUTH_SESSION_ABSOLUTE_TTL", "TRUSTED_PROXY_HOPS"} {
		t.Setenv(name, "")
	}
	c, err := LoadConfig()
	if err != nil || c.Enabled() {
		t.Fatal("unconfigured auth must be disabled")
	}
	t.Setenv("APP_BASE_URL", "http://example.com")
	if _, err := LoadConfig(); err == nil {
		t.Fatal("remote HTTP accepted")
	}
	t.Setenv("APP_BASE_URL", "https://example.com")
	t.Setenv("GITHUB_CLIENT_ID", "test")
	if _, err := LoadConfig(); err == nil {
		t.Fatal("partial auth configuration accepted")
	}
	t.Setenv("GITHUB_CLIENT_SECRET", "secret")
	t.Setenv("GITHUB_APP_SLUG", "app")
	t.Setenv("AUTH_ENCRYPTION_KEY", strings.Repeat("01", 32))
	t.Setenv("GITHUB_WEBHOOK_SECRET", strings.Repeat("w", 32))
	c, err = LoadConfig()
	if err != nil || !c.Enabled() || !c.Secure || c.OpenRegistration {
		t.Fatalf("bad secure config: %v", err)
	}
	t.Setenv("AUTH_ALLOWED_GITHUB_IDS", "not-an-id")
	if _, err := LoadConfig(); err == nil {
		t.Fatal("invalid allowlist accepted")
	}
}

func TestCredentials(t *testing.T) {
	key := testConfig().Key
	encrypted, err := seal(key, "github-token", "secret-token")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(encrypted, "secret-token") {
		t.Fatal("plaintext stored")
	}
	plain, err := unseal(key, "github-token", encrypted)
	if err != nil || plain != "secret-token" {
		t.Fatal("round trip failed")
	}
	if _, err := unseal(key, "oauth-verifier", encrypted); err == nil {
		t.Fatal("cross-purpose ciphertext accepted")
	}
	if _, err := unseal(bytes.Repeat([]byte{2}, 32), "github-token", encrypted); err == nil {
		t.Fatal("wrong key accepted")
	}
}

func TestCSRF(t *testing.T) {
	h := New(testConfig(), nil)
	for _, tt := range []struct {
		name, origin, token string
		status              int
	}{
		{"valid", h.Config.BaseURL, csrfToken(h.Config.Key, "session"), 204},
		{"missing token", h.Config.BaseURL, "", 403},
		{"cross origin", "https://evil.example", csrfToken(h.Config.Key, "session"), 403},
		{"different session", h.Config.BaseURL, csrfToken(h.Config.Key, "other"), 403},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/logout", nil)
			r.AddCookie(&http.Cookie{Name: h.Config.sessionCookie(), Value: "session"})
			r.Header.Set("Origin", tt.origin)
			r.Header.Set("X-CSRF-Token", tt.token)
			w := httptest.NewRecorder()
			h.CSRF(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })).ServeHTTP(w, r)
			if w.Code != tt.status {
				t.Fatalf("got %d", w.Code)
			}
		})
	}
}

func TestAnonymousAndInvalidCallback(t *testing.T) {
	h := New(testConfig(), nil)
	for _, path := range []string{"/me", "/sessions", "/github/installations", "/github/repositories?installation_id=1"} {
		w := httptest.NewRecorder()
		h.Routes().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 401 {
			t.Fatalf("%s: got %d", path, w.Code)
		}
	}
	w := httptest.NewRecorder()
	h.Routes().ServeHTTP(w, httptest.NewRequest("GET", "/github/callback?code=private&state=wrong", nil))
	if w.Code != 303 || strings.Contains(w.Header().Get("Location"), "private") {
		t.Fatal("unsafe callback")
	}
}

func TestCookieFlags(t *testing.T) {
	c := testConfig()
	c.Secure = true
	h := New(c, nil)
	w := httptest.NewRecorder()
	h.cookie(w, c.sessionCookie(), randomToken(), 600)
	cookie := w.Result().Cookies()[0]
	if !cookie.Secure || !cookie.HttpOnly || cookie.Domain != "" || cookie.Path != "/" || cookie.SameSite != http.SameSiteLaxMode || !strings.HasPrefix(cookie.Name, "__Host-") {
		t.Fatal("insecure session cookie")
	}
}

func TestGitHubRepositoryAccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer user-token" {
			t.Error("missing user authorization")
		}
		if r.URL.Path != "/user/installations/42/repositories" {
			t.Error("wrong endpoint")
		}
		if r.URL.Query().Get("page") == "1" {
			repos := make([]Repository, 100)
			for i := range repos {
				repos[i] = Repository{ID: int64(i + 1), FullName: "owner/repository"}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"repositories": repos})
		} else {
			_, _ = w.Write([]byte(`{"repositories":[{"id":101,"full_name":"owner/final","private":true}]}`))
		}
	}))
	defer server.Close()
	g := NewGitHub(testConfig())
	g.APIBase = server.URL
	g.HTTP = server.Client()
	repos, err := g.repositories(context.Background(), "user-token", 42)
	if err != nil || len(repos) != 101 || repos[100].InstallationID != 42 || !repos[100].Private {
		t.Fatalf("pagination/access mapping failed: %v", err)
	}
}

func TestWebhookRejectsUnsignedBody(t *testing.T) {
	h := New(testConfig(), nil)
	w := httptest.NewRecorder()
	h.Routes().ServeHTTP(w, httptest.NewRequest("POST", "/github/webhook", strings.NewReader(`{"action":"revoked"}`)))
	if w.Code != 401 {
		t.Fatalf("unsigned webhook got %d", w.Code)
	}
}
