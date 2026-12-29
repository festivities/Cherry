package httpx

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"cherry/internal/config"
)

func TestClientIP(t *testing.T) {
	prev := config.Current()
	t.Cleanup(func() { config.Activate(prev) })

	req := func(remote string, cf ...string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/arts_item_dress_1/dp.png", nil)
		r.RemoteAddr = remote
		for _, v := range cf {
			r.Header.Add("CF-Connecting-IP", v)
		}
		return r
	}

	// Default (trust off): never trusts CF-Connecting-IP even from a Cloudflare edge IP.
	config.Activate(config.Config{TrustCloudflare: false})
	if got := ClientIP(req("104.16.1.2:44321", "203.0.113.5")); got != "104.16.1.2" {
		t.Fatalf("trust off = %q, want peer 104.16.1.2", got)
	}

	// Trust on: accepts valid CF-Connecting-IP from Cloudflare IPv4/IPv6 peers, refuses spoofing from others.
	config.Activate(config.Config{TrustCloudflare: true})
	cases := []struct {
		name   string
		remote string
		cf     []string
		want   string
	}{
		{"cf ipv4 valid", "104.16.1.2:44321", []string{"203.0.113.5"}, "203.0.113.5"},
		{"cf ipv6 valid", "[2606:4700::1234]:51234", []string{"2001:db8::9"}, "2001:db8::9"},
		{"cf mapped ipv4", "[::ffff:172.64.10.2]:51234", []string{"198.51.100.7"}, "198.51.100.7"},
		{"non-cf spoofed", "198.51.100.99:44321", []string{"203.0.113.5"}, "198.51.100.99"},
		{"cf missing header", "104.16.1.2:44321", nil, "104.16.1.2"},
		{"cf malformed header", "104.16.1.2:44321", []string{"203.0.113.5, 1.2.3.4"}, "104.16.1.2"},
		{"cf multiple headers", "104.16.1.2:44321", []string{"203.0.113.5", "198.51.100.1"}, "104.16.1.2"},
	}
	for _, tc := range cases {
		if got := ClientIP(req(tc.remote, tc.cf...)); got != tc.want {
			t.Errorf("%s: ClientIP = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestPlayerAddr: X-Strawberry counts only from the web bridge's addresses, once and with a valid address.
func TestPlayerAddr(t *testing.T) {
	prev := config.Current()
	t.Cleanup(func() { config.Activate(prev) })
	config.Activate(config.Config{WebBridge: []netip.Prefix{netip.MustParsePrefix("127.77.0.0/24"), netip.MustParsePrefix("192.0.2.7/32")}})
	cases := []struct {
		name   string
		remote string
		header []string
		want   string
	}{
		{"bridge", "127.77.0.1:4000", []string{"aid=7301 ip=203.0.113.5"}, "203.0.113.5"},
		{"bridge, no avatar yet", "127.77.0.64:4000", []string{"ip=203.0.113.5"}, "203.0.113.5"},
		{"bridge, ipv6 browser", "127.77.0.9:4000", []string{"aid=7301 ip=2001:db8::9"}, "2001:db8::9"},
		{"bridge, mapped peer and browser", "[::ffff:127.77.0.9]:4000", []string{"ip=::ffff:203.0.113.5"}, "203.0.113.5"},
		{"bridge, no header", "127.77.0.1:4000", nil, "127.77.0.1:4000"},
		{"bridge, no ip", "127.77.0.1:4000", []string{"aid=7301"}, "127.77.0.1:4000"},
		{"bridge, bad ip", "127.77.0.1:4000", []string{"ip=203.0.113.5,1.2.3.4"}, "127.77.0.1:4000"},
		{"bridge, two headers", "127.77.0.1:4000", []string{"ip=203.0.113.5", "ip=198.51.100.1"}, "127.77.0.1:4000"},
		{"public peer", "198.51.100.99:4000", []string{"aid=7301 ip=203.0.113.5"}, "198.51.100.99:4000"},
		{"other loopback peer", "127.0.0.1:4000", []string{"aid=7301 ip=203.0.113.5"}, "127.0.0.1:4000"},
		{"bridge on another machine", "192.0.2.7:4000", []string{"aid=7301 ip=203.0.113.5"}, "203.0.113.5"},
		{"its neighbour", "192.0.2.8:4000", []string{"aid=7301 ip=203.0.113.5"}, "192.0.2.8:4000"},
		{"next network", "127.77.1.1:4000", []string{"aid=7301 ip=203.0.113.5"}, "127.77.1.1:4000"},
	}
	for _, tc := range cases {
		r := httptest.NewRequest(http.MethodGet, "/v4/checkSession", nil)
		r.RemoteAddr = tc.remote
		for _, v := range tc.header {
			r.Header.Add("X-Strawberry", v)
		}
		if got := PlayerAddr(r); got != tc.want {
			t.Errorf("%s: PlayerAddr = %q, want %q", tc.name, got, tc.want)
		}
	}
	config.Activate(config.Config{}) // no bridge: nobody is trusted
	r := httptest.NewRequest(http.MethodGet, "/v4/checkSession", nil)
	r.RemoteAddr = "127.77.0.1:4000"
	r.Header.Set("X-Strawberry", "ip=203.0.113.5")
	if got := PlayerAddr(r); got != r.RemoteAddr {
		t.Errorf("no bridge set: PlayerAddr = %q", got)
	}
}
