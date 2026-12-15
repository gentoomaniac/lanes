package safenet

import (
	"net"
	"net/netip"
	"testing"
)

func TestSpecialAddressesAreRefused(t *testing.T) {
	refused := []string{
		// IPv4: every block of the special-purpose table, at its first and last address.
		"0.0.0.0", "0.255.255.255", "10.0.0.1", "10.255.255.255", "100.64.0.1", "100.127.255.255", "127.0.0.1", "127.255.255.254",
		"169.254.169.254", "172.16.0.1", "172.31.255.255", "192.0.0.1", "192.0.2.1", "192.88.99.1", "192.168.1.1",
		"198.18.0.1", "198.19.255.255", "198.51.100.1", "203.0.113.1", "224.0.0.1", "239.255.255.255", "240.0.0.1", "255.255.255.255",
		// IPv6 outside the global unicast space and the special blocks inside it.
		"::", "::1", "fc00::1", "fd00::1", "fe80::1", "fec0::1", "ff02::1", "64:ff9b::7f00:1", "64:ff9b:1::1", "100::1",
		"2001::1", "2001:1::1", "2001:db8::1", "2002::1", "2002:7f00:1::1", "2002:c0a8:101::1", "3fff::1", "5f00::1",
		// IPv4 inside IPv6.
		"::ffff:127.0.0.1", "::ffff:10.0.0.1", "::ffff:169.254.169.254", "::127.0.0.1",
	}
	for _, address := range refused {
		ip := netip.MustParseAddr(address)
		if IsPublicAddress(ip) {
			t.Errorf("%s should be refused", address)
		}
		if err := RefuseSpecialAddress("tcp", net.JoinHostPort(address, "443"), nil); err == nil {
			t.Errorf("the dialer hook lets %s through", address)
		}
	}
	for _, address := range []string{"104.192.136.1", "52.216.0.1", "8.8.8.8", "2606:4700::1", "2a00:1450:4001::1", "2620:0:860:2::1", "::ffff:8.8.8.8"} {
		if !IsPublicAddress(netip.MustParseAddr(address)) {
			t.Errorf("%s is public", address)
		}
	}
	if err := RefuseSpecialAddress("tcp", "not-an-ip:443", nil); err == nil {
		t.Error("a name instead of an address must be refused")
	}
}
