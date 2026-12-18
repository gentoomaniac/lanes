package api_test

import (
	"fmt"
	"net/http"
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/gentoomaniac/lanes/pkg/config"
	"github.com/gentoomaniac/lanes/pkg/mail/mailtest"
)

const resetLinkPrefix = "https://lanes.example.com/reset-password?token="

// findResetToken returns the token of the reset link in a mail, if it holds one.
func findResetToken(t *testing.T, message mailtest.Received) (string, bool) {
	t.Helper()
	_, rest, found := strings.Cut(message.Text(t), resetLinkPrefix)
	if !found {
		return "", false
	}
	token, _, _ := strings.Cut(rest, "\n")
	return strings.TrimSpace(token), true
}

// resetTokenIn returns the token of the reset link in a mail.
func resetTokenIn(t *testing.T, message mailtest.Received) string {
	t.Helper()
	token, found := findResetToken(t, message)
	if !found {
		t.Fatalf("no reset link in %q", message.Text(t))
	}
	return token
}

// forgot asks for a reset mail as a logged-out visitor.
func (m mailEnv) forgot(email string) obj {
	m.t.Helper()
	return m.newClient().expect(http.StatusAccepted, "POST", "/api/auth/forgot", obj{"email": email})
}

// requestResetToken makes the server mail a reset link to the user and returns its token.
func (m mailEnv) requestResetToken(email string) string {
	m.t.Helper()
	before := len(m.smtp.Messages())
	m.forgot(email)
	// Other mail sent in the background (the sign-out notice, say) can arrive in between, so this
	// waits for the message that holds a reset link rather than taking the next one.
	var token string
	waitForState(m.t, "a reset mail", func() (bool, any) {
		messages := m.smtp.Messages()
		for _, message := range messages[before:] {
			if found, ok := findResetToken(m.t, message); ok {
				token = found
				return true, nil
			}
		}
		return false, fmt.Sprintf("%d new messages without a reset link", len(messages)-before)
	})
	return token
}

func (m mailEnv) reset(status int, token, password string) {
	m.t.Helper()
	m.newClient().expect(status, "POST", "/api/auth/reset", obj{"token": token, "password": password})
}

func (m mailEnv) canLogIn(email, password string) bool {
	m.t.Helper()
	return m.newClient().do("POST", "/api/auth/login", obj{"email": email, "password": password}, nil) == http.StatusOK
}

func TestForgotPasswordIsOffWithoutMail(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.register("ada")
	e.newClient().expect(http.StatusNotFound, "POST", "/api/auth/forgot", obj{"email": "ada@example.com"})
}

func TestForgotPasswordAnswersTheSameForEveryone(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	m.register("bob")
	carol := m.register("carol")
	m.admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+carol.id, obj{"deactivated": true})

	known := m.forgot("bob@example.com")
	unknown := m.forgot("nobody@example.com")
	deactivated := m.forgot("carol@example.com")
	if !reflect.DeepEqual(known, unknown) || !reflect.DeepEqual(known, deactivated) {
		t.Errorf("answers differ: %v %v %v", known, unknown, deactivated)
	}
	m.newClient().expect(http.StatusBadRequest, "POST", "/api/auth/forgot", obj{"email": "not-an-email"})

	// The lookups run in the background: once the known account's mail is out, the others had their chance.
	m.smtp.WaitForMessages(t, 1)
	settle(t, "no mail to an unknown or deactivated account")
	messages := m.smtp.Messages()
	if len(messages) != 1 || messages[0].To != "bob@example.com" {
		t.Fatalf("only the active, known account gets a mail: %+v", messages)
	}
}

func TestResetLinkSetsPasswordOnceAndEndsSessions(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	created := m.admin.expect(http.StatusCreated, "POST", "/api/admin/users",
		obj{"email": "eve@example.com", "name": "Eve", "password": "temporary-pass"})
	boardStream := bob.mustOpenStream(createBoard(bob, obj{"title": "Bob's"}))

	token := m.requestResetToken("bob@example.com")
	m.reset(http.StatusBadRequest, token, "short")
	m.reset(http.StatusNoContent, token, "a-brand-new-password")

	bob.expect(http.StatusUnauthorized, "GET", "/api/me", nil)
	boardStream.expectClosed()
	if m.canLogIn("bob@example.com", "password-bob") || !m.canLogIn("bob@example.com", "a-brand-new-password") {
		t.Error("the password was not replaced")
	}
	m.reset(http.StatusBadRequest, token, "another-new-password")
	m.reset(http.StatusBadRequest, "made-up-token", "another-new-password")

	// A reset also lifts the forced password change.
	eveToken := m.requestResetToken("eve@example.com")
	m.reset(http.StatusNoContent, eveToken, "eves-own-password")
	eve := m.newClient()
	if eve.expect(http.StatusOK, "POST", "/api/auth/login", obj{"email": "eve@example.com", "password": "eves-own-password"})["must_change_password"] != false {
		t.Errorf("must_change_password should be cleared for %v", created["id"])
	}
}

func TestResetLinkExpiresAfterAnHour(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	m.register("bob")
	token := m.requestResetToken("bob@example.com")

	var minutes float64
	err := m.pool.QueryRow(t.Context(), `SELECT extract(epoch FROM expires_at - now()) / 60 FROM password_resets`).Scan(&minutes)
	if err != nil || minutes < 59 || minutes > 60 {
		t.Fatalf("expires in %v minutes (%v)", minutes, err)
	}
	if _, err := m.pool.Exec(t.Context(), `UPDATE password_resets SET expires_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	m.reset(http.StatusBadRequest, token, "a-brand-new-password")
	if !m.canLogIn("bob@example.com", "password-bob") {
		t.Error("an expired link must not change the password")
	}
}

func TestResetLinkIsReplacedByTheNextOne(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	m.register("bob")
	first := m.requestResetToken("bob@example.com")
	second := m.requestResetToken("bob@example.com")

	m.reset(http.StatusBadRequest, first, "a-brand-new-password")
	m.reset(http.StatusNoContent, second, "a-brand-new-password")
}

func TestResetLinkDiesWithPasswordChangeAndDeactivation(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")

	token := m.requestResetToken("bob@example.com")
	bob.expect(http.StatusOK, "PATCH", "/api/me", obj{"password": "changed-by-bob", "current_password": "password-bob"})
	m.reset(http.StatusBadRequest, token, "a-brand-new-password")

	token = m.requestResetToken("bob@example.com")
	m.admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+bob.id, obj{"deactivated": true})
	m.admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+bob.id, obj{"deactivated": false})
	m.reset(http.StatusBadRequest, token, "a-brand-new-password")

	token = m.requestResetToken("bob@example.com")
	m.admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+bob.id, obj{"password": "set-by-the-admin"})
	m.reset(http.StatusBadRequest, token, "a-brand-new-password")
}

func TestDeactivatedAccountCannotUseAnIssuedLink(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	m.register("bob")
	token := m.requestResetToken("bob@example.com")

	// Deactivation through the API deletes the token; this checks the guard at use time.
	if _, err := m.pool.Exec(t.Context(), `UPDATE users SET deactivated = true WHERE email = 'bob@example.com'`); err != nil {
		t.Fatal(err)
	}
	m.reset(http.StatusBadRequest, token, "a-brand-new-password")
}

func TestForgotPasswordIsRateLimited(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	m.register("bob")
	m.register("carol")

	for range 4 {
		m.forgot("bob@example.com")
	}
	// Bob's fourth request got no mail; carol's is the proof that the others were processed.
	m.forgot("carol@example.com")
	m.smtp.WaitForMessages(t, 4)
	settle(t, "no fourth mail to bob")
	recipients := map[string]int{}
	for _, message := range m.smtp.Messages() {
		recipients[message.To]++
	}
	if !reflect.DeepEqual(recipients, map[string]int{"bob@example.com": 3, "carol@example.com": 1}) {
		t.Errorf("mails per recipient: %v, want 3 for bob (the limit per hour) and 1 for carol", recipients)
	}

	anonymous := m.newClient()
	for i := range 15 { // 5 requests are used up above
		anonymous.expect(http.StatusAccepted, "POST", "/api/auth/forgot", obj{"email": path("nobody%d@example.com", i)})
	}
	anonymous.expect(http.StatusTooManyRequests, "POST", "/api/auth/forgot", obj{"email": "nobody-else@example.com"})
}

// The test server is reached over loopback, which this test trusts like the pod does, so the
// last X-Forwarded-For entry is the client.
func TestForgotPasswordLimitIsPerClientBehindAProxy(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t, withConfig(config.Config{
		RegistrationMode: config.RegistrationOpen, MaxUploadMB: 1,
		TrustedProxies: config.TrustedProxies{netip.MustParsePrefix("127.0.0.1/32")},
	}))
	first, second := m.newClient(), m.newClient()
	first.forwardedFor, second.forwardedFor = "203.0.113.1", "203.0.113.2"

	for i := range 20 {
		first.expect(http.StatusAccepted, "POST", "/api/auth/forgot", obj{"email": path("nobody%d@example.com", i)})
	}
	first.expect(http.StatusTooManyRequests, "POST", "/api/auth/forgot", obj{"email": "nobody-else@example.com"})
	second.expect(http.StatusAccepted, "POST", "/api/auth/forgot", obj{"email": "nobody@example.com"})

	// A made-up first entry does not give the first client a fresh limit.
	first.forwardedFor = "198.51.100.9, 203.0.113.1"
	first.expect(http.StatusTooManyRequests, "POST", "/api/auth/forgot", obj{"email": "nobody-else@example.com"})
}

func TestForgotPasswordHidesSMTPFailures(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	m.register("bob")
	m.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"smtp_port": 1})
	if got := m.forgot("bob@example.com"); got == nil {
		t.Fatal("no answer")
	}
}

func TestAdminSendsResetLink(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	carol := m.register("carol")
	linkPath := "/api/admin/users/" + bob.id + "/reset-link"

	carol.expect(http.StatusForbidden, "POST", linkPath, nil)
	m.newClient().expect(http.StatusUnauthorized, "POST", linkPath, nil)
	m.admin.expectStatus(http.StatusNotFound, "POST", "/api/admin/users/00000000-0000-0000-0000-000000000000/reset-link", nil)

	m.admin.expectStatus(http.StatusNoContent, "POST", linkPath, nil)
	messages := m.smtp.Messages()
	if len(messages) != 1 || messages[0].To != "bob@example.com" {
		t.Fatalf("messages: %+v", messages)
	}
	// The link, not a password, goes out; bob stays logged in until he uses it.
	bob.expect(http.StatusOK, "GET", "/api/me", nil)
	m.reset(http.StatusNoContent, resetTokenIn(t, messages[0]), "chosen-by-bob")
	bob.expect(http.StatusUnauthorized, "GET", "/api/me", nil)

	m.admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+carol.id, obj{"deactivated": true})
	m.admin.expectStatus(http.StatusConflict, "POST", "/api/admin/users/"+carol.id+"/reset-link", nil)
}

func TestAdminResetLinkNeedsMail(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("ada")
	bob := e.register("bob")
	admin.expectStatus(http.StatusBadRequest, "POST", "/api/admin/users/"+bob.id+"/reset-link", nil)
}

func TestResetAttemptsAreRateLimitedAndNeedAWellFormedToken(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	anonymous := m.newClient()
	for _, malformed := range []string{"", "short", strings.Repeat("a", 44), strings.Repeat("!", 43)} {
		anonymous.expect(http.StatusBadRequest, "POST", "/api/auth/reset", obj{"token": malformed, "password": "a-brand-new-password"})
	}
	unknown := strings.Repeat("a", 43)
	for range 20 {
		anonymous.expect(http.StatusBadRequest, "POST", "/api/auth/reset", obj{"token": unknown, "password": "a-brand-new-password"})
	}
	anonymous.expect(http.StatusTooManyRequests, "POST", "/api/auth/reset", obj{"token": unknown, "password": "a-brand-new-password"})
}

func TestForgotPasswordRefusesOverlongEmail(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	long := strings.Repeat("a", 250) + "@example.com"
	m.newClient().expect(http.StatusBadRequest, "POST", "/api/auth/forgot", obj{"email": long})
}

func TestUnknownAddressesDoNotUseUpAnAccountsMailLimit(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	m.register("bob")
	for i := range 5 {
		m.forgot(path("nobody%d@example.com", i))
	}
	m.forgot("bob@example.com")
	m.smtp.WaitForMessages(t, 1)
}

// TestResetLinkUnlinksLoginsAndEndsBotTokens: the link proves the mailbox but not who registered
// the account, so a login someone linked earlier and the tokens of their bots must not survive.
func TestResetLinkUnlinksLoginsAndEndsBotTokens(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	botID, botToken := newBot(t, m.env, bob, "Triage", "")
	_, adminBotToken := newBot(t, m.env, m.admin, "Other", "")
	_, err := m.pool.Exec(t.Context(), `INSERT INTO invites (token_hash, created_by, expires_at, max_uses)
		SELECT sha256(email::bytea), id, now() + interval '1 day', 1 FROM users WHERE email IN ('bob@example.com', 'ada@example.com')`)
	if err != nil {
		t.Fatal(err)
	}
	for _, link := range [][2]string{{"google", "bob"}, {"github", "bob"}, {"google", "ada"}} {
		_, err := m.pool.Exec(t.Context(),
			`INSERT INTO external_identities (provider, issuer, subject, user_id)
			 SELECT $1, 'issuer', 'subject-' || $2::text, id FROM users WHERE email = $2::text || '@example.com'`, link[0], link[1])
		if err != nil {
			t.Fatal(err)
		}
	}

	// The browser still carries a cookie of a session that has ended; that must not stop the reset.
	token := m.requestResetToken("bob@example.com")
	if _, err := m.pool.Exec(t.Context(), `DELETE FROM sessions`); err != nil {
		t.Fatal(err)
	}
	bob.expect(http.StatusNoContent, "POST", "/api/auth/reset", obj{"token": token, "password": "a-brand-new-password"})

	var bobLogins, adminLogins int
	err = m.pool.QueryRow(t.Context(), `SELECT
		(SELECT count(*) FROM external_identities WHERE subject = 'subject-bob'),
		(SELECT count(*) FROM external_identities WHERE subject = 'subject-ada')`).Scan(&bobLogins, &adminLogins)
	if err != nil || bobLogins != 0 || adminLogins != 1 {
		t.Errorf("linked logins left: bob %d (want 0), ada %d (want 1), error %v", bobLogins, adminLogins, err)
	}
	if status, _ := m.withToken(botToken, "GET", "/api/me", nil); status != http.StatusUnauthorized {
		t.Errorf("token of bob's bot after the reset: %d, want 401", status)
	}
	if status, _ := m.withToken(adminBotToken, "GET", "/api/me", nil); status != http.StatusOK {
		t.Errorf("token of another person's bot after the reset: %d, want 200", status)
	}
	// The bot stays; its owner makes a new token.
	bobAgain := m.newClient()
	bobAgain.expect(http.StatusOK, "POST", "/api/auth/login", obj{"email": "bob@example.com", "password": "a-brand-new-password"})
	bobAgain.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": "a-brand-new-password"})
	bobAgain.expect(http.StatusCreated, "POST", "/api/bots/"+botID+"/tokens", obj{"name": "new"})

	var liveInvitesOf []string
	rows, err := m.pool.Query(t.Context(), `SELECT u.name FROM invites i JOIN users u ON u.id = i.created_by WHERE i.revoked_at IS NULL`)
	if err == nil {
		liveInvitesOf, err = pgx.CollectRows(rows, pgx.RowTo[string])
	}
	if err != nil || !reflect.DeepEqual(liveInvitesOf, []string{"ada"}) {
		t.Errorf("invites left after the reset: %v (want only ada's), error %v", liveInvitesOf, err)
	}

	var unlinked []string
	var botTokensRevoked bool
	var invitesRevoked int
	err = m.pool.QueryRow(t.Context(), `SELECT
		ARRAY(SELECT jsonb_array_elements_text(details -> 'identities_unlinked') ORDER BY 1),
		(details ->> 'bot_tokens_revoked')::boolean, (details ->> 'invites_revoked')::int
		FROM audit_log WHERE kind = 'password.reset'`).Scan(&unlinked, &botTokensRevoked, &invitesRevoked)
	if err != nil || !reflect.DeepEqual(unlinked, []string{"github", "google"}) || !botTokensRevoked || invitesRevoked != 1 {
		t.Errorf("audit details: unlinked %v, bot tokens revoked %v, invites revoked %d, error %v", unlinked, botTokensRevoked, invitesRevoked, err)
	}
}

func TestAUsedResetLinkConfirmsTheAddress(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	if got := bob.expect(http.StatusOK, "GET", mailSettingsPath, nil); got["mail_confirmed"] != false {
		t.Fatalf("a new account is unconfirmed: %v", got)
	}
	m.reset(http.StatusNoContent, m.requestResetToken("bob@example.com"), "a-brand-new-password")
	if n := m.count(`SELECT count(*) FROM users WHERE id = $1 AND confirmed_email = email`, bob.id); n != 1 {
		t.Error("a used reset link did not confirm the address")
	}
}
