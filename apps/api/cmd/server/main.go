package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shahparshva72/signal-ops/apps/api/internal/auth"
	"github.com/shahparshva72/signal-ops/apps/api/internal/httpapi"
	"github.com/shahparshva72/signal-ops/apps/api/internal/workspace"
)

func main() {
	if err := run(); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return errors.New("DATABASE_URL is required")
	}
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return errors.New("invalid database configuration")
	}
	defer pool.Close()
	check := func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		var version int
		return pool.QueryRow(ctx, "SELECT version FROM schema_migrations WHERE version >= 15 AND NOT dirty").Scan(&version)
	}
	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	config, err := auth.LoadConfig()
	if err != nil {
		return err
	}
	if os.Getenv("FLY_APP_NAME") != "" && (!config.Secure || config.ClientID == "" || config.OpenRegistration || len(config.AllowedIDs) == 0) {
		return errors.New("Fly pilot requires HTTPS and an explicit GitHub allowlist")
	}
	if _, err := workspace.AnalysisModel(); err != nil {
		return err
	}
	authentication := auth.New(config, pool)
	workspaces := workspace.New(pool, authentication)
	go workspaces.RunMCP(ctx)
	go workspaces.RunAnalyses(ctx)
	go workspaces.RunInvestigations(ctx)
	go workspaces.RunWatch(ctx)
	go func() {
		ticker := time.NewTicker(15 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				cleanup, cancel := context.WithTimeout(ctx, 10*time.Second)
				if err := authentication.Store.Cleanup(cleanup); err != nil {
					slog.Error("auth cleanup failed")
				}
				cancel()
			}
		}
	}()
	handler := httpapi.Router(check, authentication, workspaces)
	if dir := os.Getenv("WEB_DIST"); dir != "" {
		handler = httpapi.WithWeb(handler, dir)
	}
	server := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 35 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 1 << 20}
	failed := make(chan error, 1)
	go func() {
		slog.Info("API listening", "address", addr)
		failed <- server.ListenAndServe()
	}()
	select {
	case err := <-failed:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}
