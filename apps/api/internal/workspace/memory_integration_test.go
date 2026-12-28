package workspace_test

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestPrivateIncidentMemory(t *testing.T) {
	f := newWatchFixture(t)
	save := func(body string, code int) {
		t.Helper()
		if r := f.owner.request("PUT", f.url, `{"recall":`+body+`}`); r.Code != code {
			t.Fatal(r.Code, r.Body.String())
		}
	}
	run := func(title string) string {
		t.Helper()
		signal, group := f.send(f.src, title, "error", nil)
		if f.manual(f.owner, signal, group) != 202 {
			t.Fatal("queue")
		}
		a := &searchAgent{}
		f.drain(a)
		if len(a.prompts) != 1 {
			t.Fatal("missing prompt")
		}
		return a.prompts[0]
	}
	run("Checkout timeout")
	save(`{"mode":"local"}`, 200)
	if prompt := run("Checkout failure"); !strings.Contains(prompt, `"prior_investigations"`) || !strings.Contains(prompt, `"title":"Checkout timeout"`) {
		t.Fatal("missing prior report")
	}
	if strings.Contains(run("Unexpected disconnect"), "prior_investigations") {
		t.Fatal("unrelated memory")
	}
	save(`{"mode":"pinecone"}`, 400)
	save(`{"mode":"pinecone","key":"http://sprite.internal/v1/gateway/pinecone/conn_test"}`, 400)
	save(`{"mode":"pinecone","key":"TEST_CANARY"}`, 200)
	save(`{"mode":"pinecone"}`, 200)
	if r := f.owner.request("GET", f.url, ""); r.Code != 200 || strings.Contains(r.Body.String(), "TEST_CANARY") || !strings.Contains(r.Body.String(), `"recall":"pinecone"`) {
		t.Fatal("key exposure or missing mode")
	}
	if f.scalar(`SELECT count(*)::text FROM incident_memory_preferences WHERE workspace_id=$1 AND credential IS NOT NULL AND credential<>convert_to('TEST_CANARY','UTF8')`, f.ws) != "1" {
		t.Fatal("credential storage")
	}
	save(`{"mode":"off"}`, 200)
	if strings.Contains(run("Checkout regression"), "prior_investigations") || f.scalar(`SELECT count(*)::text FROM incident_memory_preferences WHERE workspace_id=$1`, f.ws) != "0" {
		t.Fatal("disable failed")
	}
}

func TestAutomaticMemoryWithPinecone(t *testing.T) {
	f := newWatchFixture(t)
	admin, _ := f.member("admin", "admin")
	other := f.secondRepository()
	for _, tc := range []struct {
		client        *sessionClient
		source, title string
	}{
		{admin, f.src, "Private admin incident"}, {f.owner, other, "Private other repo"}, {f.owner, f.src, "Checkout timeout"},
	} {
		s, i := f.send(tc.source, tc.title, "error", nil)
		if tc.source == other {
			if r := f.owner.request("PUT", f.root+"/signals/"+s+"/investigations", strings.Replace(settings, `"daily":2`, `"daily":100`, 1)); r.Code != 200 {
				t.Fatal(r.Code)
			}
		}
		if f.manual(tc.client, s, i) != 202 {
			t.Fatal("manual")
		}
		f.drain(&searchAgent{})
	}
	f.watch("critical")
	f.put(`{"recall":{"mode":"pinecone","key":"test-secret"}}`)
	calls := 0
	f.worker.UseTestRanker(issueTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		data, _ := io.ReadAll(req.Body)
		if req.Header.Get("Api-Key") != "test-secret" || strings.Contains(string(data), "Private") || !strings.Contains(string(data), "Checkout timeout") {
			t.Fatal("wrong key or scope")
		}
		if calls == 1 {
			return reply(200, `{"data":[{"index":0,"score":0.9}]}`)
		}
		return reply(429, "rate limited")
	}))
	for _, title := range []string{"Payment stalled", "Checkout slow"} {
		f.send(f.src, title, "critical", nil)
		if err := f.scan(); err != nil {
			t.Fatal(err)
		}
		a := &searchAgent{}
		f.drain(a)
		if len(a.prompts) != 1 || !strings.Contains(a.prompts[0], "Checkout timeout") || strings.Contains(a.prompts[0], "test-secret") {
			t.Fatal("recall missing or credential exposed")
		}
	}
	if calls != 2 || f.scalar(`SELECT count(*)::text FROM investigations WHERE workspace_id=$1 AND automatic AND report->'recall'->>'mode'='fallback'`, f.ws) != "1" {
		t.Fatal("missing fallback")
	}
}

func TestSpriteMemorySettings(t *testing.T) {
	f := newWatchFixture(t)
	f.put(`{"recall":{"mode":"sprites","gateway":"http://sprite.internal/v1/gateway/pinecone/conn_canary"}}`)
	if r := f.owner.request("GET", f.url, ""); r.Code != 200 || strings.Contains(r.Body.String(), "conn_canary") || !strings.Contains(r.Body.String(), `"recall":"sprites"`) {
		t.Fatal("settings response")
	}
	for _, body := range []string{`{"mode":"pinecone"}`, `{"mode":"sprites","gateway":"https://example.org"}`, `{"mode":"sprites","key":"secret"}`} {
		if r := f.owner.request("PUT", f.url, `{"recall":`+body+`}`); r.Code != 400 {
			t.Fatal(r.Code)
		}
	}
}
