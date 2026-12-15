package api

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// clientIP is the address of the client, the one the rate limits count by.
//
// It starts at the peer address and walks X-Forwarded-For from right to left: as long as the
// current hop is a trusted proxy (an entry of TRUSTED_PROXIES; nothing is trusted by default),
// the entry it added is believed and becomes the current hop. The first untrusted hop is the
// client; when every hop is trusted it is the leftmost entry. A peer that is not trusted gets no
// say: whatever it sends in X-Forwarded-For is ignored, so a direct client cannot choose its
// bucket. An entry that is not an IP address ends the walk at the last good hop.
func (s *Server) clientIP(r *http.Request) string {
	hop, err := netip.ParseAddr(peerHost(r.RemoteAddr))
	if err != nil {
		return r.RemoteAddr
	}
	hop = normalizeAddr(hop)
	headers := r.Header.Values("X-Forwarded-For")
walk:
	for i := len(headers) - 1; s.isTrustedProxy(hop) && i >= 0; i-- {
		// Entries are cut off the end of the header one by one, so a long chain is not split.
		for rest, more := headers[i], true; more; {
			var entry string
			cut := strings.LastIndexByte(rest, ',')
			entry, rest, more = rest[cut+1:], rest[:max(cut, 0)], cut >= 0
			addr, err := netip.ParseAddr(strings.TrimSpace(entry))
			if err != nil {
				break walk
			}
			hop = normalizeAddr(addr)
			if !s.isTrustedProxy(hop) {
				break walk
			}
		}
	}
	return hop.String()
}

// addressBucket is what the per-address limits of login and sign-up count by: an IPv4 address
// by itself, an IPv6 address by its /64, because one subscriber usually holds a whole /64 and
// could otherwise pick a new address for every try. Logs keep the full address.
func addressBucket(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil || addr.Is4() {
		return ip
	}
	return netip.PrefixFrom(addr, 64).Masked().String()
}

func (s *Server) isTrustedProxy(addr netip.Addr) bool {
	for _, prefix := range s.trustedProxies {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// normalizeAddr makes equal addresses compare and print equal: no IPv4-mapped form, no zone.
func normalizeAddr(addr netip.Addr) netip.Addr {
	return addr.Unmap().WithZone("")
}

func peerHost(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return remoteAddr
	}
	return host
}
