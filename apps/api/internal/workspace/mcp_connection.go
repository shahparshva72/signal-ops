package workspace

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

// A user connection stays inside the encrypted settings envelope. Never accept
// a shell command or a process environment from the tool or the dashboard.
type mcpConnection struct {
	Transport string   `json:"transport"`
	Endpoint  string   `json:"endpoint"`
	Package   string   `json:"package"`
	Args      []string `json:"args"`
	Hosts     []string `json:"hosts"`
}

var publicHost = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
var npmSpec = regexp.MustCompile(`^(@[a-z0-9][a-z0-9_-]*/)?[a-z0-9][a-z0-9._-]*@[0-9]+\.[0-9]+\.[0-9]+$`)
var pythonSpec = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*==[0-9]+\.[0-9]+\.[0-9]+$`)

func allowedHost(host string) bool {
	if len(host) > 253 || !publicHost.MatchString(host) {
		return false
	}
	for _, suffix := range []string{".internal", ".localhost", ".local", ".arpa", ".lan", ".home", ".onion", ".flycast", ".svc"} {
		if strings.HasSuffix(host, suffix) {
			return false
		}
	}
	return true
}

func (c mcpConnection) resolve() (mcpProfile, bool) {
	var p mcpProfile
	if len(c.Hosts) > 8 || len(c.Args) > 24 || len(c.Package) > 200 {
		return p, false
	}
	p.Domains = []string{"pypi.org", "files.pythonhosted.org"}
	if c.Transport == "https" {
		u, err := url.Parse(c.Endpoint)
		if err != nil || len(c.Endpoint) > 2048 || u.Scheme != "https" || u.User != nil || u.Host != u.Hostname() || !allowedHost(strings.ToLower(u.Hostname())) || u.RawQuery != "" || u.Fragment != "" || c.Package != "" || len(c.Hosts)+len(c.Args) != 0 {
			return p, false
		}
		p.URL = c.Endpoint
		p.Domains = append(p.Domains, strings.ToLower(u.Hostname()))
		return p, true
	}
	if c.Endpoint != "" {
		return p, false
	}
	for _, host := range c.Hosts {
		if !allowedHost(host) {
			return p, false
		}
		p.Domains = append(p.Domains, host)
	}
	for _, arg := range c.Args {
		if len(arg) > 512 || strings.IndexFunc(arg, unicode.IsControl) >= 0 {
			return p, false
		}
	}
	switch {
	case c.Transport == "npm" && npmSpec.MatchString(c.Package):
		p.Command = "npx"
		p.Args = []string{"--yes", "--", c.Package}
		p.Domains = append(p.Domains, "registry.npmjs.org")
	case c.Transport == "python" && pythonSpec.MatchString(c.Package):
		p.Command = "uvx"
		p.Args = []string{c.Package}
	default:
		return p, false
	}
	p.Args = append(p.Args, c.Args...)
	return p, true
}

func (s mcpSettings) resolve(name string) (mcpProfile, bool) {
	if s.Connection != nil {
		return s.Connection.resolve()
	}
	p, ok := profiles()[name]
	return p, ok
}
