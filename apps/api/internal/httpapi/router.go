package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/shahparshva72/signal-ops/apps/api/internal/auth"
	"github.com/shahparshva72/signal-ops/apps/api/internal/respond"
	"github.com/shahparshva72/signal-ops/apps/api/internal/workspace"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

type CheckDatabase func(context.Context) error

func Router(check CheckDatabase, authentication *auth.Handler, workspaces *workspace.Handler) http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID, middleware.Recoverer)
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			response := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			defer func() { slog.Info("http request", "method", r.Method, "path", r.URL.Path, "status", response.Status()) }()
			next.ServeHTTP(response, r)
		})
	})
	r.Use(middleware.Timeout(30 * time.Second))
	r.Post("/api/ingest/{sourceID}", authentication.RateLimit(http.HandlerFunc(workspaces.Ingest)).ServeHTTP)
	r.Put("/api/auth/active-workspace", authentication.RateLimit(authentication.Authenticated(http.HandlerFunc(workspaces.SetActive))).ServeHTTP)
	r.Mount("/api/auth", authentication.Routes())
	r.Mount("/api/workspaces", authentication.RateLimit(authentication.Authenticated(workspaces.Routes())))
	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	r.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := check(r.Context()); err != nil {
			respond.JSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
			return
		}
		respond.JSON(w, http.StatusOK, map[string]string{"status": "ready"})
	})
	r.Get("/api/status", func(w http.ResponseWriter, r *http.Request) {
		if err := check(r.Context()); err != nil {
			respond.JSON(w, http.StatusServiceUnavailable, map[string]string{"error": "database unavailable"})
			return
		}
		respond.JSON(w, http.StatusOK, map[string]string{"service": "SignalOps", "database": "connected", "status": "operational"})
	})
	return r
}
