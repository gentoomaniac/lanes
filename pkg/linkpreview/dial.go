package linkpreview

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"syscall"
	"time"

	"github.com/gentoomaniac/lanes/pkg/safenet"
)

const (
	dialTimeout = 5 * time.Second
	// maxDialCandidates is how many of a name's addresses are tried, all within dialTimeout.
	maxDialCandidates = 4
	// maxHeaderBytes bounds the response headers of a page.
	maxHeaderBytes = 64 << 10
)

// guardedDialer connects only to public addresses on the web ports. It resolves names itself and
// dials the address it checked, so a name cannot answer differently between check and connection;
// the Control hook checks the address of every connection again, which covers redirects too.
type guardedDialer struct {
	// lookup resolves a host name; tests replace it.
	lookup func(ctx context.Context, host string) ([]netip.Addr, error)
	// exempt names the "ip:port" addresses that skip the address and port rules, so that tests can
	// use local servers. Only the option AllowForTests sets it; it is nil in production.
	exempt func(hostPort string) bool
}

func newGuardedDialer() *guardedDialer {
	return &guardedDialer{lookup: func(ctx context.Context, host string) ([]netip.Addr, error) {
		return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	}}
}

func (d *guardedDialer) isExempt(hostPort string) bool {
	return d.exempt != nil && d.exempt(hostPort)
}

func (d *guardedDialer) control(_, address string, _ syscall.RawConn) error {
	if d.isExempt(address) {
		return nil
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("refusing to connect to %q: not an IP address", host)
	}
	if !safenet.IsPublicAddress(ip) {
		return fmt.Errorf("refusing to connect to the special address %s", ip)
	}
	return nil
}

func (d *guardedDialer) dialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	// One deadline for the name lookup and every attempt.
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	isExempt := d.isExempt(address)
	if portNumber, _ := strconv.Atoi(port); !isExempt && portNumber != 80 && portNumber != 443 {
		return nil, fmt.Errorf("refusing to connect to port %s: only 80 and 443 are allowed", port)
	}
	ips, err := d.lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("%s has no address", host)
	}
	// One bad answer refuses the name: a mixed answer is how rebinding attacks start.
	for _, ip := range ips {
		if !isExempt && !safenet.IsPublicAddress(ip) {
			return nil, fmt.Errorf("refusing to connect to %s: it resolves to the special address %s", host, ip)
		}
	}
	dialer := &net.Dialer{Control: d.control}
	var errs []error
	for _, ip := range ips[:min(len(ips), maxDialCandidates)] {
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		errs = append(errs, err)
	}
	return nil, errors.Join(errs...)
}

// transport never uses a proxy (the dialer would only see the proxy's address), keeps no idle
// connections and sends no cookies.
func (d *guardedDialer) transport() *http.Transport {
	return &http.Transport{
		DialContext:       d.dialContext,
		DisableKeepAlives: true,
		// No Accept-Encoding and no decoding: the byte limits count what came over the wire, and a
		// small compressed body cannot expand into a large one.
		DisableCompression:     true,
		MaxResponseHeaderBytes: maxHeaderBytes,
		TLSHandshakeTimeout:    dialTimeout,
		ResponseHeaderTimeout:  requestTimeout,
	}
}
