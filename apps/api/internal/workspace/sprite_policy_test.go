package workspace

import (
	"context"
	"encoding/json"
	"fmt"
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

func TestSpritePolicyRoundTrip(t *testing.T) {
	for _, mode := range []string{"valid", "empty", "extra", "missing-action", "rebound", "invalid"} {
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
				switch {
				case policy && r.Method == "POST":
					action = "write"
					b, _ := io.ReadAll(r.Body)
					body = string(b)
					var sent networkPolicy
					if json.Unmarshal(b, &sent) != nil || len(sent.Rules) != 2 || sent.Rules[0].Domain != "mcp.example.org" || sent.Rules[0].Action != "allow" || sent.Rules[0].Port != 443 || sent.Rules[1].Action != "deny" || sent.Rules[1].Domain != "*" {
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
					case "invalid":
						response = "invalid"
					}
				case r.Method == "DELETE":
					action = "delete"
				case strings.HasSuffix(r.URL.Path, "/exec"):
					action = "exec"
				}
				order = append(order, action)
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response))}, nil
			})}
			_, err := p.Execute(context.Background(), []byte("pass"), "mcp.example.org")
			want := "create,write,read,delete"
			if mode == "valid" {
				want = "create,write,read,exec,delete"
			}
			if strings.Join(order, ",") != want || (err == nil) != (mode == "valid") {
				t.Fatal(order, err)
			}
		})
	}
}

// Explicitly opt in. This creates a billable disposable Sprite with no MCP credentials.
func TestLiveSpriteNetworkPolicy(t *testing.T) {
	if os.Getenv("SIGNALOPS_LIVE_POLICY") != "1" || !mcpEnabled() {
		t.Skip("requires SIGNALOPS_LIVE_POLICY=1 and SPRITES_TOKEN")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	script := `import socket, urllib.request
with urllib.request.urlopen("https://example.com", timeout=15) as response:
    assert response.status == 200
try:
    socket.getaddrinfo("example.org",443)
except socket.gaierror:
    print("EGRESS_CHECK_OK")
else:
    raise RuntimeError("unexpected DNS success")
`
	out, err := (spriteProvider{}).Execute(ctx, []byte(script), "example.com")
	if err != nil || !strings.Contains(string(out), "EGRESS_CHECK_OK") {
		t.Fatal(fmt.Errorf("policy test failed: %v", err))
	}
}
