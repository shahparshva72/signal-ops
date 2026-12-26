package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/shahparshva72/signal-ops/apps/api/internal/auth"
	"github.com/shahparshva72/signal-ops/apps/api/internal/workspace"
)

func TestRouter(t *testing.T) {
	for _, tt := range []struct {
		name   string
		path   string
		err    error
		status int
		body   string
	}{
		{"liveness", "/healthz", errors.New("offline"), 200, `"status":"ok"`},
		{"readiness", "/readyz", nil, 200, `"status":"ready"`},
		{"not ready", "/readyz", errors.New("offline"), 503, `"status":"unavailable"`},
		{"status", "/api/status", nil, 200, `"database":"connected"`},
		{"unavailable", "/api/status", errors.New("private connection details"), 503, `"error":"database unavailable"`},
		{"not found", "/missing", nil, 404, "404"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			authentication := auth.New(auth.Config{}, nil)
			router := Router(func(context.Context) error { return tt.err }, authentication, workspace.New(nil, authentication))
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, tt.path, nil))
			if response.Code != tt.status || !strings.Contains(response.Body.String(), tt.body) {
				t.Fatalf("got %d %s", response.Code, response.Body.String())
			}
			if strings.Contains(response.Body.String(), "private connection") {
				t.Fatal("response exposes internal error")
			}
		})
	}
}
