package httpx

import (
	"net/http"
	"net/netip"
	"strings"

	"cherry/internal/config"
)

// cloudflarePrefixes holds Cloudflare's published edge IPv4 and IPv6 CIDR ranges (https://www.cloudflare.com/ips-v4
// and /ips-v6, verified 2026-12-05). ClientIP trusts CF-Connecting-IP only when server.trust-cloudflare is true AND
// the TCP peer is inside one of these prefixes.
var cloudflarePrefixes = mustParsePrefixes([]string{
	// IPv4
	"173.245.48.0/20",
	"103.21.244.0/22",
	"103.22.200.0/22",
	"103.31.4.0/22",
	"141.101.64.0/18",
	"108.162.192.0/18",
	"190.93.240.0/20",
	"188.114.96.0/20",
	"197.234.240.0/22",
	"198.41.128.0/17",
	"162.158.0.0/15",
	"104.16.0.0/13",
	"104.24.0.0/14",
	"172.64.0.0/13",
	"131.0.72.0/22",
	// IPv6
	"2400:cb00::/32",
	"2606:4700::/32",
	"2803:f800::/32",
	"2405:b500::/32",
	"2405:8100::/32",
	"2a06:98c0::/29",
	"2c0f:f248::/32",
})

func mustParsePrefixes(raw []string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(raw))
	for _, s := range raw {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}

// IsCloudflareIP reports whether host (an IP literal, without port) belongs to Cloudflare's published edge ranges.
func IsCloudflareIP(host string) bool {
	addr, err := netip.ParseAddr(strings.TrimSpace(host))
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	for _, p := range cloudflarePrefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// ClientIP returns the effective client IP for rate limiting and address-scoped checks: CF-Connecting-IP when
// server.trust-cloudflare is enabled, the TCP peer is in Cloudflare's ranges, and the header carries exactly one valid
// IP address; otherwise RemoteHost(r.RemoteAddr).
func ClientIP(r *http.Request) string {
	peer := RemoteHost(r.RemoteAddr)
	if !config.TrustCloudflare() || !IsCloudflareIP(peer) {
		return peer
	}
	vals := r.Header.Values("CF-Connecting-IP")
	if len(vals) != 1 {
		return peer
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(vals[0]))
	if err != nil {
		return peer
	}
	return addr.Unmap().String()
}

// webBridge is where Strawberry, the web client's server on the same host, calls from (its internal/bridge/upstream.go). The
// kernel drops packets from outside with a loopback source, so only a program on this host can be in it.
// ponytail: fixed; a Strawberry on another machine needs a setting for its address.
var webBridge = netip.MustParsePrefix("127.77.0.0/24")

// PlayerAddr returns the address a sign-in is recorded with: the browser's address from X-Strawberry ("aid=<aid> ip=<address>",
// the aid is missing before the avatar exists) when the TCP peer is the web bridge and the header is there exactly once with a
// valid address; otherwise r.RemoteAddr. The header of any other peer is ignored: everyone can send it. Rate limits do not use
// this (ClientIP).
func PlayerAddr(r *http.Request) string {
	peer, err := netip.ParseAddr(RemoteHost(r.RemoteAddr))
	if err != nil || !webBridge.Contains(peer.Unmap()) {
		return r.RemoteAddr
	}
	vals := r.Header.Values("X-Strawberry")
	if len(vals) != 1 {
		return r.RemoteAddr
	}
	for _, field := range strings.Fields(vals[0]) {
		if ip, ok := strings.CutPrefix(field, "ip="); ok {
			if addr, err := netip.ParseAddr(ip); err == nil {
				return addr.Unmap().String()
			}
			break
		}
	}
	return r.RemoteAddr
}
