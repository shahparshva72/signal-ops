package workspace_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/shahparshva72/signal-ops/apps/api/internal/auth"
	"github.com/shahparshva72/signal-ops/apps/api/internal/httpapi"
	ghub "github.com/shahparshva72/signal-ops/apps/api/internal/integrations/github"
	"github.com/shahparshva72/signal-ops/apps/api/internal/testdb"
	"github.com/shahparshva72/signal-ops/apps/api/internal/workspace"
)

func tarball(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	zip := gzip.NewWriter(&buffer)
	archive := tar.NewWriter(zip)
	for name, body := range files {
		if err := archive.WriteHeader(&tar.Header{Name: "team-service-aaaaaaa/" + name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := archive.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if archive.Close() != nil || zip.Close() != nil {
		t.Fatal("could not build archive")
	}
	return buffer.Bytes()
}

// analysisHarness runs the real worker against a pool, with GitHub mocked and a
// snapshot handler chosen by the test.
func analysisHarness(t *testing.T, snapshot http.HandlerFunc) (*testHarness, *workspace.Handler) {
	t.Helper()
	pool := testdb.Pool(t)
	mock := newMockGitHub(t)
	github := http.NewServeMux()
	github.HandleFunc("/repositories/99/tarball/", snapshot)
	github.Handle("/", mock.server.Config.Handler)
	mock.server.Config.Handler = github
	config := testConfig()
	authentication := auth.New(config, pool)
	authentication.GitHub.APIBase = mock.server.URL
	authentication.GitHub.HTTP = mock.server.Client()
	authentication.GitHub.OAuth.Endpoint.TokenURL = mock.server.URL + "/token"
	workspaces := workspace.New(pool, authentication)
	h := &testHarness{t: t, router: httpapi.Router(func(context.Context) error { return nil }, authentication, workspaces), mock: mock, auth: authentication, baseURL: config.BaseURL}
	return h, workspaces
}

type analysisView struct {
	Status    string            `json:"status"`
	Failure   *string           `json:"failure"`
	Memory    map[string]string `json:"memory"`
	MemorySHA *string           `json:"memory_sha"`
}

func awaitAnalysis(t *testing.T, client *sessionClient, path string, limit time.Duration) analysisView {
	t.Helper()
	deadline := time.Now().Add(limit)
	for {
		r := client.request("GET", path, "")
		var view analysisView
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &view) != nil {
			t.Fatalf("analysis status: %d %s", r.Code, r.Body.String())
		}
		if view.Status == "completed" || view.Status == "failed" {
			return view
		}
		if time.Now().After(deadline) {
			t.Fatalf("analysis still %s after %s", view.Status, limit)
		}
		time.Sleep(time.Second)
	}
}

// Live end-to-end run: real Sprite, real Claude, mocked GitHub. Costs one short
// Sprite and one small model call, so it only runs when explicitly requested.
func TestLiveAnalysisCompletes(t *testing.T) {
	if os.Getenv("SIGNALOPS_LIVE_ANALYSIS") != "1" || os.Getenv("SPRITES_TOKEN") == "" || os.Getenv("CLAUDE_CODE_OAUTH_TOKEN") == "" {
		t.Skip("set SIGNALOPS_LIVE_ANALYSIS=1 with SPRITES_TOKEN and CLAUDE_CODE_OAUTH_TOKEN")
	}
	archive := tarball(t, map[string]string{
		"README.md":      "# Parcel tracker\nA tiny HTTP service that reports parcel delivery status.\n",
		"go.mod":         "module example.com/parcel\n\ngo 1.27\n",
		"main.go":        "package main\n\nimport \"net/http\"\n\nfunc main() {\n\thttp.HandleFunc(\"/parcels\", listParcels)\n\t_ = http.ListenAndServe(\":8080\", nil)\n}\n",
		"schema.sql":     "CREATE TABLE parcels (id bigint PRIMARY KEY, status text NOT NULL);\n",
		".env":           "IGNORED_SECRET=do-not-read\n",
		"secrets.go":     "package main\n\nconst leaked = \"SENTINEL-MUST-NOT-APPEAR\"\n",
		"vendor/x/x.go":  "package x\n",
		"assets/app.png": "\x89PNG\x00\x00",
	})
	h, workspaces := analysisHarness(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(archive)
	})
	owner := h.login("owner")
	team := createWorkspace(t, owner, "Live analysis")
	h.mock.setRepositories(42, ghub.Repository{ID: 99, FullName: "team/service", Private: true})
	root := "/api/workspaces/" + team.ID + "/repositories"
	if r := owner.request("POST", root, `{"repository_id":99,"installation_id":42}`); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go workspaces.RunAnalyses(ctx)
	started := time.Now()
	if r := owner.request("POST", root+"/99/analysis", ""); r.Code != 202 {
		t.Fatalf("submit: %d %s", r.Code, r.Body.String())
	}
	view := awaitAnalysis(t, owner, root+"/99/analysis", 9*time.Minute)
	t.Logf("analysis %s in %s", view.Status, time.Since(started).Round(time.Second))
	if view.Status != "completed" {
		t.Fatalf("failure: %v", view.Failure)
	}
	if view.MemorySHA == nil || *view.MemorySHA != strings.Repeat("a", 40) || len(view.Memory) != 9 {
		t.Fatalf("unexpected memory: %+v", view)
	}
	raw, _ := json.Marshal(view.Memory)
	if strings.Contains(string(raw), "SENTINEL-MUST-NOT-APPEAR") || strings.Contains(string(raw), "do-not-read") {
		t.Fatal("filtered file content reached the summary")
	}
	t.Logf("product: %s", view.Memory["product"])
	t.Logf("references: %s", view.Memory["references"])
}

func TestAnalysisWorkerRecordsFailuresAndAllowsRetry(t *testing.T) {
	t.Setenv("SPRITES_TOKEN", "fake")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "fake")
	h, workspaces := analysisHarness(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(502) })
	owner := h.login("owner")
	team := createWorkspace(t, owner, "Failures")
	h.mock.setRepositories(42, ghub.Repository{ID: 99, FullName: "team/service", Private: true})
	root := "/api/workspaces/" + team.ID + "/repositories"
	path := root + "/99/analysis"
	if r := owner.request("POST", root, `{"repository_id":99,"installation_id":42}`); r.Code != 200 {
		t.Fatal(r.Body.String())
	}

	// Concurrent submissions share one job.
	ids := make(chan string, 6)
	concurrentRequests(6, func(int) (int, string) {
		r := owner.request("POST", path, "")
		var job map[string]string
		_ = json.Unmarshal(r.Body.Bytes(), &job)
		ids <- job["id"]
		return r.Code, ""
	})
	close(ids)
	first := ""
	for id := range ids {
		if id == "" || (first != "" && id != first) {
			t.Fatalf("concurrent submissions did not share a job: %q %q", first, id)
		}
		first = id
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go workspaces.RunAnalyses(ctx)
	expect := func(failure string) {
		t.Helper()
		view := awaitAnalysis(t, owner, path, 20*time.Second)
		if view.Status != "failed" || view.Failure == nil || *view.Failure != failure {
			t.Fatalf("want failed/%s, got %+v", failure, view)
		}
	}
	expect("snapshot_failed")

	// A failed run does not block the next request.
	r := owner.request("POST", path, "")
	var retry map[string]string
	if r.Code != 202 || json.Unmarshal(r.Body.Bytes(), &retry) != nil || retry["id"] == "" || retry["id"] == first {
		t.Fatalf("retry: %d %s", r.Code, r.Body.String())
	}
	expect("snapshot_failed")
}
