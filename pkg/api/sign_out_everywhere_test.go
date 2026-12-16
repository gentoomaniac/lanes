package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/config"
)

// breachFixture gives bob a second session, an API token, a bot with a token, an invite and a
// linked Google login, and alice the same (except the bot and the second session).
type breachFixture struct {
	bob, bobSecondDevice, alice *client
	bobToken, botToken          string
	aliceToken                  string
}

func newBreachFixture(t *testing.T, e *env) breachFixture {
	t.Helper()
	f := breachFixture{bob: e.register("bob"), alice: e.register("alice")}
	f.bobSecondDevice = e.login("bob")
	f.bobToken = createToken(t, f.bob, "ci", nil)
	f.aliceToken = createToken(t, f.alice, "ci", nil)
	_, f.botToken = newBot(t, e, f.bob, "Triage", "")
	_, err := e.pool.Exec(t.Context(), `INSERT INTO invites (token_hash, created_by, expires_at, max_uses)
		SELECT sha256(email::bytea), id, now() + interval '1 day', 1 FROM users WHERE email IN ('bob@example.com', 'alice@example.com')`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.pool.Exec(t.Context(), `INSERT INTO external_identities (provider, issuer, subject, user_id)
		SELECT 'google', 'issuer', 'subject-' || name, id FROM users WHERE name IN ('bob', 'alice')`)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestSignOutEverywhereEndsEverySessionTokenAndInvite(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBreachFixture(t, e)

	// A session that did not just confirm its password is asked to; a token cannot do it at all.
	e.endSudo()
	f.bob.expectStatus(http.StatusForbidden, "POST", "/api/me/sign-out-everywhere", obj{})
	if status, _ := e.withToken(f.bobToken, "POST", "/api/me/sign-out-everywhere", obj{}); status == http.StatusNoContent {
		t.Fatal("an API token signed its owner out everywhere")
	}
	f.bob.expect(http.StatusOK, "GET", "/api/me", nil)

	f.bob.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": f.bob.password})
	f.bob.expectStatus(http.StatusNoContent, "POST", "/api/me/sign-out-everywhere", obj{})

	f.bob.expectStatus(http.StatusUnauthorized, "GET", "/api/me", nil)
	f.bobSecondDevice.expectStatus(http.StatusUnauthorized, "GET", "/api/me", nil)
	if status, _ := e.withToken(f.bobToken, "GET", "/api/me", nil); status != http.StatusUnauthorized {
		t.Errorf("bob's token after signing out everywhere: %d", status)
	}
	if status, _ := e.withToken(f.botToken, "GET", "/api/me", nil); status != http.StatusUnauthorized {
		t.Errorf("token of bob's bot: %d", status)
	}
	// Without the unlink choice the logins stay, and bob can log in again.
	e.login("bob").expect(http.StatusOK, "GET", "/api/me", nil)
	if n := e.count(`SELECT count(*) FROM external_identities WHERE subject = 'subject-bob'`); n != 1 {
		t.Errorf("bob's linked logins: %d, want 1", n)
	}
	if n := e.count(`SELECT count(*) FROM invites i JOIN users u ON u.id = i.created_by WHERE u.name = 'bob' AND i.revoked_at IS NULL`); n != 0 {
		t.Errorf("bob's live invites: %d, want 0", n)
	}

	f.alice.expect(http.StatusOK, "GET", "/api/me", nil)
	if status, _ := e.withToken(f.aliceToken, "GET", "/api/me", nil); status != http.StatusOK {
		t.Errorf("alice's token: %d, want 200", status)
	}
	if n := e.count(`SELECT count(*) FROM invites i JOIN users u ON u.id = i.created_by WHERE u.name = 'alice' AND i.revoked_at IS NULL`); n != 1 {
		t.Errorf("alice's live invites: %d, want 1", n)
	}

	row := e.onlyAuditRow("auth.signed_out_everywhere")
	if row.TargetID != f.bob.id || row.Details["sessions_ended"] != float64(2) {
		t.Errorf("audit row: %+v", row)
	}
}

func TestSignOutEverywhereUnlinksLoginsOnlyWhenAsked(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBreachFixture(t, e)

	f.bob.expectStatus(http.StatusNoContent, "POST", "/api/me/sign-out-everywhere", obj{"unlink_providers": true})

	if n := e.count(`SELECT count(*) FROM external_identities WHERE subject = 'subject-bob'`); n != 0 {
		t.Errorf("bob's linked logins: %d, want 0", n)
	}
	if n := e.count(`SELECT count(*) FROM external_identities WHERE subject = 'subject-alice'`); n != 1 {
		t.Errorf("alice's linked logins: %d, want 1", n)
	}
	providers, _ := e.onlyAuditRow("auth.signed_out_everywhere").Details["identities_unlinked"].([]any)
	if len(providers) != 1 || providers[0] != "google" {
		t.Errorf("audit row lists %v as unlinked", providers)
	}
}

func TestSignOutEverywhereKeepsLoginsOfAnAccountWithoutPassword(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBreachFixture(t, e)
	if _, err := e.pool.Exec(t.Context(), `UPDATE users SET password_hash = '!' WHERE name = 'bob'`); err != nil {
		t.Fatal(err)
	}

	f.bob.expectStatus(http.StatusConflict, "POST", "/api/me/sign-out-everywhere", obj{"unlink_providers": true})

	f.bob.expect(http.StatusOK, "GET", "/api/me", nil)
	if n := e.count(`SELECT count(*) FROM external_identities WHERE subject = 'subject-bob'`); n != 1 {
		t.Errorf("bob's linked logins: %d, want 1", n)
	}
	// Signing out is fine: the provider still logs them in.
	f.bob.expectStatus(http.StatusNoContent, "POST", "/api/me/sign-out-everywhere", obj{})
}

func TestSignOutEverywhereMailsTheUser(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	before := len(m.smtp.Messages())

	bob.expectStatus(http.StatusNoContent, "POST", "/api/me/sign-out-everywhere", obj{"unlink_providers": true})

	message := m.smtp.WaitForMessages(t, before+1)[before]
	text := message.Text(t)
	for _, want := range []string{"Hello bob", "All your sessions were ended", "unlinked", "https://lanes.example.com/login"} {
		if !strings.Contains(text, want) {
			t.Errorf("mail lacks %q: %s", want, text)
		}
	}
}

func TestSignOutEverywhereEndsResetLinksIssuedBefore(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	token := m.requestResetToken("bob@example.com")

	bob.expectStatus(http.StatusNoContent, "POST", "/api/me/sign-out-everywhere", obj{"unlink_providers": false})

	m.reset(http.StatusBadRequest, token, "a-thief-chosen-password")
	if m.canLogIn("bob@example.com", "a-thief-chosen-password") {
		t.Error("a reset link issued before the sign-out set a new password")
	}
	// A link asked for afterwards is the way back in.
	m.reset(http.StatusNoContent, m.requestResetToken("bob@example.com"), "a-fresh-password")
}

func TestSignOutEverywhereMailIsLimitedButTheSignOutIsNot(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	before := len(m.smtp.Messages())

	for range 4 {
		bob.expect(http.StatusOK, "POST", "/api/auth/login", obj{"email": "bob@example.com", "password": bob.password})
		bob.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": bob.password})
		bob.expectStatus(http.StatusNoContent, "POST", "/api/me/sign-out-everywhere", obj{})
		bob.expectStatus(http.StatusUnauthorized, "GET", "/api/me", nil)
	}

	// The fourth was suppressed before its mail was started, so the third is the last one.
	m.smtp.WaitForMessages(t, before+3)
	if got := len(m.smtp.Messages()) - before; got != 3 {
		t.Errorf("%d sign-out mails, want 3", got)
	}
}

func TestSignOutEverywhereEndsAPendingLink(t *testing.T) {
	t.Parallel()
	e := newGoogleEnv(t, config.Config{})
	e.register("admin")
	alice := e.register("alice")
	alice.noRedirects()

	location := e.finishLinkAfterEndingTheSession(t, alice, func() {
		alice.expectStatus(http.StatusNoContent, "POST", "/api/me/sign-out-everywhere", obj{"unlink_providers": true})
	})

	if !strings.Contains(location, "oidc_error=") || e.count(`SELECT count(*) FROM external_identities`) != 0 {
		t.Errorf("a link started before signing out everywhere finished: %q", location)
	}
}
