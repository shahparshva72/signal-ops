package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/shahparshva72/signal-ops/apps/api/internal/auth"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

type CheckDatabase func(context.Context) error

func Router(check CheckDatabase, authentication *auth.Handler) http.Handler {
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
	r.Mount("/api/auth", authentication.Routes())
	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		respond(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	r.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := check(r.Context()); err != nil {
			respond(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
			return
		}
		respond(w, http.StatusOK, map[string]string{"status": "ready"})
	})
	r.Get("/api/status", func(w http.ResponseWriter, r *http.Request) {
		if err := check(r.Context()); err != nil {
			respond(w, http.StatusServiceUnavailable, map[string]string{"error": "database unavailable"})
			return
		}
		respond(w, http.StatusOK, map[string]string{"service": "SignalOps", "database": "connected", "status": "operational"})
	})
	return r
}

func respond(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
