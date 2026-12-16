package api_test

import (
	"net/http"
	"net/netip"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/config"
)

func TestRegistrationIsLimitedPerClientAddress(t *testing.T) {
	t.Parallel()
	cfg := openRegistration
	cfg.TrustedProxies = config.TrustedProxies{netip.MustParsePrefix("127.0.0.1/32")}
	e := newEnv(t, withConfig(cfg), withLimits(limitsOf(func(l *api.Limits) { l.RegistrationsPerAddress = 2 })))
	browser, other := e.newClient(), e.newClient()
	browser.forwardedFor, other.forwardedFor = "2001:db8:1:2::1", "203.0.113.5"

	for i := range 2 {
		browser.expect(http.StatusCreated, "POST", "/api/auth/register",
			obj{"email": path("new%d@example.com", i), "name": "New", "password": "password-new"})
		// Another address of the same IPv6 /64 uses the same budget.
		browser.forwardedFor = "2001:db8:1:2:ffff::9"
	}
	browser.expect(http.StatusTooManyRequests, "POST", "/api/auth/register",
		obj{"email": "one-too-many@example.com", "name": "New", "password": "password-new"})
	other.expect(http.StatusCreated, "POST", "/api/auth/register",
		obj{"email": "elsewhere@example.com", "name": "New", "password": "password-new"})
}
