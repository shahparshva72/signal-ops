package workspace

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestExaIsolation(t *testing.T) {
	j := analysisJob{workspace: "w", repo: 1}
	if j.exaPrefix() == (analysisJob{workspace: "w", repo: 2}).exaPrefix() || j.exaPrefix() == (analysisJob{workspace: "z", repo: 1}).exaPrefix() {
		t.Fatal("shared prefix")
	}
	for _, bad := range []string{"https://exa.ai", "http://sprite.internal/v1/gateway/exa/../github", "https://api.sprites.dev/v1/gateway/exa/id?key=x", "http://sprite.internal.evil/v1/gateway/exa/id", ""} {
		if (investigationSettings{ExaGateway: bad, ExaQuery: "docs"}).validExa() {
			t.Fatal(bad)
		}
	}
	for _, base := range []string{"http://sprite.internal", "https://api.sprites.dev"} {
		p := investigationSettings{ExaGateway: base + "/v1/gateway/exa/conn_test", ExaQuery: "docs"}
		if !p.validExa() {
			t.Fatal(base)
		}
	}
	if exaResults([]byte("EXA_FAILED")) != nil {
		t.Fatal("invalid response accepted")
	}
}

func TestExaGatewayProgram(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python unavailable")
	}
	config := base64.StdEncoding.EncodeToString([]byte(`{"gateway":"http://sprite.internal/v1/gateway/exa/conn_test","query":"public docs"}`))
	script := exaScript + `
import io
class Fake:
    def open(self, req, timeout):
        assert req.full_url == "http://sprite.internal/v1/gateway/exa/conn_test/search"
        assert req.get_method() == "POST" and not req.has_header("Authorization")
        assert json.loads(req.data)=={"query":"public docs","numResults":3,"contents":{"text":{"maxCharacters":500}}}
        return io.BytesIO(b'{"results":[{"title":"Docs","url":"https://example.org","text":"guide"},{"url":"javascript:bad"},{"url":"https://user@evil.example"}]}')
urllib.request.build_opener=lambda *args: Fake()
search('` + config + `')`
	out, err := exec.Command("python3", "-c", script).CombinedOutput()
	rows := exaResults(out)
	if err != nil || len(rows) != 1 || rows[0].Text != "guide" {
		t.Fatal(err, string(out))
	}
}

func TestLiveExa(t *testing.T) {
	gateway := os.Getenv("TEST_EXA_GATEWAY")
	if gateway == "" {
		t.Skip("set TEST_EXA_GATEWAY and grant test prefix to run one paid search")
	}
	j := analysisJob{workspace: "live-test", repo: 1}
	t.Log("Fly access prefix", j.exaPrefix())
	h := Handler{execution: spriteProvider{}}
	if len(h.searchExa(context.Background(), j, investigationSettings{Timeout: 60, ExaGateway: gateway, ExaQuery: "PostgreSQL connection pool documentation"})) == 0 {
		t.Fatal("no usable search results")
	}
}

func TestExaSlowDeleteDoesNotBlockDiagnosis(t *testing.T) {
	t.Setenv("SPRITES_TOKEN", "fake")
	started, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	provider := spriteProvider{namePrefix: "so-exa-test-", transport: mockSpriteHTTP(func(r *http.Request) (*http.Response, error) {
		if r.Method == "DELETE" {
			close(started)
			select {
			case <-release:
			case <-r.Context().Done():
				t.Error("cleanup canceled with search")
			}
			close(finished)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ok"))}, nil
	})}
	returned := make(chan error, 1)
	go func() { _, err := provider.Execute(ctx, []byte("pass")); returned <- err }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("no deletion")
	}
	cancel()
	select {
	case err := <-returned:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("slow deletion held diagnosis")
	}
	select {
	case <-finished:
		t.Fatal("cleanup ended early")
	default:
	}
	unblock()
	<-finished
}
