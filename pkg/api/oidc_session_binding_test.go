package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/config"
)

// A link or re-authentication belongs to the session that started it: when that session ends and
// the same person logs in again, the pending provider login must not finish in the new session.

func (e *env) count(query string) (n int) {
	e.t.Helper()
	if err := e.pool.QueryRow(e.t.Context(), query).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// finishLinkAfterEndingTheSession starts linking Google as alice, ends her session with end, logs
// her in again and returns where the callback of the old link sends her.
func (e *oidcEnv) finishLinkAfterEndingTheSession(t *testing.T, alice *client, end func()) string {
	t.Helper()
	authURL, status := e.startBound(t, alice, "/api/me/identities/google/link")
	if status != http.StatusOK {
		t.Fatalf("link start: status %d", status)
	}
	end()
	alice.expect(http.StatusOK, "POST", "/api/auth/login", obj{"email": "alice@example.com", "password": alice.password})
	return e.callback(t, alice, e.authorize(t, alice, authURL, loginOptions{}))
}

func TestPendingLinkDoesNotFinishInALaterSessionOfTheSameAccount(t *testing.T) {
	t.Parallel()
	e := newGoogleEnv(t, config.Config{})
	e.register("admin")
	alice := e.register("alice")
	alice.noRedirects()

	location := e.finishLinkAfterEndingTheSession(t, alice, func() { alice.expectStatus(http.StatusNoContent, "POST", "/api/auth/logout", nil) })

	if !strings.Contains(location, "oidc_error=") {
		t.Errorf("the callback of a link started in an ended session redirected to %q", location)
	}
	if n := e.count(`SELECT count(*) FROM external_identities`); n != 0 {
		t.Errorf("%d identities linked by a pending link of an ended session", n)
	}
}

func TestPendingReauthenticationDoesNotOpenALaterSession(t *testing.T) {
	t.Parallel()
	e := newGoogleEnv(t, config.Config{})
	e.register("admin")
	alice := e.register("alice")
	alice.noRedirects()
	authURL, _ := e.startBound(t, alice, "/api/me/identities/google/link")
	e.callback(t, alice, e.authorize(t, alice, authURL, loginOptions{}))

	var out obj
	if status := alice.do("POST", "/api/me/sudo/oidc", obj{"next": "/b/1", "provider": "google"}, &out); status != http.StatusOK {
		t.Fatalf("re-authentication start: status %d", status)
	}
	alice.expectStatus(http.StatusNoContent, "POST", "/api/auth/logout", nil)
	alice.expect(http.StatusOK, "POST", "/api/auth/login", obj{"email": "alice@example.com", "password": alice.password})

	location := e.callback(t, alice, e.authorize(t, alice, out["url"].(string), loginOptions{}))
	if !strings.Contains(location, "oidc_error=") {
		t.Errorf("the callback of a re-authentication started in an ended session redirected to %q", location)
	}
	alice.expectStatus(http.StatusForbidden, "POST", "/api/me/tokens", obj{"name": "stolen"})
}

func TestPendingLoginsEndWithTheirSession(t *testing.T) {
	t.Parallel()
	e := newGoogleEnv(t, config.Config{})
	e.register("admin")
	alice := e.register("alice")
	alice.noRedirects()
	e.startBound(t, alice, "/api/me/identities/google/link")

	alice.expectStatus(http.StatusNoContent, "POST", "/api/auth/logout", nil)

	if n := e.count(`SELECT count(*) FROM oidc_logins`); n != 0 {
		t.Errorf("%d pending logins left after the session ended", n)
	}
}
