package workspace

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
)

type testRankSprite struct{ t *testing.T }

func (r testRankSprite) Execute(ctx context.Context, program []byte, hosts ...string) ([]byte, error) {
	script := strings.Replace(string(program), "\nrank('", `
import io
class Fake:
    def open(self, req, timeout):
        assert req.full_url=="http://sprite.internal/v1/gateway/pinecone/conn_test/rerank"
        assert req.get_method()=="POST"
        assert not req.has_header("Api-key") and not req.has_header("Authorization")
        body=json.loads(req.data)
        assert body["documents"]==[{"text":"A"},{"text":"B"}]
        assert body["query"]=="query" and body["top_n"]==2
        return io.BytesIO(b'{"data":[{"index":1},{"index":0}]}')
urllib.request.build_opener=lambda *args: Fake()
rank('`, 1)
	return exec.CommandContext(ctx, "python3", "-c", script).CombinedOutput()
}

func TestPineconeSprite(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("missing python")
	}
	h := Handler{execution: testRankSprite{t}}
	j := analysisJob{user: "a", workspace: "w", repo: 1, installation: 1}
	if j.pineconePrefix() == (analysisJob{user: "b", workspace: "w", repo: 1, installation: 1}).pineconePrefix() {
		t.Fatal("shared prefix")
	}
	for _, bad := range []string{"https://api.pinecone.io", "http://sprite.internal/v1/gateway/exa/id", "http://sprite.internal/v1/gateway/pinecone/../test", "https://api.sprites.dev/v1/gateway/pinecone/id?x"} {
		if pineconeGateway.MatchString(bad) {
			t.Fatal(bad)
		}
	}
	ranked, ok := h.spriteRank(context.Background(), j, "http://sprite.internal/v1/gateway/pinecone/conn_test", "query", []pastIncident{{Title: "A", Fix: "private"}, {Title: "B"}})
	if !ok || ranked[0].Title != "B" {
		t.Fatal("gateway request or ranking failed")
	}
}

func TestLivePineconeSprite(t *testing.T) {
	gateway := os.Getenv("TEST_PINECONE_GATEWAY")
	if gateway == "" {
		t.Skip("set TEST_PINECONE_GATEWAY to run a paid rerank")
	}
	j := analysisJob{user: "smoke", workspace: "live-test", repo: 1, installation: 1}
	t.Log("grant only", j.pineconePrefix())
	h := Handler{execution: spriteProvider{}}
	items := []pastIncident{{Title: "Email verification"}, {Title: "Postgres connection pool exhaustion"}}
	_, ok := h.spriteRank(context.Background(), j, gateway, "database connection timeout", items)
	if !ok {
		t.Fatal("gateway rerank failed; check connector route, prefix and inference permissions")
	}
}
