package api_test

import (
	"crypto/sha256"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/totp"
)

// nextTOTPStep moves the clock to the next 30 second step, so that a code that was just spent is
// followed by one that is not.
func nextTOTPStep(clock *testClock) { clock.advance(30 * time.Second) }

// enrol turns two-step on through the routes, as the page does, and returns the secret and the
// recovery codes. The code of the confirming step is spent, so the clock moves on.
func enrol(t *testing.T, c *client, clock *testClock) (secret []byte, recoveryCodes []string) {
	t.Helper()
	setup := c.expect(http.StatusOK, "POST", "/api/me/two-factor/setup", nil)
	secret, err := totp.DecodeSecret(strOf(t, setup, "secret"))
	if err != nil {
		t.Fatal(err)
	}
	enabled := c.expect(http.StatusOK, "POST", "/api/me/two-factor/enable", obj{"code": totpAt(secret, clock.Now())})
	for _, code := range listOf(t, enabled, "recovery_codes") {
		recoveryCodes = append(recoveryCodes, code.(string))
	}
	nextTOTPStep(clock)
	return secret, recoveryCodes
}

// sessionCookieOf is the session cookie the browser holds.
func sessionCookieOf(t *testing.T, c *client) *http.Cookie {
	t.Helper()
	u, err := url.Parse(c.url)
	if err != nil {
		t.Fatal(err)
	}
	for _, cookie := range c.http.Jar.Cookies(u) {
		if cookie.Name == "lanes_session" {
			return cookie
		}
	}
	t.Fatal("the browser has no session cookie")
	return nil
}

// browserWithCookie is a new browser that holds the given session cookie, like a copy of it.
func (e *env) browserWithCookie(cookie *http.Cookie) *client {
	e.t.Helper()
	c := e.newClient()
	u, err := url.Parse(c.url)
	if err != nil {
		e.t.Fatal(err)
	}
	c.http.Jar.(*cookiejar.Jar).SetCookies(u, []*http.Cookie{cookie})
	return c
}

// insertSession gives the user a session that was made by a login with the method (a provider's
// id, or "password") and is in sudo mode, and returns a browser that holds it.
func (e *env) insertSession(userID, method string) *client {
	e.t.Helper()
	secret := strings.Repeat("s", 43)
	hash := sha256.Sum256([]byte(secret))
	e.exec(`INSERT INTO sessions (token_hash, user_id, expires_at, auth_method, sudo_until)
	        VALUES ($1, $2, now() + interval '1 day', $3, now() + interval '10 minutes')`, hash[:], userID, method)
	return e.browserWithCookie(&http.Cookie{Name: "lanes_session", Value: secret})
}

func TestEnrolmentTurnsTwoStepOnAndRetiresTheOldCookie(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	e := newEnv(t, withClock(clock))
	ada := e.register("ada")
	otherDevice := e.login("ada")
	stream := ada.mustOpenStream(createBoard(ada, obj{"title": "Ada's"}))
	copyOfOldCookie := e.browserWithCookie(sessionCookieOf(t, ada))

	if status := ada.expect(http.StatusOK, "GET", "/api/me/two-factor", nil); status["enabled"] != false || status["recovery_codes_left"] != float64(0) || status["has_password"] != true {
		t.Fatalf("status before: %v", status)
	}

	// A setup turns nothing on, and a new setup replaces the pending secret.
	var first obj
	_, resp := ada.send("POST", "/api/me/two-factor/setup", nil, true, &first)
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("the setup answer may be cached: %q", got)
	}
	if uri := strOf(t, first, "otpauth_uri"); !strings.HasPrefix(uri, "otpauth://totp/Lanes:ada%40example.com?") {
		t.Errorf("otpauth address %q", uri)
	}
	firstSecret, err := totp.DecodeSecret(strOf(t, first, "secret"))
	if err != nil {
		t.Fatal(err)
	}
	e.login("ada")
	secret, err := totp.DecodeSecret(strOf(t, ada.expect(http.StatusOK, "POST", "/api/me/two-factor/setup", nil), "secret"))
	if err != nil || string(secret) == string(firstSecret) {
		t.Fatalf("a second setup kept the first secret (%v)", err)
	}

	ada.expect(http.StatusBadRequest, "POST", "/api/me/two-factor/enable", obj{"code": "12"})
	if wrong := ada.expect(http.StatusUnauthorized, "POST", "/api/me/two-factor/enable", obj{"code": totpAt(firstSecret, clock.Now())}); wrong["code"] != "wrong_code" {
		t.Errorf("the code of the replaced secret: %v", wrong)
	}
	enabled := ada.expect(http.StatusOK, "POST", "/api/me/two-factor/enable", obj{"code": totpAt(secret, clock.Now())})
	codes := listOf(t, enabled, "recovery_codes")
	if len(codes) != 10 {
		t.Fatalf("%d recovery codes", len(codes))
	}
	for _, code := range codes {
		normalised := strings.ReplaceAll(code.(string), "-", "")
		hash := sha256.Sum256([]byte(normalised))
		if len(code.(string)) != 19 || e.count(`SELECT count(*) FROM two_factor_recovery_codes WHERE user_id = $1 AND code_hash = $2`, ada.id, hash[:]) != 1 {
			t.Errorf("recovery code %q is not stored as the hash of its normalised form", code)
		}
	}

	// Enrolling is a change of credentials: other sessions end, the old cookie dies at once, with
	// no grace, its streams end, and the current session carries the stamp of the second step.
	otherDevice.expectStatus(http.StatusUnauthorized, "GET", "/api/me", nil)
	copyOfOldCookie.expectStatus(http.StatusUnauthorized, "GET", "/api/me", nil)
	stream.expectClosed()
	ada.expectStatus(http.StatusOK, "GET", "/api/me", nil)
	if n := e.count(`SELECT count(*) FROM sessions WHERE user_id = $1 AND second_factor_at IS NOT NULL`, ada.id); n != 1 {
		t.Errorf("%d stamped sessions, want 1", n)
	}
	if n := e.count(`SELECT count(*) FROM sessions WHERE user_id = $1`, ada.id); n != 1 {
		t.Errorf("%d sessions after enrolling, want 1", n)
	}
	if status := ada.expect(http.StatusOK, "GET", "/api/me/two-factor", nil); status["enabled"] != true || status["recovery_codes_left"] != float64(10) || status["enabled_at"] == nil {
		t.Fatalf("status after: %v", status)
	}
	if again := ada.expect(http.StatusConflict, "POST", "/api/me/two-factor/setup", nil); again["code"] != "two_factor_on" {
		t.Errorf("a setup while on: %v", again)
	}
	if n := e.count(`SELECT count(*) FROM audit_log WHERE kind = 'auth.two_factor_enabled' AND target_id = $1`, ada.id); n != 1 {
		t.Errorf("%d audit rows for turning two-step on", n)
	}

	// The password login now asks for a code, and a recovery code serves.
	browser := startSecondStep(e, "ada")
	nextTOTPStep(clock)
	if status, out := sendCode(browser, codes[0].(string)); status != http.StatusOK || out["recovery_codes_left"] != float64(9) {
		t.Fatalf("login with a recovery code: %d %v", status, out)
	}
}

func TestTwoStepRoutesAreSessionOnlyAndNeedSudo(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	token := createToken(t, ada, "script", nil)
	routes := []struct{ method, path string }{
		{"GET", "/api/me/two-factor"},
		{"POST", "/api/me/two-factor/setup"},
		{"POST", "/api/me/two-factor/enable"},
		{"POST", "/api/me/two-factor/disable"},
		{"POST", "/api/me/two-factor/recovery-codes"},
	}
	for _, route := range routes {
		if status, _ := e.withToken(token, route.method, route.path, obj{"code": "123456"}); status != http.StatusForbidden {
			t.Errorf("%s %s with a token: %d, want 403", route.method, route.path, status)
		}
	}

	e.endSudo()
	ada.expectStatus(http.StatusOK, "GET", "/api/me/two-factor", nil)
	for _, route := range routes[1:] {
		got := ada.expect(http.StatusForbidden, route.method, route.path, obj{"code": "123456"})
		if got["code"] != "password_required" {
			t.Errorf("%s %s without sudo: %v", route.method, route.path, got)
		}
	}
}

func TestTurningOffAndNewCodesNeedACurrentCodeThatIsSpent(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	e := newEnv(t, withClock(clock))
	ada := e.register("ada")
	secret, codes := enrol(t, ada, clock)
	startSecondStep(e, "ada") // a pending login, which turning off ends

	for _, path := range []string{"/api/me/two-factor/disable", "/api/me/two-factor/recovery-codes"} {
		if got := ada.expect(http.StatusUnauthorized, "POST", path, obj{"code": "000000"}); got["code"] != "wrong_code" {
			t.Errorf("%s with a wrong code: %v", path, got)
		}
		ada.expectStatus(http.StatusBadRequest, "POST", path, obj{"code": ""})
	}

	// A recovery code serves once; the set it came from is replaced.
	renewed := ada.expect(http.StatusOK, "POST", "/api/me/two-factor/recovery-codes", obj{"code": codes[0]})
	if len(listOf(t, renewed, "recovery_codes")) != 10 {
		t.Fatalf("new codes: %v", renewed)
	}
	if got := ada.expect(http.StatusUnauthorized, "POST", "/api/me/two-factor/disable", obj{"code": codes[1]}); got["code"] != "wrong_code" {
		t.Errorf("a code of the replaced set: %v", got)
	}

	// An app code is spent by the action that used it, for every action.
	code := totpAt(secret, clock.Now())
	ada.expect(http.StatusOK, "POST", "/api/me/two-factor/recovery-codes", obj{"code": code})
	if got := ada.expect(http.StatusUnauthorized, "POST", "/api/me/two-factor/disable", obj{"code": code}); got["code"] != "code_used" {
		t.Errorf("the code again: %v", got)
	}
	nextTOTPStep(clock)

	e.endSudo()
	ada.expect(http.StatusForbidden, "POST", "/api/me/two-factor/disable", obj{"code": totpAt(secret, clock.Now())})
	ada.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": ada.password})
	ada.expectStatus(http.StatusNoContent, "POST", "/api/me/two-factor/disable", obj{"code": totpAt(secret, clock.Now())})

	for _, table := range []string{"user_two_factor", "two_factor_recovery_codes", "login_challenges"} {
		if n := e.count(`SELECT count(*) FROM ` + table); n != 0 {
			t.Errorf("%d rows left in %s", n, table)
		}
	}
	e.login("ada") // no second step any more
	for _, kind := range []string{"auth.two_factor_disabled", "auth.two_factor_codes_regenerated"} {
		if e.count(`SELECT count(*) FROM audit_log WHERE kind = $1 AND target_id = $2`, kind, ada.id) == 0 {
			t.Errorf("no audit row %s", kind)
		}
	}
}

func TestAuditRowsOfTheSecondStepHoldNoSecretOrCode(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	e := newEnv(t, withClock(clock))
	ada := e.register("ada")
	setup := ada.expect(http.StatusOK, "POST", "/api/me/two-factor/setup", nil)
	secret, _ := totp.DecodeSecret(strOf(t, setup, "secret"))
	enabled := ada.expect(http.StatusOK, "POST", "/api/me/two-factor/enable", obj{"code": totpAt(secret, clock.Now())})
	ada.expectStatus(http.StatusUnauthorized, "POST", "/api/me/two-factor/disable", obj{"code": "000000"})
	ada.expectStatus(http.StatusUnauthorized, "POST", "/api/me/two-factor/disable", obj{"code": totpAt(secret, clock.Now())})

	var log string
	if err := e.pool.QueryRow(t.Context(), `SELECT coalesce(string_agg(details::text || actor_id::text || target_id, ' '), '') FROM audit_log`).Scan(&log); err != nil {
		t.Fatal(err)
	}
	needles := []string{strings.ReplaceAll(strOf(t, setup, "secret"), " ", ""), totpAt(secret, clock.Now()), "000000"}
	for _, code := range listOf(t, enabled, "recovery_codes") {
		needles = append(needles, code.(string), strings.ReplaceAll(code.(string), "-", ""))
	}
	for _, needle := range needles {
		if strings.Contains(log, needle) {
			t.Errorf("the audit log holds %q", needle)
		}
	}
}

func TestWrongCodesOfTheManagementRoutesCountAgainstTheAccountLimit(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	e := newEnv(t, withClock(clock), withLimits(limitsOf(func(l *api.Limits) { l.TwoFactorWrongPerAccount = 2 })))
	ada := e.register("ada")
	secret, _ := enrol(t, ada, clock)

	ada.expectStatus(http.StatusUnauthorized, "POST", "/api/me/two-factor/disable", obj{"code": "000000"})
	ada.expectStatus(http.StatusUnauthorized, "POST", "/api/me/two-factor/recovery-codes", obj{"code": "000000"})
	ada.expectStatus(http.StatusTooManyRequests, "POST", "/api/me/two-factor/disable", obj{"code": totpAt(secret, clock.Now())})
	// The password login shares the budget.
	browser := startSecondStep(e, "ada")
	if status, _ := sendCode(browser, totpAt(secret, clock.Now())); status != http.StatusTooManyRequests {
		t.Errorf("a code of the login: %d, want 429", status)
	}
}

func TestSessionsThatDidNotPassTheSecondStepCannotMakeTokensOrTurnItOff(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	e := newOIDCEnv(t, withClock(clock))
	ada := e.register("ada")
	secret, _ := e.enableTwoFactor(t, ada.id) // the session of register is from before it
	bot := strOf(t, ada.expect(http.StatusCreated, "POST", "/api/bots", obj{"name": "Triage"}), "id")

	mint := obj{"name": "script", "expires_in_days": nil}
	for name, request := range map[string]func() obj{
		"a token": func() obj { return ada.expect(http.StatusForbidden, "POST", "/api/me/tokens", mint) },
		"a bot token": func() obj {
			return ada.expect(http.StatusForbidden, "POST", "/api/bots/"+bot+"/tokens", obj{"name": "ci", "scope": "write"})
		},
		"turning it off": func() obj {
			return ada.expect(http.StatusForbidden, "POST", "/api/me/two-factor/disable", obj{"code": totpAt(secret, clock.Now())})
		},
		"new codes": func() obj {
			return ada.expect(http.StatusForbidden, "POST", "/api/me/two-factor/recovery-codes", obj{"code": totpAt(secret, clock.Now())})
		},
		"linking a login": func() obj {
			return ada.expect(http.StatusForbidden, "POST", "/api/me/identities/oidc/link", obj{"code": totpAt(secret, clock.Now())})
		},
	} {
		if got := request(); got["code"] != "two_factor_required" {
			t.Errorf("%s from a session that did not pass the second step: %v", name, got)
		}
	}

	// A login that passed the code makes a session that may.
	browser := startSecondStep(e.env, "ada")
	if status, _ := sendCode(browser, totpAt(secret, clock.Now())); status != http.StatusOK {
		t.Fatalf("second step: %d", status)
	}
	browser.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": ada.password})
	browser.expect(http.StatusCreated, "POST", "/api/me/tokens", mint)

	// A session made by a provider login counts as having passed it: the provider is trusted, and
	// a person who signs in only that way is not locked out of tokens.
	e.insertSession(ada.id, "google").expect(http.StatusCreated, "POST", "/api/me/tokens", mint)
}

func TestSetupNeedsAConfirmedAddressWhileMailIsOn(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")

	if got := bob.expect(http.StatusConflict, "POST", "/api/me/two-factor/setup", nil); got["code"] != "email_unconfirmed" {
		t.Fatalf("setup with an unconfirmed address: %v", got)
	}
	bob.expectStatus(http.StatusNoContent, "POST", "/api/me/email/confirmation", obj{"for": "two-factor"})
	bob.expectStatus(http.StatusNoContent, "POST", "/api/me/email/confirm", obj{"token": m.confirmationTokenIn(1)})
	bob.expect(http.StatusOK, "POST", "/api/me/two-factor/setup", nil)
	if got := bob.expect(http.StatusOK, "GET", mailSettingsPath, nil); got["mail_notifications"] != false {
		t.Errorf("confirming for two-step turned copies on: %v", got)
	}
}

func TestSetupOfABotIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	bot := strOf(t, ada.expect(http.StatusCreated, "POST", "/api/bots", obj{"name": "Triage"}), "id")
	e.insertSession(bot, "password").expectStatus(http.StatusConflict, "POST", "/api/me/two-factor/setup", nil)
}

func TestStaleEnrolmentsAreSweptAndEnabledOnesStay(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	e := newEnv(t, withClock(clock))
	ada := e.register("ada")
	bob := e.register("bob")
	ada.expect(http.StatusOK, "POST", "/api/me/two-factor/setup", nil)
	enrol(t, bob, clock)

	if n, err := api.DeleteStaleEnrolments(t.Context(), e.pool); err != nil || n != 0 {
		t.Fatalf("a fresh enrolment was swept: %d %v", n, err)
	}
	e.exec(`UPDATE user_two_factor SET created_at = now() - interval '2 hours'`)
	if n, err := api.DeleteStaleEnrolments(t.Context(), e.pool); err != nil || n != 1 {
		t.Fatalf("swept %d rows, want the pending one: %v", n, err)
	}
	if e.count(`SELECT count(*) FROM user_two_factor WHERE user_id = $1 AND enabled_at IS NOT NULL`, bob.id) != 1 {
		t.Error("the sweep took an enabled factor")
	}
}

func TestTheSecondStepMailsTheOwner(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	m := newMailEnv(t, withClock(clock))
	bob := m.register("bob")
	m.exec(`UPDATE users SET confirmed_email = email WHERE id = $1`, bob.id)
	_, codes := enrol(t, bob, clock)
	subjects := func(n int) []string {
		var got []string
		for _, message := range m.smtp.WaitForMessages(t, n) {
			got = append(got, message.Data)
		}
		return got
	}
	if got := subjects(1)[0]; !strings.Contains(got, "Two-step verification was turned on for your Lanes account") || strings.Contains(got, codes[0]) {
		t.Fatalf("the mail about turning it on: %s", got)
	}

	// A recovery code login is told to the owner with the number left.
	browser := startSecondStep(m.env, "bob")
	if status, _ := sendCode(browser, codes[0]); status != http.StatusOK {
		t.Fatalf("recovery code login: %d", status)
	}
	if got := subjects(2)[1]; !strings.Contains(got, "A recovery code was used on your Lanes account") {
		t.Fatalf("the mail about a recovery code: %s", got)
	}

	// The password was used but the code was wrong: the first wrong code of a challenge says so, the
	// next one of the same challenge does not.
	browser = startSecondStep(m.env, "bob")
	sendCode(browser, "000000")
	sendCode(browser, "000001")
	if got := subjects(3)[2]; !strings.Contains(got, "Your Lanes password was used, but the second step failed") {
		t.Fatalf("the mail about a wrong code: %s", got)
	}
	// Three a user and hour: the fourth action sends none, and does its work.
	bob.expect(http.StatusOK, "POST", "/api/me/two-factor/recovery-codes", obj{"code": codes[1]})
	settle(t, "no fourth mail within the hour")
	if n := len(m.smtp.Messages()); n != 3 {
		t.Errorf("%d mails, want 3", n)
	}
}

func TestLinkingAProviderNeedsACodeWhileTwoStepIsOn(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	e := newOIDCEnv(t, withClock(clock))
	e.register("admin")
	alice := e.register("alice")
	alice.noRedirects()
	secret, _ := enrol(t, alice, clock)

	startLink := func(c *client, code string) (authURL string, status int, body obj) {
		request := obj{"next": "/b/1"}
		if code != "" {
			request["code"] = code
		}
		var out obj
		status = c.do("POST", "/api/me/identities/oidc/link", request, &out)
		url, _ := out["url"].(string)
		return url, status, out
	}
	if _, status, out := startLink(alice, ""); status != http.StatusForbidden || out["code"] != "code_required" {
		t.Fatalf("link without a code: %d %v", status, out)
	}
	if _, status, out := startLink(alice, "000000"); status != http.StatusUnauthorized || out["code"] != "wrong_code" {
		t.Fatalf("link with a wrong code: %d %v", status, out)
	}
	code := totpAt(secret, clock.Now())
	authURL, status, _ := startLink(alice, code)
	if status != http.StatusOK {
		t.Fatalf("link with a right code: %d", status)
	}
	if _, status, out := startLink(alice, code); status != http.StatusUnauthorized || out["code"] != "code_used" {
		t.Fatalf("the code of a link again: %d %v", status, out)
	}
	callback := e.authorize(t, alice, authURL, loginOptions{claims: map[string]any{"email": "someone-else@example.org"}})
	if got := e.callback(t, alice, callback); got != "/b/1?oidc_notice=linked" {
		t.Fatalf("the coded link redirected to %q", got)
	}
	if e.count(`SELECT count(*) FROM external_identities WHERE user_id = $1`, alice.id) != 1 {
		t.Error("the coded link added no identity")
	}

	// A session from before the enrolment may not link, whatever code it has.
	carol := e.register("carol")
	carol.noRedirects()
	carolSecret, _ := e.enableTwoFactor(t, carol.id)
	if _, status, out := startLink(carol, totpAt(carolSecret, clock.Now())); status != http.StatusForbidden || out["code"] != "two_factor_required" {
		t.Fatalf("link from a session that did not pass the second step: %d %v", status, out)
	}
}

func TestALinkStartedBeforeTwoStepWasTurnedOnIsRefusedAtTheCallback(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	e.register("admin")
	dave := e.register("dave")
	dave.noRedirects()
	authURL, status := e.startBound(t, dave, "/api/me/identities/oidc/link")
	if status != http.StatusOK {
		t.Fatalf("link start: %d", status)
	}
	callback := e.authorize(t, dave, authURL, loginOptions{claims: map[string]any{"email": "someone-else@example.org"}})
	e.enableTwoFactor(t, dave.id)

	if got := e.callback(t, dave, callback); got != "/b/1?oidc_error=unavailable" {
		t.Fatalf("the old link redirected to %q", got)
	}
	if e.count(`SELECT count(*) FROM external_identities`) != 0 {
		t.Error("a link that was not authorised with a code added an identity")
	}
}

func TestAProviderLoginDoesNotLinkByVerifiedEmailWhileTwoStepIsOn(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	e.register("admin")
	e.exec(`INSERT INTO users (id, email, name, password_hash) VALUES (gen_random_uuid(), 'nopass@example.com', 'No Pass', '!')`)
	var userID string
	if err := e.pool.QueryRow(t.Context(), `SELECT id FROM users WHERE email = 'nopass@example.com'`).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	e.enableTwoFactor(t, userID)

	b := e.browser()
	e.expectRefused(t, b, e.signIn(t, b, loginOptions{claims: map[string]any{"email": "nopass@example.com"}}), "link_needs_code")
	if e.count(`SELECT count(*) FROM external_identities`) != 0 {
		t.Error("the verified email added a way in without a code")
	}
}

func TestThePersonalExportReportsTwoStepWithoutItsSecrets(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	e := newEnv(t, withClock(clock))
	ada := e.register("ada")
	setup := ada.expect(http.StatusOK, "POST", "/api/me/two-factor/setup", nil)
	secret, _ := totp.DecodeSecret(strOf(t, setup, "secret"))
	enabled := ada.expect(http.StatusOK, "POST", "/api/me/two-factor/enable", obj{"code": totpAt(secret, clock.Now())})

	file := ada.export()
	if file.status != http.StatusOK || !strings.Contains(string(file.body), `"two_factor":{"enabled":true,"recovery_codes_left":10}`) {
		t.Fatalf("the export: %d %s", file.status, file.body)
	}
	needles := []string{strings.ReplaceAll(strOf(t, setup, "secret"), " ", "")}
	for _, code := range listOf(t, enabled, "recovery_codes") {
		needles = append(needles, code.(string), strings.ReplaceAll(code.(string), "-", ""))
	}
	for _, needle := range needles {
		if strings.Contains(string(file.body), needle) {
			t.Errorf("the export holds %q", needle)
		}
	}
}

func TestEnrolmentNeedsAConfirmedAddressEvenWhenTheNotificationFeaturesAreOff(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	m := newMailEnv(t, withClock(clock))
	m.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"notification_mail_enabled": false, "daily_summary_enabled": false})
	bob := m.register("bob")

	// The page offers the confirmation by what the registration info says, which is whether mail is
	// set up, not by the switches of the features.
	if info := m.newClient().expect(http.StatusOK, "GET", "/api/auth/registration", nil); info["mail_enabled"] != true {
		t.Fatalf("registration info: %v", info)
	}
	if got := bob.expect(http.StatusConflict, "POST", "/api/me/two-factor/setup", nil); got["code"] != "email_unconfirmed" {
		t.Fatalf("setup with an unconfirmed address: %v", got)
	}
	bob.expectStatus(http.StatusNoContent, "POST", "/api/me/email/confirmation", obj{"for": "two-factor"})
	bob.expectStatus(http.StatusNoContent, "POST", "/api/me/email/confirm", obj{"token": m.confirmationTokenIn(1)})
	enrol(t, bob, clock)
	if bob.expect(http.StatusOK, "GET", "/api/me/two-factor", nil)["enabled"] != true {
		t.Error("two-step is not on after the confirmation")
	}
}
