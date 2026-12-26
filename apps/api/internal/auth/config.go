package auth

import (
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	BaseURL          string
	ClientID         string
	ClientSecret     string
	AppSlug          string
	WebhookSecret    string
	Key              []byte
	Secure           bool
	OpenRegistration bool
	AllowedIDs       map[int64]bool
	IdleTTL          time.Duration
	AbsoluteTTL      time.Duration
	// ProxyHops is how many trusted reverse proxies sit in front of the API,
	// each appending to X-Forwarded-For. It decides which address is rate limited.
	ProxyHops int
}

func LoadConfig() (Config, error) {
	c := Config{BaseURL: strings.TrimRight(os.Getenv("APP_BASE_URL"), "/"), ClientID: os.Getenv("GITHUB_CLIENT_ID"), ClientSecret: os.Getenv("GITHUB_CLIENT_SECRET"), AppSlug: os.Getenv("GITHUB_APP_SLUG"), AllowedIDs: make(map[int64]bool), IdleTTL: 24 * time.Hour, AbsoluteTTL: 7 * 24 * time.Hour}
	if c.BaseURL == "" {
		c.BaseURL = "http://localhost:8080"
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return c, errors.New("APP_BASE_URL must be an origin without a path")
	}
	c.Secure = u.Scheme == "https"
	if !c.Secure && (u.Scheme != "http" || (u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1" && u.Hostname() != "::1")) {
		return c, errors.New("APP_BASE_URL requires HTTPS except on loopback")
	}
	if raw := os.Getenv("TRUSTED_PROXY_HOPS"); raw != "" {
		c.ProxyHops, err = strconv.Atoi(raw)
		if err != nil || c.ProxyHops < 0 || c.ProxyHops > 8 {
			return c, errors.New("TRUSTED_PROXY_HOPS must be a number from 0 to 8")
		}
	}
	if c.ClientID == "" && c.ClientSecret == "" && c.AppSlug == "" && os.Getenv("AUTH_ENCRYPTION_KEY") == "" {
		return c, nil
	}
	if c.ClientID == "" || c.ClientSecret == "" || !regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]{0,99}$`).MatchString(c.AppSlug) {
		return c, errors.New("configure GITHUB_CLIENT_ID, GITHUB_CLIENT_SECRET and GITHUB_APP_SLUG together")
	}
	c.Key, err = hex.DecodeString(os.Getenv("AUTH_ENCRYPTION_KEY"))
	if err != nil || len(c.Key) != 32 {
		return c, errors.New("AUTH_ENCRYPTION_KEY must be 32 random bytes encoded as 64 hex characters")
	}
	c.WebhookSecret = os.Getenv("GITHUB_WEBHOOK_SECRET")
	if len(c.WebhookSecret) < 32 {
		return c, errors.New("GITHUB_WEBHOOK_SECRET must contain at least 32 random characters")
	}
	for name, target := range map[string]*time.Duration{"AUTH_SESSION_IDLE_TTL": &c.IdleTTL, "AUTH_SESSION_ABSOLUTE_TTL": &c.AbsoluteTTL} {
		if raw := os.Getenv(name); raw != "" {
			value, err := time.ParseDuration(raw)
			if err != nil || value < time.Minute || value > 30*24*time.Hour {
				return c, errors.New(name + " must be between 1m and 720h")
			}
			*target = value
		}
	}
	if c.IdleTTL > c.AbsoluteTTL {
		return c, errors.New("idle session TTL must not exceed absolute TTL")
	}
	switch os.Getenv("AUTH_REGISTRATION_MODE") {
	case "", "allowlist":
	case "open":
		c.OpenRegistration = true
	default:
		return c, errors.New("AUTH_REGISTRATION_MODE must be allowlist or open")
	}
	for _, raw := range strings.Split(os.Getenv("AUTH_ALLOWED_GITHUB_IDS"), ",") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if err != nil || id <= 0 {
			return c, errors.New("AUTH_ALLOWED_GITHUB_IDS must contain numeric GitHub user IDs")
		}
		c.AllowedIDs[id] = true
	}
	return c, nil
}

func (c Config) Enabled() bool { return c.ClientID != "" && len(c.Key) == 32 }
func (c Config) sessionCookie() string {
	if c.Secure {
		return "__Host-signalops_session"
	}
	return "signalops_session_dev"
}
func (c Config) flowCookie() string {
	if c.Secure {
		return "__Host-signalops_oauth"
	}
	return "signalops_oauth_dev"
}
