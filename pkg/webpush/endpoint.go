package webpush

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// MaxEndpointLength is the longest subscription address that is accepted.
const MaxEndpointLength = 1024

// KnownServices are the host suffixes of the push services behind the browsers that have Web
// Push: Chromium and Edge (FCM, WNS), Firefox (Mozilla) and Safari (Apple).
var KnownServices = []string{
	"fcm.googleapis.com",
	"updates.push.services.mozilla.com",
	"web.push.apple.com",
	"notify.windows.com",
}

// CheckEndpoint says why a subscription address may not be sent to, or nil when it may. The
// address comes from the browser of a user, so the server must not be led to any other host than
// a push service: https on port 443 only, a host name (no IP address) whose end is a known
// service or one of extraHosts.
func CheckEndpoint(endpoint string, extraHosts []string) error {
	if len(endpoint) > MaxEndpointLength {
		return fmt.Errorf("the endpoint is longer than %d characters", MaxEndpointLength)
	}
	parsed, err := url.Parse(endpoint)
	switch {
	case err != nil:
		return errors.New("the endpoint is not an address")
	case parsed.Scheme != "https":
		return errors.New("the endpoint must be an https address")
	case parsed.User != nil || parsed.Fragment != "" || parsed.Opaque != "":
		return errors.New("the endpoint must have no user name and no fragment")
	case parsed.Port() != "" && parsed.Port() != "443":
		return errors.New("the endpoint must use port 443")
	}
	host := parsed.Hostname()
	if host != strings.ToLower(host) || strings.HasSuffix(host, ".") || !isPlainHostName(host) {
		return errors.New("the endpoint must have a plain lower case host name")
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return errors.New("the endpoint must have a host name, not an IP address")
	}
	for _, suffix := range append(append([]string{}, KnownServices...), extraHosts...) {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return nil
		}
	}
	return errors.New("the endpoint is not at a known push service")
}

// isPlainHostName is true for letters, digits, hyphens and dots, with at least two labels: no
// IPv6 literal, no percent escapes, no Unicode that looks like something else.
func isPlainHostName(host string) bool {
	if strings.Count(host, ".") < 1 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if !isHostLabel(label) {
			return false
		}
	}
	return true
}

func isHostLabel(label string) bool {
	if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
		return false
	}
	for _, c := range label {
		isAllowed := c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-'
		if !isAllowed {
			return false
		}
	}
	return true
}

// ParseExtraHosts reads the host suffixes an admin adds to the known push services: comma
// separated, each with at least two labels and no IP address, wildcard or port. A suffix covers
// its subdomains already. The result is lower case, without duplicates, in the order given.
func ParseExtraHosts(list string) ([]string, error) {
	var hosts []string
	for _, entry := range strings.Split(list, ",") {
		entry = strings.ToLower(strings.TrimSpace(entry))
		if entry == "" {
			continue
		}
		if !isPlainHostName(entry) {
			return nil, fmt.Errorf("%q is not a host name with at least two labels (no wildcard, port or address)", entry)
		}
		if _, err := netip.ParseAddr(entry); err == nil {
			return nil, fmt.Errorf("%q is an IP address", entry)
		}
		// 1.2.3 and 1.2.3.4.5 are no addresses to Go but resolvers read numeric names as such.
		if last := entry[strings.LastIndex(entry, ".")+1:]; strings.Trim(last, "0123456789") == "" {
			return nil, fmt.Errorf("%q ends in a number", entry)
		}
		// A suffix such as co.uk or github.io would let every site under it be a push service.
		if suffix, _ := publicsuffix.PublicSuffix(entry); suffix == entry {
			return nil, fmt.Errorf("%q is a public suffix: name the host of the push service", entry)
		}
		if !slices.Contains(hosts, entry) {
			hosts = append(hosts, entry)
		}
	}
	return hosts, nil
}
