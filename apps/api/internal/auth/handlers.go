package auth

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/shahparshva72/signal-ops/apps/api/internal/integrations/github"
	"github.com/shahparshva72/signal-ops/apps/api/internal/respond"
	"golang.org/x/oauth2"
	"golang.org/x/time/rate"
)

type Handler struct {
	Config    Config
	Store     Store
	GitHub    *github.Client
	OnWebhook func(context.Context, pgx.Tx, github.Event) error
	traffic   *clientLimiter
}

type sessionKey struct{}

func New(c Config, db Database) *Handler {
	return &Handler{Config: c, Store: Store{DB: db}, GitHub: github.New(c.ClientID, c.ClientSecret, c.BaseURL+"/api/auth/github/callback"), traffic: newClientLimiter(20, 60)}
}

func (h *Handler) Routes() http.Handler {
	r := chi.NewRouter()
	// Limits are per client address. A shared bucket would let one client lock
	// everyone out of sign-in and make GitHub's revocation webhooks fail.
	login := newClientLimiter(rate.Every(time.Second), 10)
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			next.ServeHTTP(w, r)
		})
	})
	r.Use(h.RateLimit)
	r.Post("/github/webhook", h.webhook)
	r.Get("/config", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"enabled": h.Config.Enabled()})
	})
	r.Group(func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !h.Config.Enabled() {
					fail(w, 503, "authentication_not_configured")
					return
				}
				next.ServeHTTP(w, r)
			})
		})
		r.Use(login.middleware(h.Config.ProxyHops))
		r.Get("/github/start", h.start)
		r.Get("/github/callback", h.callback)
	})
	r.Group(func(r chi.Router) {
		r.Use(h.RequireSession, h.CSRF)
		r.Get("/me", h.me)
		r.Post("/logout", h.logout)
		r.Post("/logout-all", h.logoutAll)
		r.Get("/sessions", h.sessions)
		r.Delete("/sessions/{id}", h.revokeSession)
		r.Get("/github/install", h.install)
		r.Get("/github/installations", h.installations)
		r.Get("/github/repositories", h.repositories)
		r.Put("/github/repositories/{id}", h.selectRepository)
		r.Delete("/github/repositories/{id}", h.deselectRepository)
	})
	return r
}

var writeJSON, fail = respond.JSON, respond.Error

func (h *Handler) cookie(w http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: h.Config.Secure, SameSite: http.SameSiteLaxMode, MaxAge: maxAge})
}

func (h *Handler) start(w http.ResponseWriter, r *http.Request) {
	state, binding, verifier := randomToken(), randomToken(), oauth2.GenerateVerifier()
	encrypted, err := seal(h.Config.Key, "oauth-verifier", verifier)
	if err != nil {
		fail(w, 500, "authentication_failed")
		return
	}
	if err := h.Store.saveAttempt(r.Context(), state, binding, encrypted); err != nil {
		fail(w, 503, "database_unavailable")
		return
	}
	h.cookie(w, h.Config.flowCookie(), binding, 600)
	http.Redirect(w, r, h.GitHub.OAuth.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier)), http.StatusFound)
}

func (h *Handler) callback(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(h.Config.flowCookie())
	h.cookie(w, h.Config.flowCookie(), "", -1)
	reject := func() { http.Redirect(w, r, h.Config.BaseURL+"/?auth_error=login_failed", http.StatusSeeOther) }
	if err != nil || len(cookie.Value) != 43 || len(r.URL.Query().Get("state")) != 43 {
		reject()
		return
	}
	encrypted, err := h.Store.consumeAttempt(r.Context(), r.URL.Query().Get("state"), cookie.Value)
	if err != nil {
		reject()
		return
	}
	completed := false
	defer func() {
		if !completed {
			_ = audit(r.Context(), h.Store.DB, nil, "login_failed")
		}
	}()
	if r.URL.Query().Get("error") != "" || r.URL.Query().Get("code") == "" {
		reject()
		return
	}
	verifier, err := unseal(h.Config.Key, "oauth-verifier", encrypted)
	if err != nil {
		reject()
		return
	}
	token, err := h.GitHub.OAuth.Exchange(h.GitHub.OAuthContext(r.Context()), r.URL.Query().Get("code"), oauth2.VerifierOption(verifier))
	if err != nil || token.AccessToken == "" {
		reject()
		return
	}
	profile, err := h.GitHub.User(r.Context(), token.AccessToken)
	if err != nil {
		reject()
		return
	}
	if !h.Config.OpenRegistration && !h.Config.AllowedIDs[profile.ID] {
		reject()
		return
	}
	if profile.Name == "" {
		profile.Name = profile.Login
	}
	data, err := json.Marshal(token)
	if err != nil {
		reject()
		return
	}
	credential, err := seal(h.Config.Key, "github-token", string(data))
	if err != nil {
		reject()
		return
	}
	session := randomToken()
	previous := ""
	if cookie, err := r.Cookie(h.Config.sessionCookie()); err == nil {
		previous = hashToken(cookie.Value)
	}
	if _, err := h.Store.login(r.Context(), profile, credential, hashToken(session), previous, h.Config); err != nil {
		reject()
		return
	}
	completed = true
	h.cookie(w, h.Config.sessionCookie(), session, int(h.Config.AbsoluteTTL.Seconds()))
	http.Redirect(w, r, h.Config.BaseURL+"/", http.StatusSeeOther)
}

func (h *Handler) RequireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		cookie, err := r.Cookie(h.Config.sessionCookie())
		if err != nil || len(cookie.Value) != 43 || !h.Config.Enabled() {
			fail(w, 401, "unauthorized")
			return
		}
		session, err := h.Store.session(r.Context(), hashToken(cookie.Value), h.Config.IdleTTL)
		if errors.Is(err, pgx.ErrNoRows) {
			h.cookie(w, h.Config.sessionCookie(), "", -1)
			fail(w, 401, "unauthorized")
			return
		}
		if err != nil {
			fail(w, 503, "database_unavailable")
			return
		}
		if !h.Config.OpenRegistration && !h.Config.AllowedIDs[session.User.GitHubID] {
			fail(w, 403, "access_denied")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionKey{}, session)))
	})
}

func (h *Handler) CSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			cookie, err := r.Cookie(h.Config.sessionCookie())
			if err != nil || r.Header.Get("Origin") != h.Config.BaseURL || !hmac.Equal([]byte(r.Header.Get("X-CSRF-Token")), []byte(csrfToken(h.Config.Key, cookie.Value))) {
				fail(w, 403, "csrf_failed")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func current(r *http.Request) Session { return r.Context().Value(sessionKey{}).(Session) }

func CurrentUser(ctx context.Context) (User, bool) {
	session, ok := ctx.Value(sessionKey{}).(Session)
	return session.User, ok
}

func (h *Handler) GitHubToken(ctx context.Context, userID string) (string, error) {
	return h.Store.githubToken(ctx, userID, h.Config, h.GitHub)
}

func (h *Handler) Authenticated(next http.Handler) http.Handler {
	return h.RequireSession(h.CSRF(next))
}

func (h *Handler) RateLimit(next http.Handler) http.Handler {
	return h.traffic.middleware(h.Config.ProxyHops)(next)
}

func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	cookie, _ := r.Cookie(h.Config.sessionCookie())
	writeJSON(w, 200, map[string]any{"user": current(r).User, "csrf_token": csrfToken(h.Config.Key, cookie.Value)})
}
func (h *Handler) logout(w http.ResponseWriter, r *http.Request)    { h.revoke(w, r, current(r).ID, true) }
func (h *Handler) logoutAll(w http.ResponseWriter, r *http.Request) { h.revoke(w, r, "", true) }
func (h *Handler) revokeSession(w http.ResponseWriter, r *http.Request) {
	h.revoke(w, r, chi.URLParam(r, "id"), chi.URLParam(r, "id") == current(r).ID)
}
func (h *Handler) revoke(w http.ResponseWriter, r *http.Request, id string, clear bool) {
	if err := h.Store.revoke(r.Context(), current(r).User.ID, id); err != nil {
		fail(w, 503, "database_unavailable")
		return
	}
	if clear {
		h.cookie(w, h.Config.sessionCookie(), "", -1)
	}
	w.WriteHeader(http.StatusNoContent)
}
func (h *Handler) sessions(w http.ResponseWriter, r *http.Request) {
	result, err := h.Store.sessions(r.Context(), current(r).User.ID, current(r).ID)
	if err != nil {
		fail(w, 503, "database_unavailable")
		return
	}
	writeJSON(w, 200, result)
}
func (h *Handler) install(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "https://github.com/apps/"+h.Config.AppSlug+"/installations/new", http.StatusFound)
}
func WriteGitHubError(w http.ResponseWriter, err error) {
	if errors.Is(err, github.ErrReauthorize) {
		fail(w, 409, "github_reauthorization_required")
		return
	}
	if errors.Is(err, github.ErrForbidden) {
		fail(w, 403, "github_access_denied")
		return
	}
	fail(w, 502, "github_unavailable")
}
func (h *Handler) installations(w http.ResponseWriter, r *http.Request) {
	token, err := h.Store.githubToken(r.Context(), current(r).User.ID, h.Config, h.GitHub)
	if err != nil {
		WriteGitHubError(w, err)
		return
	}
	result, err := h.GitHub.Installations(r.Context(), token)
	if err != nil {
		WriteGitHubError(w, err)
		return
	}
	writeJSON(w, 200, result)
}
func installationID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.URL.Query().Get("installation_id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("invalid installation")
	}
	return id, nil
}
func (h *Handler) repositories(w http.ResponseWriter, r *http.Request) {
	id, err := installationID(r)
	if err != nil {
		fail(w, 400, "invalid_installation")
		return
	}
	token, err := h.Store.githubToken(r.Context(), current(r).User.ID, h.Config, h.GitHub)
	if err != nil {
		WriteGitHubError(w, err)
		return
	}
	result, err := h.GitHub.Repositories(r.Context(), token, id)
	if err != nil {
		WriteGitHubError(w, err)
		return
	}
	selected, err := h.Store.selections(r.Context(), current(r).User.ID)
	if err != nil {
		fail(w, 503, "database_unavailable")
		return
	}
	for i := range result {
		result[i].Selected = selected[result[i].ID]
	}
	writeJSON(w, 200, result)
}
func (h *Handler) selectRepository(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		fail(w, 400, "invalid_repository")
		return
	}
	var body struct {
		InstallationID int64 `json:"installation_id"`
	}
	if respond.Decode(w, r, &body) != nil || body.InstallationID <= 0 {
		fail(w, 400, "invalid_request")
		return
	}
	token, err := h.Store.githubToken(r.Context(), current(r).User.ID, h.Config, h.GitHub)
	if err != nil {
		WriteGitHubError(w, err)
		return
	}
	repos, err := h.GitHub.Repositories(r.Context(), token, body.InstallationID)
	if err != nil {
		WriteGitHubError(w, err)
		return
	}
	for _, repo := range repos {
		if repo.ID != id {
			continue
		}
		if err := h.Store.selectRepository(r.Context(), current(r).User.ID, repo); err != nil {
			fail(w, 503, "database_unavailable")
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	fail(w, 403, "repository_not_accessible")
}
func (h *Handler) deselectRepository(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		fail(w, 400, "invalid_repository")
		return
	}
	if err := h.Store.deselectRepository(r.Context(), current(r).User.ID, id); err != nil {
		fail(w, 503, "database_unavailable")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
