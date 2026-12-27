package workspace

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestConnections(t *testing.T) {
	for _, c := range []mcpConnection{
		{Transport: "https", Endpoint: "https://mcp.example.org/mcp"},
		{Transport: "npm", Package: "@team/alerts@1.2.3", Hosts: []string{"api.example.org"}},
		{Transport: "python", Package: "list-alerts==1.0.0"},
	} {
		p, ok := c.resolve()
		if !ok || len(p.Domains) < 2 {
			t.Fatal(c)
		}
	}
	for _, c := range []mcpConnection{
		{Transport: "https", Endpoint: "http://example.org"},
		{Transport: "https", Endpoint: "https://127.0.0.1"},
		{Transport: "https", Endpoint: "https://db.internal/mcp"},
		{Transport: "https", Endpoint: "https://user:pass@site.org"},
		{Transport: "https", Endpoint: "https://example.org:443/"},
		{Transport: "https", Endpoint: "https://example.org?secret=abc"},
		{Transport: "npm", Package: "alert@latest"},
		{Transport: "npm", Package: "-x@1.2.3"},
		{Transport: "python", Package: "alert==1.0.0", Hosts: []string{"*.example.org"}},
		{Transport: "shell"},
	} {
		if _, ok := c.resolve(); ok {
			t.Errorf("unexpectedly accepted %+v", c)
		}
	}
}

func TestNetworkPolicyRequiredBeforeExecution(t *testing.T) {
	var policy, deleted bool
	provider := spriteProvider{lookup: publicLookup, transport: mockSpriteHTTP(func(req *http.Request) (*http.Response, error) {
		status := 200
		if strings.HasSuffix(req.URL.Path, "/policy/network") {
			body, _ := io.ReadAll(req.Body)
			policy = strings.Contains(string(body), "mcp.example.org")
			status = 403
		}
		if strings.HasSuffix(req.URL.Path, "/exec") {
			t.Fatal("ran without policy")
		}
		if req.Method == "DELETE" {
			deleted = true
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	if _, err := provider.Execute(context.Background(), []byte("pass"), "mcp.example.org"); err == nil || !policy || !deleted {
		t.Fatal("policy failure must abort and clean up")
	}
}

func TestOperatorAllowList(t *testing.T) {
	p := mcpPolicy{Hosts: []string{"api.example.org"}, Packages: []string{"@team/server@1.2.3"}}
	c := &mcpConnection{Transport: "npm", Package: "@team/server@1.2.3", Hosts: []string{"api.example.org"}}
	if (mcpPolicy{}).permits(c) != errMCPPackage {
		t.Fatal("packages must be opt-in")
	}
	if p.permits(c) != nil {
		t.Fatal("approved package rejected")
	}
	c.Package = "@team/server@1.2.4"
	if p.permits(c) != errMCPPackage {
		t.Fatal("different version accepted")
	}
	c.Package = "@team/server@1.2.3"
	c.Hosts = []string{"other.example.org"}
	if p.permits(c) != errMCPHost {
		t.Fatal("unapproved host accepted")
	}
}
