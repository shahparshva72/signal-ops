package workspace

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestPineconeReranking(t *testing.T) {
	items := []pastIncident{{Title: "checkout timeout", Hypothesis: "PRIVATE"}, {Title: "order failed"}}
	for _, tc := range []struct {
		body string
		ok   bool
	}{
		{`{"data":[{"index":1},{"index":0}]}`, true},
		{`{"data":[{"index":1},{"index":1}]}`, false},
		{`{"data":[{"index":3},{"index":0}]}`, false},
		{`{"data":[]}`, false},
		{"broken", false},
	} {
		transport := mockSpriteHTTP(func(r *http.Request) (*http.Response, error) {
			b, _ := io.ReadAll(r.Body)
			if r.URL.String() != "https://api.pinecone.io/rerank" || r.Header.Get("Api-Key") != "test-key" || strings.Contains(string(b), "PRIVATE") || !strings.Contains(string(b), "order failed") {
				t.Fatal("unexpected provider request")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		})
		ranked, ok := rerank(context.Background(), transport, "test-key", "timeout", items)
		if ok != tc.ok || ok && ranked[0].Title != "order failed" {
			t.Fatal(tc.body)
		}
	}
}

func TestMemoryBudget(t *testing.T) {
	in := incident{Title: "checkout", Files: map[string]string{"a.go": "package main"}}
	baseline, err := in.prompt(4000)
	if err != nil {
		t.Fatal(err)
	}
	in.Past = []pastIncident{{Title: strings.Repeat("x", 500)}}
	got, err := in.prompt(len(baseline))
	if err != nil || got != baseline || len(in.Past) != 0 {
		t.Fatal("history displaced evidence")
	}
}

func (h *Handler) UseTestRanker(rt http.RoundTripper) { h.pineconeTransport = rt }

func TestDirectRerankRejectsStoredGateway(t *testing.T) {
	transport := mockSpriteHTTP(func(*http.Request) (*http.Response, error) {
		t.Fatal("gateway URL sent as a direct credential")
		return nil, nil
	})
	if _, ok := rerank(context.Background(), transport, "https://api.sprites.dev/v1/gateway/pinecone/conn_test", "query", []pastIncident{{Title: "A"}}); ok {
		t.Fatal("accepted gateway URL")
	}
}

func TestEvidenceBudgetPreservesCurrentCode(t *testing.T) {
	in := incident{Title: "checkout", Files: map[string]string{"main.go": "package main"}}
	baseline, err := in.prompt(16384)
	if err != nil {
		t.Fatal(err)
	}
	in.Matches = []signalEvidence{{Title: strings.Repeat("中", 240)}}
	got, err := in.prompt(len(baseline))
	if err != nil || got != baseline || len(in.Matches) != 0 {
		t.Fatal("optional signal displaced current evidence")
	}
}
