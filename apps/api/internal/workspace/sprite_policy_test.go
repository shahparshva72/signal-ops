package workspace

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
)

func publicLookup(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
}

func TestCheckAllResolutions(t *testing.T) {
	for _, addr := range []string{"10.1.2.3", "169.254.169.254", "100.64.0.5", "::ffff:192.168.0.1", "127.0.0.1", "::1", "fd00::1", "fe80::1", "0.0.0.0", "::", "64:ff9b::7f00:1", "224.0.0.1"} {
		p := spriteProvider{lookup: func(context.Context, string, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr(addr)}, nil
		}}
		if p.checkHosts(context.Background(), []string{"allowed.example.org"}) == nil {
			t.Errorf("accepted mixed answers: %s", addr)
		}
	}
	if !publicIP(netip.MustParseAddr("2606:4700:4700::1111")) {
		t.Fatal("public IPv6 rejected")
	}
}

// The preflight is deterministic for a given set of DNS answers. It runs on the
// API host, so it cannot see what the execution environment resolves later.
func TestDestinationPreflight(t *testing.T) {
	answers := func(addrs ...string) lookupIP {
		return func(context.Context, string, string) ([]netip.Addr, error) {
			var ips []netip.Addr
			for _, a := range addrs {
				ips = append(ips, netip.MustParseAddr(a))
			}
			return ips, nil
		}
	}
	failing := func(context.Context, string, string) ([]netip.Addr, error) {
		return nil, errors.New("SERVFAIL")
	}
	for name, tc := range map[string]struct {
		lookup lookupIP
		host   string
		ok     bool
	}{
		"public IPv4":            {answers("1.1.1.1"), "mcp.example.org", true},
		"public IPv4 and IPv6":   {answers("1.1.1.1", "2606:4700:4700::1111"), "mcp.example.org", true},
		"IPv4 loopback":          {answers("127.0.0.1"), "mcp.example.org", false},
		"IPv4 loopback range":    {answers("127.255.255.254"), "mcp.example.org", false},
		"IPv6 loopback":          {answers("::1"), "mcp.example.org", false},
		"private 10/8":           {answers("10.0.0.1"), "mcp.example.org", false},
		"private 172.16/12":      {answers("172.31.255.255"), "mcp.example.org", false},
		"private 192.168/16":     {answers("192.168.1.1"), "mcp.example.org", false},
		"IPv6 unique local":      {answers("fd12:3456::1"), "mcp.example.org", false},
		"IPv4 link-local":        {answers("169.254.1.1"), "mcp.example.org", false},
		"IPv6 link-local":        {answers("fe80::1"), "mcp.example.org", false},
		"mapped loopback":        {answers("::ffff:127.0.0.1"), "mcp.example.org", false},
		"mapped private":         {answers("::ffff:10.0.0.1"), "mcp.example.org", false},
		"mapped link-local":      {answers("::ffff:169.254.169.254"), "mcp.example.org", false},
		"carrier-grade NAT":      {answers("100.64.0.1"), "mcp.example.org", false},
		"documentation range":    {answers("203.0.113.9"), "mcp.example.org", false},
		"benchmark range":        {answers("198.18.0.1"), "mcp.example.org", false},
		"reserved 240/4":         {answers("240.0.0.1"), "mcp.example.org", false},
		"broadcast":              {answers("255.255.255.255"), "mcp.example.org", false},
		"multicast":              {answers("224.0.0.251"), "mcp.example.org", false},
		"IPv6 multicast":         {answers("ff02::1"), "mcp.example.org", false},
		"unspecified":            {answers("0.0.0.0"), "mcp.example.org", false},
		"IPv6 documentation":     {answers("2001:db8::1"), "mcp.example.org", false},
		"6to4":                   {answers("2002:7f00:1::1"), "mcp.example.org", false},
		"NAT64 of loopback":      {answers("64:ff9b::7f00:1"), "mcp.example.org", false},
		"public first, private":  {answers("1.1.1.1", "10.0.0.1"), "mcp.example.org", false},
		"private first, public":  {answers("10.0.0.1", "1.1.1.1"), "mcp.example.org", false},
		"public v4, loopback v6": {answers("1.1.1.1", "::1"), "mcp.example.org", false},
		"empty answer":           {answers(), "mcp.example.org", false},
		"resolution error":       {failing, "mcp.example.org", false},
		"IP literal as host":     {answers("1.1.1.1"), "1.1.1.1", false},
		"internal suffix":        {answers("1.1.1.1"), "db.internal", false},
		"wildcard":               {answers("1.1.1.1"), "*.example.org", false},
	} {
		err := spriteProvider{lookup: tc.lookup}.checkHosts(context.Background(), []string{tc.host})
		if (err == nil) != tc.ok {
			t.Errorf("%s: err=%v, want ok=%v", name, err, tc.ok)
		}
		if err != nil && !errors.Is(err, errDestination) {
			t.Errorf("%s: unexpected error %v", name, err)
		}
	}
	// Every host is checked, not only the first.
	calls := 0
	second := spriteProvider{lookup: func(context.Context, string, string) ([]netip.Addr, error) {
		calls++
		if calls == 2 {
			return []netip.Addr{netip.MustParseAddr("192.168.0.1")}, nil
		}
		return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
	}}
	if second.checkHosts(context.Background(), []string{"pypi.org", "mcp.example.org"}) == nil {
		t.Fatal("a later host with a private answer was accepted")
	}
}

func TestSpritePolicyRoundTrip(t *testing.T) {
	for _, mode := range []string{"valid", "empty", "extra", "missing-action", "wrong-domain", "rebound", "invalid", "rejected", "read-fails"} {
		t.Run(mode, func(t *testing.T) {
			var order []string
			var body string
			count := 0
			p := spriteProvider{lookup: func(ctx context.Context, network, host string) ([]netip.Addr, error) {
				count++
				if count == 2 && mode == "rebound" {
					return []netip.Addr{netip.MustParseAddr("10.0.0.1")}, nil
				}
				return publicLookup(ctx, network, host)
			}, transport: mockSpriteHTTP(func(r *http.Request) (*http.Response, error) {
				policy := policyPath(r.URL.Path)
				if (r.Header.Get("Sprites-Api-Version") == "2026-12-01") != policy {
					t.Fatal("version header scope")
				}
				action := "create"
				response := "{}"
				status := 200
				switch {
				case policy && r.Method == "POST":
					action = "write"
					b, _ := io.ReadAll(r.Body)
					body = string(b)
					var sent networkPolicy
					if mode == "rejected" {
						status = 400
						response = `{"error":"invalid_policy_rule_selector","rule":0}`
					}
					if json.Unmarshal(b, &sent) != nil || len(sent.Rules) != 2 || sent.Rules[0].Domain != "mcp.example.org" || sent.Rules[0].Action != "allow" || strings.Contains(body, "port") || strings.Contains(body, "address") || sent.Rules[1].Action != "deny" || sent.Rules[1].Domain != "*" {
						t.Fatal(body)
					}
				case policy:
					action = "read"
					response = body
					switch mode {
					case "empty":
						response = `{"rules":[]}`
					case "extra":
						response = strings.Replace(body, "[", `[{"domain":"*","action":"allow"},`, 1)
					case "missing-action":
						response = strings.Replace(body, "allow", "", 1)
					case "wrong-domain":
						response = strings.Replace(body, "mcp.example.org", "evil.example.org", 1)
					case "invalid":
						response = "invalid"
					case "read-fails":
						status = 503
					}
				case r.Method == "DELETE":
					action = "delete"
				case strings.HasSuffix(r.URL.Path, "/exec"):
					action = "exec"
				}
				order = append(order, action)
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(response))}, nil
			})}
			_, err := p.Execute(context.Background(), []byte("pass"), "mcp.example.org")
			want := "create,write,read,delete"
			if mode == "rejected" {
				want = "create,write,delete"
			}
			if mode == "valid" {
				want = "create,write,read,exec,delete"
			}
			if strings.Join(order, ",") != want || (err == nil) != (mode == "valid") {
				t.Fatal(order, err)
			}
			if mode == "rebound" && !errors.Is(err, errDestination) {
				t.Fatal("an answer that changed after validation must stop execution", err)
			}
			if mode != "valid" && mode != "rebound" && !errors.Is(err, errPolicy) {
				t.Fatal(err)
			}
		})
	}
}

// Explicitly opt in. This creates a billable disposable Sprite with no MCP credentials.
// It checks what the provider enforces once the production policy is installed.
func TestLiveSpriteNetworkPolicy(t *testing.T) {
	if os.Getenv("SIGNALOPS_LIVE_POLICY") != "1" || !mcpEnabled() {
		t.Skip("requires SIGNALOPS_LIVE_POLICY=1 and SPRITES_TOKEN")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	script := `import json, socket, urllib.request, urllib.error
class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a, **k): return None
def blocked(run):
    try:
        run()
    except (OSError, urllib.error.URLError):
        return True
    return False
with urllib.request.urlopen("https://example.com", timeout=15) as response:
    assert response.status == 200
redirect = ""
try:
    urllib.request.build_opener(NoRedirect).open("https://github.com/python/cpython/archive/HEAD.tar.gz", timeout=15)
except urllib.error.HTTPError as e:
    redirect = e.headers.get("Location", "")
checks = {
    "unapproved_domain": blocked(lambda: socket.getaddrinfo("example.org", 443)),
    "unapproved_port": blocked(lambda: socket.create_connection(("example.com", 8443), timeout=8)),
    "unapproved_port_ip": blocked(lambda: socket.create_connection(("1.1.1.1", 853), timeout=8)),
    "direct_ip_https": blocked(lambda: urllib.request.urlopen("https://1.1.1.1/", timeout=10)),
    "redirect_seen": redirect.startswith("https://codeload.github.com/"),
    "redirect_blocked": blocked(lambda: urllib.request.urlopen("https://github.com/python/cpython/archive/HEAD.tar.gz", timeout=15)),
}
print("EGRESS:" + json.dumps(checks) + ":END")
`
	out, err := (spriteProvider{}).Execute(ctx, []byte(script), "example.com", "github.com")
	if err != nil {
		t.Fatalf("policy test failed: %v", err)
	}
	_, tail, _ := strings.Cut(string(out), "EGRESS:")
	raw, _, _ := strings.Cut(tail, ":END")
	var checks map[string]bool
	if json.Unmarshal([]byte(raw), &checks) != nil || len(checks) != 6 {
		t.Fatalf("no result from the Sprite")
	}
	for name, ok := range checks {
		if !ok {
			t.Errorf("%s was not enforced", name)
		}
	}
}

// Explicitly opt in. Each case creates one billable disposable Sprite and installs a
// small pinned reference server under the production network policy with a canary token.
func TestLiveMCPConnectors(t *testing.T) {
	if os.Getenv("SIGNALOPS_LIVE_MCP") != "1" || !mcpEnabled() {
		t.Skip("requires SIGNALOPS_LIVE_MCP=1 and SPRITES_TOKEN")
	}
	const canary = "CANARY-mcp-not-a-secret"
	for name, tc := range map[string]struct {
		connection mcpConnection
		tool       string
		arguments  map[string]any
		fields     map[string]string
		want       string
	}{
		"python": {mcpConnection{Transport: "python", Package: "mcp-server-time==2026.12.25"}, "get_current_time", map[string]any{"timezone": "UTC"}, map[string]string{"id": "timezone", "title": "datetime"}, `"id": "UTC"`},
		// get-env returns the server's own environment: only MCP_TOKEN and defaults may be there.
		"npm": {mcpConnection{Transport: "npm", Package: "@modelcontextprotocol/server-everything@2.5.1"}, "get-env", nil, map[string]string{"id": "HOME", "title": "MCP_TOKEN"}, `"id": "/`},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			p, ok := tc.connection.resolve()
			if !ok {
				t.Fatal("connection rejected")
			}
			settings := mcpSettings{Connection: &tc.connection, Token: canary, Arguments: tc.arguments, Fields: tc.fields}
			out, err := (spriteProvider{}).Execute(ctx, mcpProgram(p, settings, tc.tool, false), p.Domains...)
			if err != nil {
				t.Fatalf("execution failed: %v", err)
			}
			_, tail, _ := bytes.Cut(out, []byte("MCP_RESULT:"))
			value, _, end := bytes.Cut(tail, []byte(":END"))
			data, err := base64.StdEncoding.DecodeString(string(value))
			if !end || err != nil || !strings.Contains(string(data), tc.want) {
				t.Fatalf("unexpected result")
			}
			if strings.Contains(string(out), os.Getenv("SPRITES_TOKEN")) {
				t.Fatal("the provider token reached the Sprite output")
			}
		})
	}
}

func TestLiveReadOnlyBridge(t *testing.T) {
	if os.Getenv("SIGNALOPS_LIVE_MCP") != "1" || !mcpEnabled() {
		t.Skip("requires SIGNALOPS_LIVE_MCP=1 and SPRITES_TOKEN")
	}
	p := mcpProfile{Command: "python", Args: []string{"-c", `from mcp.server.fastmcp import FastMCP
from mcp.types import ToolAnnotations
app=FastMCP("fixture")
@app.tool(annotations=ToolAnnotations(readOnlyHint=True,destructiveHint=False))
def inspect_queue()->dict:
 return {"id":"one","title":"Queue saturated"}
app.run(transport="stdio")`}, Domains: []string{"pypi.org", "files.pythonhosted.org"}}
	b := buildMCPProgram(p, mcpSettings{Fields: map[string]string{"id": "id", "title": "title"}, Arguments: map[string]any{}}, "inspect_queue", false, true)
	ctx, c := context.WithTimeout(context.Background(), 60*time.Second)
	defer c()
	out, err := (spriteProvider{}).Execute(ctx, b, p.Domains...)
	_, tail, ok := bytes.Cut(out, []byte("MCP_RESULT:"))
	value, _, end := bytes.Cut(tail, []byte(":END"))
	data, dec := base64.StdEncoding.DecodeString(string(value))
	if err != nil || !ok || !end || dec != nil || !bytes.Contains(data, []byte("Queue saturated")) {
		t.Fatal("bridge failed", err, ok, end)
	}
}
