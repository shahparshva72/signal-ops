package auth

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

func TestClientAddr(t *testing.T) {
	request := func(remote string, forwarded ...string) *http.Request {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = remote
		for _, value := range forwarded {
			r.Header.Add("X-Forwarded-For", value)
		}
		return r
	}
	for name, test := range map[string]struct {
		request *http.Request
		hops    int
		want    string
	}{
		"direct connection ignores the header":    {request("203.0.113.9:4000", "198.51.100.1"), 0, "203.0.113.9"},
		"one proxy uses the last entry":           {request("172.18.0.3:4000", "198.51.100.1"), 1, "198.51.100.1"},
		"forged entries left of ours are ignored": {request("172.18.0.3:4000", "10.0.0.1, 10.0.0.2, 198.51.100.1"), 1, "198.51.100.1"},
		"two proxies use the second from last":    {request("172.18.0.3:4000", "10.9.9.9, 198.51.100.7, 192.0.2.10"), 2, "198.51.100.7"},
		"repeated headers are joined in order":    {request("172.18.0.3:4000", "10.9.9.9", "198.51.100.7, 192.0.2.10"), 2, "198.51.100.7"},
		"short header falls back to the peer":     {request("172.18.0.3:4000", "198.51.100.1"), 2, "172.18.0.3"},
		"missing header falls back to the peer":   {request("172.18.0.3:4000"), 1, "172.18.0.3"},
		"garbage falls back to the peer":          {request("172.18.0.3:4000", "not-an-address"), 1, "172.18.0.3"},
		"ipv6 is grouped by /64":                  {request("172.18.0.3:4000", "2001:db8:1:2:aaaa:bbbb:cccc:dddd"), 1, "2001:db8:1:2::"},
		"mapped ipv4 is unwrapped":                {request("[::ffff:203.0.113.9]:4000"), 0, "203.0.113.9"},
	} {
		if got := clientAddr(test.request, test.hops); got != netip.MustParseAddr(test.want) {
			t.Errorf("%s: got %s, want %s", name, got, test.want)
		}
	}
}

func TestClientLimiterIsolatesClients(t *testing.T) {
	limiter := newClientLimiter(rate.Every(time.Second), 2)
	now := time.Unix(1_700_000_000, 0)
	noisy, quiet := netip.MustParseAddr("198.51.100.1"), netip.MustParseAddr("198.51.100.2")
	if !limiter.allow(noisy, now) || !limiter.allow(noisy, now) {
		t.Fatal("burst must be allowed")
	}
	if limiter.allow(noisy, now) {
		t.Fatal("a client past its burst must be limited")
	}
	if !limiter.allow(quiet, now) {
		t.Fatal("one client's usage must not limit another")
	}
	if !limiter.allow(noisy, now.Add(time.Second)) {
		t.Fatal("allowance must refill over time")
	}
}

func TestClientLimiterBoundsMemory(t *testing.T) {
	limiter := newClientLimiter(rate.Every(time.Second), 1)
	now := time.Unix(1_700_000_000, 0)
	limiter.lastSweep = now
	for i := range maxLimiterClients {
		limiter.clients[netip.AddrFrom4([4]byte{10, byte(i >> 16), byte(i >> 8), byte(i)})] = &clientBucket{limiter: rate.NewLimiter(1, 1), seen: now}
	}
	first, second := netip.MustParseAddr("198.51.100.1"), netip.MustParseAddr("198.51.100.2")
	if !limiter.allow(first, now) || limiter.allow(second, now) {
		t.Fatal("untracked clients must share one bucket once the table is full")
	}
	if len(limiter.clients) != maxLimiterClients {
		t.Fatal("the table must not grow past its bound")
	}
	if !limiter.allow(second, now.Add(limiterIdle)) || len(limiter.clients) != 1 {
		t.Fatal("idle clients must be evicted")
	}
}

func TestLoginLimitIsPerClient(t *testing.T) {
	config := testConfig()
	config.ProxyHops = 1
	router := New(config, nil).Routes()
	callback := func(client string) int {
		r := httptest.NewRequest("GET", "/github/callback?state=wrong", nil)
		r.Header.Set("X-Forwarded-For", client)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w.Code
	}
	limited := false
	for range 20 {
		limited = limited || callback("198.51.100.1") == 429
	}
	if !limited {
		t.Fatal("a flooding client must be rate limited")
	}
	if code := callback("198.51.100.2"); code != 303 {
		t.Fatalf("another client must still reach sign-in, got %d", code)
	}
	w := httptest.NewRecorder()
	webhook := httptest.NewRequest("POST", "/github/webhook", nil)
	webhook.Header.Set("X-Forwarded-For", "192.0.2.50")
	router.ServeHTTP(w, webhook)
	if w.Code == 429 {
		t.Fatal("webhook deliveries must not be limited by another client's traffic")
	}
}
