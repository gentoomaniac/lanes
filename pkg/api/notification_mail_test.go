package api_test

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
)

const mailSettingsPath = "/api/me/notification-settings"

var confirmationLink = regexp.MustCompile(`/settings/(?:preferences|security)\?confirm-mail=([A-Za-z0-9_-]+)(?:&for=([a-z-]+))?`)

// confirmationTokenIn returns the token of the n-th mail the server received (1 is the first).
func (m mailEnv) confirmationTokenIn(n int) string {
	m.t.Helper()
	got := m.smtp.WaitForMessages(m.t, n)
	found := confirmationLink.FindStringSubmatch(got[n-1].Text(m.t))
	if found == nil {
		m.t.Fatalf("no confirmation link in the mail:\n%s", got[n-1].Text(m.t))
	}
	return found[1]
}

// askForCopies turns copies on and expects the answer for an address that is not confirmed.
func askForCopies(user *client) {
	answer := user.expect(http.StatusConflict, "PATCH", mailSettingsPath, obj{"mail_notifications": true})
	if answer["confirmation_sent"] != true {
		user.t.Fatalf("answer: %v", answer)
	}
}

func TestTheOldConfirmationPathStillWorks(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	askForCopies(bob)
	m.smtp.WaitForMessages(t, 1)

	bob.expectStatus(http.StatusNoContent, "POST", "/api/me/notification-mail/confirm", obj{"token": m.confirmationTokenIn(1)})
	if got := bob.expect(http.StatusOK, "GET", mailSettingsPath, nil); got["mail_confirmed"] != true {
		t.Fatalf("after confirming on the old path: %v", got)
	}
}

func TestMailCopiesStayOffUntilTheAddressIsConfirmed(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")

	settings := bob.expect(http.StatusOK, "GET", mailSettingsPath, nil)
	if settings["mail_notifications"] != false || settings["mail_confirmed"] != false || settings["mail_digest_minutes"] != float64(10) ||
		settings["mail_mentions"] != true || settings["mail_added"] != true || settings["mail_due_soon"] != true || settings["mail_card_updates"] != true {
		t.Fatalf("default mail settings: %v", settings)
	}

	askForCopies(bob)
	if got := bob.expect(http.StatusOK, "GET", mailSettingsPath, nil); got["mail_notifications"] != false {
		t.Fatalf("copies are on without a confirmed address: %v", got)
	}
	messages := m.smtp.WaitForMessages(t, 1)
	if messages[0].To != "bob@example.com" {
		t.Errorf("the confirmation went to %q", messages[0].To)
	}
	token := m.confirmationTokenIn(1)

	// Confirming proves the address and nothing more: the person turns copies on next.
	bob.expectStatus(http.StatusNoContent, "POST", "/api/me/email/confirm", obj{"token": token})
	confirmed := bob.expect(http.StatusOK, "GET", mailSettingsPath, nil)
	if confirmed["mail_confirmed"] != true || confirmed["mail_notifications"] != false {
		t.Fatalf("after confirming: %v", confirmed)
	}
	bob.expectStatus(http.StatusBadRequest, "POST", "/api/me/email/confirm", obj{"token": token})

	on := bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"mail_notifications": true, "mail_digest_minutes": 30})
	if on["mail_notifications"] != true || on["mail_digest_minutes"] != float64(30) {
		t.Fatalf("turned on: %v", on)
	}
	if n := m.count(`SELECT count(*) FROM users WHERE id = $1 AND notification_mail_since IS NOT NULL`, bob.id); n != 1 {
		t.Error("turning copies on did not record when")
	}
	if len(m.smtp.Messages()) != 1 {
		t.Error("turning copies on with a confirmed address sent another confirmation")
	}
}

func TestConfirmationIsForTheUserAndTheAddressItWasSentTo(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	cleo := m.register("cleo")
	askForCopies(bob)
	token := m.confirmationTokenIn(1)

	// Someone else's session cannot use it, and trying does not burn it.
	cleo.expectStatus(http.StatusBadRequest, "POST", "/api/me/email/confirm", obj{"token": token})
	bob.expectStatus(http.StatusBadRequest, "POST", "/api/me/email/confirm", obj{"token": "short"})

	// An address that changed since the mail is not confirmed by it.
	m.exec(`UPDATE users SET email = 'bob@elsewhere.example' WHERE id = $1`, bob.id)
	bob.expectStatus(http.StatusBadRequest, "POST", "/api/me/email/confirm", obj{"token": token})
	if got := bob.expect(http.StatusOK, "GET", mailSettingsPath, nil); got["mail_confirmed"] != false {
		t.Fatalf("a link for the old address confirmed the new one: %v", got)
	}
}

func TestConfirmationExpiresAndTheNewestLinkWins(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	askForCopies(bob)
	first := m.confirmationTokenIn(1)
	askForCopies(bob)
	second := m.confirmationTokenIn(2)

	bob.expectStatus(http.StatusBadRequest, "POST", "/api/me/email/confirm", obj{"token": first})
	m.exec(`UPDATE email_confirmations SET expires_at = now() - interval '1 second'`)
	bob.expectStatus(http.StatusBadRequest, "POST", "/api/me/email/confirm", obj{"token": second})
}

func TestConfirmationMailsAreCappedAtThreeADay(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	for range 3 {
		askForCopies(bob)
	}
	bob.expectStatus(http.StatusTooManyRequests, "PATCH", mailSettingsPath, obj{"mail_notifications": true})
	if got := len(m.smtp.WaitForMessages(t, 3)); got != 3 {
		t.Errorf("%d confirmation mails", got)
	}
	// Another account has its own count.
	askForCopies(m.register("cleo"))
}

func TestMailCopiesCannotBeTurnedOnWhileMailIsOff(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	bob := e.register("bob")
	bob.expectStatus(http.StatusBadRequest, "PATCH", mailSettingsPath, obj{"mail_notifications": true})
	bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"mail_notifications": false})
}

func TestUserMailSettingsAreValidated(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	for _, minutes := range []int{0, 1, 7, 15, 120} {
		bob.expectStatus(http.StatusBadRequest, "PATCH", mailSettingsPath, obj{"mail_digest_minutes": minutes})
	}
	for _, minutes := range []int{5, 10, 30, 60} {
		bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"mail_digest_minutes": minutes})
	}
	changed := bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"mail_mentions": false, "mail_added": false})
	if changed["mail_mentions"] != false || changed["mail_added"] != false || changed["mail_due_soon"] != true {
		t.Fatalf("kinds: %v", changed)
	}
}

func TestTokensMayTurnMailCopiesOffAndNothingElse(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	askForCopies(bob)
	bob.expectStatus(http.StatusNoContent, "POST", "/api/me/email/confirm", obj{"token": m.confirmationTokenIn(1)})
	bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"mail_notifications": true})
	token := createToken(t, bob, "script", nil)
	bot := strOf(t, bob.expect(http.StatusCreated, "POST", "/api/bots", obj{"name": "Triage"}), "id")
	botToken := strOf(t, bob.expect(http.StatusCreated, "POST", "/api/bots/"+bot+"/tokens", obj{"name": "ci", "scope": "write"}), "token")

	for name, token := range map[string]string{"user token": token, "bot token": botToken} {
		for _, body := range []obj{
			{"mail_notifications": true},
			{"mail_mentions": false},
			{"mail_digest_minutes": 5},
			{"mail_notifications": false, "mail_added": false},
		} {
			if status, _ := m.withToken(token, "PATCH", mailSettingsPath, body); status != http.StatusForbidden {
				t.Errorf("%s: PATCH %v: %d, want 403", name, body, status)
			}
		}
		if status, _ := m.withToken(token, "POST", "/api/me/email/confirm", obj{"token": "x"}); status != http.StatusForbidden {
			t.Errorf("%s: confirm: %d, want 403", name, status)
		}
		if status, _ := m.withToken(token, "POST", "/api/me/email/confirmation", obj{"for": "two-factor"}); status != http.StatusForbidden {
			t.Errorf("%s: send the confirmation: %d, want 403", name, status)
		}
	}
	if got := bob.expect(http.StatusOK, "GET", mailSettingsPath, nil); got["mail_notifications"] != true || got["mail_mentions"] != true {
		t.Fatalf("a refused patch changed the settings: %v", got)
	}

	// Watching is still the token's.
	if status, _ := m.withToken(token, "PATCH", mailSettingsPath, obj{"watch_created_cards": false}); status != http.StatusOK {
		t.Errorf("a token must keep changing the watch settings: %d", status)
	}
	if status, got := m.withToken(token, "PATCH", mailSettingsPath, obj{"mail_notifications": false}); status != http.StatusOK || got["mail_notifications"] != false {
		t.Errorf("a token turns copies off: %d %v", status, got)
	}
	m.newClient().expectStatus(http.StatusUnauthorized, "POST", "/api/me/email/confirm", obj{"token": "x"})
	m.newClient().expectStatus(http.StatusUnauthorized, "POST", "/api/me/email/confirmation", obj{"for": "two-factor"})
}

func TestTheSendRouteMailsTheLinkOfEachPurpose(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	// An absent "for" is the mail copies', and the three of a day are all there is.
	bob.expectStatus(http.StatusNoContent, "POST", "/api/me/email/confirmation", obj{})
	bob.expectStatus(http.StatusNoContent, "POST", "/api/me/email/confirmation", obj{"for": "summary"})
	bob.expectStatus(http.StatusNoContent, "POST", "/api/me/email/confirmation", obj{"for": "two-factor"})
	bob.expectStatus(http.StatusTooManyRequests, "POST", "/api/me/email/confirmation", obj{"for": "two-factor"})
	bob.expectStatus(http.StatusBadRequest, "POST", "/api/me/email/confirmation", obj{"for": "something-else"})

	wants := []struct{ forValue, page, line string }{
		{"mail-copies", "/settings/preferences", "a copy of your Lanes notifications"},
		{"summary", "/settings/preferences", "a summary of your Lanes cards"},
		{"two-factor", "/settings/security", "to turn on two-step verification for your Lanes account"},
	}
	messages := m.smtp.WaitForMessages(t, len(wants))
	for i, want := range wants {
		text := messages[i].Text(t)
		found := confirmationLink.FindStringSubmatch(text)
		if found == nil || found[2] != want.forValue || !strings.Contains(text, want.page+"?confirm-mail=") || !strings.Contains(text, want.line) {
			t.Errorf("mail %d for %s: %s", i+1, want.forValue, text)
		}
	}

	// The token is the same kind for all of them, and confirming for two-step turns no copies on.
	bob.expectStatus(http.StatusNoContent, "POST", "/api/me/email/confirm", obj{"token": m.confirmationTokenIn(3)})
	got := bob.expect(http.StatusOK, "GET", mailSettingsPath, nil)
	if got["mail_confirmed"] != true || got["mail_notifications"] != false || got["daily_summary"] != false {
		t.Fatalf("after confirming for two-step verification: %v", got)
	}
}

func TestTheSendRouteIsAConflictWhileMailIsOff(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.register("ada").expectStatus(http.StatusConflict, "POST", "/api/me/email/confirmation", obj{"for": "two-factor"})
}
