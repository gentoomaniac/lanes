package trello

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"syscall"
	"time"
)

// deniedIPv4 are the IPv4 blocks of the IANA special-purpose registry (and the multicast and
// reserved space) that are not the public internet.
var deniedIPv4 = mustPrefixes(
	"0.0.0.0/8",       // "this network"
	"10.0.0.0/8",      // private
	"100.64.0.0/10",   // carrier-grade NAT
	"127.0.0.0/8",     // loopback
	"169.254.0.0/16",  // link-local, includes cloud metadata services
	"172.16.0.0/12",   // private
	"192.0.0.0/24",    // IETF protocol assignments
	"192.0.2.0/24",    // documentation
	"192.88.99.0/24",  // 6to4 relays
	"192.168.0.0/16",  // private
	"198.18.0.0/15",   // benchmarking
	"198.51.100.0/24", // documentation
	"203.0.113.0/24",  // documentation
	"224.0.0.0/4",     // multicast
	"240.0.0.0/4",     // reserved, includes the broadcast address
)

// allowedIPv6 is the global unicast space; everything outside it (::1, ::, fc00::/7, fe80::/10,
// fec0::/10, ff00::/8, 64:ff9b::/96 and 64:ff9b:1::/48, IPv4-compatible and other embedded
// forms) is refused without listing it. deniedIPv6 are the special-purpose blocks inside it.
var (
	allowedIPv6 = netip.MustParsePrefix("2000::/3")
	deniedIPv6  = mustPrefixes(
		"2001::/23",     // IETF protocol assignments: Teredo, ORCHID, benchmarking, ...
		"2001:db8::/32", // documentation
		"2002::/16",     // 6to4: embeds an IPv4 address, possibly a private one
		"3fff::/20",     // documentation
	)
)

func mustPrefixes(prefixes ...string) []netip.Prefix {
	parsed := make([]netip.Prefix, len(prefixes))
	for i, prefix := range prefixes {
		parsed[i] = netip.MustParsePrefix(prefix)
	}
	return parsed
}

func isInAny(ip netip.Addr, prefixes []netip.Prefix) bool {
	for _, prefix := range prefixes {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

// isPublicAddress says whether the address is on the public internet.
func isPublicAddress(ip netip.Addr) bool {
	ip = ip.Unmap() // ::ffff:10.0.0.1 is the IPv4 address 10.0.0.1
	if ip.Is4() {
		return !isInAny(ip, deniedIPv4)
	}
	return allowedIPv6.Contains(ip) && !isInAny(ip, deniedIPv6)
}

// refuseSpecialAddress is the dialer's Control hook: it sees the address that is about to be
// connected to, after name resolution, so a name that resolves to a private address (or changes
// its answer between a check and the connection) cannot lead the client into the local network.
func refuseSpecialAddress(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("refusing to connect to %q: not an IP address", host)
	}
	if !isPublicAddress(ip) {
		return fmt.Errorf("refusing to connect to the special address %s", ip)
	}
	return nil
}

// safeTransport is the transport for Trello's real API. It never uses a proxy: through a proxy
// the dialer would only see the proxy's address, not the destination.
func safeTransport() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.ResponseHeaderTimeout = headerTimeout
	transport.DialContext = (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second, Control: refuseSpecialAddress}).DialContext
	return transport
}
