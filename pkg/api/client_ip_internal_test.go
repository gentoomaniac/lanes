package api

import (
	"net/http"
	"net/netip"
	"testing"
)

func TestClientIP(t *testing.T) {
	t.Parallel()
	loopback := []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("::1/128")}
	traefik := append([]netip.Prefix{netip.MustParsePrefix("10.0.0.0/24")}, loopback...)
	tests := []struct {
		name    string
		trusted []netip.Prefix
		peer    string
		xff     []string
		want    string
	}{
		{"no header", nil, "192.0.2.7:5000", nil, "192.0.2.7"},
		{"no header behind nginx in the pod", loopback, "127.0.0.1:5000", nil, "127.0.0.1"},
		{"nothing is trusted by default, not even loopback", nil, "127.0.0.1:5000", []string{"198.51.100.1"}, "127.0.0.1"},
		{"spoofed header from a direct client", nil, "192.0.2.7:5000", []string{"198.51.100.1"}, "192.0.2.7"},
		{"spoofed header from a direct client, proxy configured elsewhere", traefik, "192.0.2.7:5000", []string{"198.51.100.1"}, "192.0.2.7"},
		{"nginx in the pod, direct LAN client", loopback, "127.0.0.1:5000", []string{"192.168.1.20"}, "192.168.1.20"},
		{"nginx in the pod, client fakes the first entry", loopback, "127.0.0.1:5000", []string{"203.0.113.9, 192.168.1.20"}, "192.168.1.20"},
		{"traefik without the setting is the client", loopback, "127.0.0.1:5000", []string{"203.0.113.5, 10.0.0.3"}, "10.0.0.3"},
		{"traefik chain", traefik, "127.0.0.1:5000", []string{"203.0.113.5, 10.0.0.3"}, "203.0.113.5"},
		{"traefik chain, client fakes an entry", traefik, "127.0.0.1:5000", []string{"198.51.100.1, 203.0.113.5, 10.0.0.3"}, "203.0.113.5"},
		{"several trusted hops", traefik, "127.0.0.1:5000", []string{"203.0.113.5, 10.0.0.9, 10.0.0.3"}, "203.0.113.5"},
		{"several header lines", traefik, "127.0.0.1:5000", []string{"203.0.113.5", "10.0.0.9", "10.0.0.3"}, "203.0.113.5"},
		{"compose peer is trusted by range", traefik, "10.0.0.2:5000", []string{"203.0.113.5, 10.0.0.3"}, "203.0.113.5"},
		{"all hops trusted gives the leftmost", traefik, "127.0.0.1:5000", []string{"10.0.0.8, 10.0.0.9, 10.0.0.3"}, "10.0.0.8"},
		{"garbage in the middle stops the walk", traefik, "127.0.0.1:5000", []string{"203.0.113.5, not-an-ip, 10.0.0.3"}, "10.0.0.3"},
		{"garbage at the end uses the peer", traefik, "127.0.0.1:5000", []string{"203.0.113.5, garbage"}, "127.0.0.1"},
		{"empty entry stops the walk", traefik, "127.0.0.1:5000", []string{"203.0.113.5,, 10.0.0.3"}, "10.0.0.3"},
		{"entry with a port is malformed", traefik, "127.0.0.1:5000", []string{"203.0.113.5:4000, 10.0.0.3"}, "10.0.0.3"},
		{"ipv6 client", traefik, "127.0.0.1:5000", []string{"2001:db8::1, 10.0.0.3"}, "2001:db8::1"},
		{"ipv6 loopback peer", loopback, "[::1]:5000", []string{"2001:DB8:0:0::1"}, "2001:db8::1"},
		{"ipv6 proxy range", []netip.Prefix{netip.MustParsePrefix("fd00::/8")}, "[fd00::5]:5000", []string{"2001:db8::1, fd00::9"}, "2001:db8::1"},
		{"ipv4-mapped client is normalised", traefik, "127.0.0.1:5000", []string{"::ffff:203.0.113.5, 10.0.0.3"}, "203.0.113.5"},
		{"ipv4-mapped proxy is matched", traefik, "127.0.0.1:5000", []string{"203.0.113.5, ::ffff:10.0.0.3"}, "203.0.113.5"},
		{"ipv4-mapped peer", nil, "[::ffff:192.0.2.7]:5000", nil, "192.0.2.7"},
		{"long chain with trusted hops on several lines", traefik, "127.0.0.1:5000", []string{"198.51.100.1, 198.51.100.2", "203.0.113.5, 10.0.0.9", "10.0.0.8,10.0.0.7"}, "203.0.113.5"},
		{"ipv6 zone is dropped", nil, "[fe80::1%eth0]:5000", nil, "fe80::1"},
	}
	for _, test := range tests {
		s := &Server{trustedProxies: test.trusted}
		r := &http.Request{RemoteAddr: test.peer, Header: http.Header{"X-Forwarded-For": test.xff}}
		if got := s.clientIP(r); got != test.want {
			t.Errorf("%s: clientIP = %q, want %q", test.name, got, test.want)
		}
	}
}
