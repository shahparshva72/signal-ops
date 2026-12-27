package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"
)

var errPolicy = errors.New("Sprite policy unavailable or inconsistent")
var errDestination = errors.New("MCP destination unavailable or non-public")

type lookupIP func(context.Context, string, string) ([]netip.Addr, error)

var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("3fff::/20"),
}
var globalV6 = netip.MustParsePrefix("2000::/3")

func publicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" || ip.Is6() && !globalV6.Contains(ip) {
		return false
	}
	for _, block := range reserved {
		if block.Contains(ip) {
			return false
		}
	}
	return true
}

// Check every A and AAAA answer. This is a preflight in addition to the
// operator's exact-host list and Fly's independent host-side enforcement.
func (p spriteProvider) checkHosts(ctx context.Context, domains []string) error {
	lookup := p.lookup
	if lookup == nil {
		lookup = net.DefaultResolver.LookupNetIP
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for _, host := range domains {
		if !allowedHost(host) {
			return errDestination
		}
		ips, err := lookup(ctx, "ip", host+".")
		if err != nil || len(ips) == 0 {
			return errDestination
		}
		for _, ip := range ips {
			if !publicIP(ip) {
				return errDestination
			}
		}
	}
	return nil
}

type networkRule struct {
	Domain   string `json:"domain"`
	Action   string `json:"action"`
	Port     int    `json:"port,omitempty"`
	Address  string `json:"address,omitempty"`
	Include  string `json:"include,omitempty"`
	Protocol string `json:"protocol,omitempty"`
}
type networkPolicy struct {
	Rules []networkRule `json:"rules"`
}

func networkFor(domains []string) networkPolicy {
	var result networkPolicy
	for _, d := range domains {
		// Domain rules take no port: the API answers invalid_policy_rule_selector.
		// They cover DNS, HTTP and HTTPS through the policy proxy. Every other
		// port and protocol stays blocked because no address rule is sent.
		rule := networkRule{Domain: d, Action: "allow"}
		if !slices.Contains(result.Rules, rule) {
			result.Rules = append(result.Rules, rule)
		}
	}
	result.Rules = append(result.Rules, networkRule{Domain: "*", Action: "deny"})
	return result
}

func (policy networkPolicy) matches(data []byte) bool {
	var got networkPolicy
	if json.Unmarshal(data, &got) != nil || len(got.Rules) != len(policy.Rules) {
		return false
	}
	for _, r := range policy.Rules {
		if !slices.Contains(got.Rules, r) {
			return false
		}
	}
	return true
}

func policyPath(path string) bool { return strings.HasSuffix(path, "/policy/network") }
