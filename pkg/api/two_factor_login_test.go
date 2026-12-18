package api_test

import (
	"crypto/rand"
	"encoding/base32"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/storage"
	"github.com/gentoomaniac/lanes/pkg/totp"
)

// testClock is the clock of a server under test, so that a test chooses which 30 second step a
// code belongs to.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func newTestClock() *testClock {
	return &testClock{now: time.Date(2026, 12, 18, 12, 0, 10, 0, time.UTC)}
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// withClock runs the server on the test clock.
func withClock(c *testClock) envOption {
	return withOptions(func(o *api.Options) { o.Now = c.Now })
}

// totpAt is the code an authenticator app shows for the secret at the time.
func totpAt(secret []byte, at time.Time) string {
	return totp.Code(secret, totp.StepOf(at))
}

// enableTwoFactor turns two-step on for the user, as the enrolment will, and returns the secret
// and the ten recovery codes as the person sees them (xxxx-xxxx-xxxx-xxxx).
func (e *env) enableTwoFactor(t *testing.T, userID string) (secret []byte, recoveryCodes []string) {
	t.Helper()
	secret, err := totp.NewSecret()
	if err != nil {
		t.Fatal(err)
	}
	var normalised []string
	for range 10 {
		raw := make([]byte, 10)
		if _, err := rand.Read(raw); err != nil {
			t.Fatal(err)
		}
		code := base32.StdEncoding.EncodeToString(raw) // 16 characters, 80 bits
		normalised = append(normalised, code)
		recoveryCodes = append(recoveryCodes, strings.Join([]string{code[:4], code[4:8], code[8:12], code[12:]}, "-"))
	}
	if err := api.EnableTwoFactor(t.Context(), e.pool, userID, secret, normalised); err != nil {
		t.Fatal(err)
	}
	return secret, recoveryCodes
}

// passwordLogin posts the login of "<name>@example.com" from the browser.
func passwordLogin(browser *client, name string, out any) (int, *http.Response) {
	browser.t.Helper()
	return browser.send("POST", "/api/auth/login", obj{"email": name + "@example.com", "password": "password-" + name}, true, out)
}

// startSecondStep logs in with the password and expects the 202 of the second step.
func startSecondStep(e *env, name string) *client {
	e.t.Helper()
	browser := e.newClient()
	if status, _ := passwordLogin(browser, name, nil); status != http.StatusAccepted {
		e.t.Fatalf("password login of %s: status %d, want 202", name, status)
	}
	return browser
}

// sendCode posts a code of the second step and returns the status and the decoded answer.
func sendCode(browser *client, code string) (int, obj) {
	browser.t.Helper()
	var out obj
	status := browser.do("POST", "/api/auth/two-factor", obj{"code": code}, &out)
	return status, out
}

func cookieOf(resp *http.Response, name string) *http.Cookie {
	for _, cookie := range resp.Cookies() {
		if cookie.Name == name {
			return cookie
		}
	}
	return nil
}

func TestPasswordLoginAsksForTheSecondStepOnlyWhenItIsOn(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	e.register("bob")

	plain := e.login("bob") // no second step: the unchanged login
	plain.expectStatus(http.StatusOK, "GET", "/api/me", nil)

	// An enrolment in progress does nothing to the login.
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO user_two_factor (user_id, secret) VALUES ($1, '\x00')`, ada.id); err != nil {
		t.Fatal(err)
	}
	e.login("ada")
	loginRows := e.count(`SELECT count(*) FROM audit_log WHERE kind = 'auth.login' AND actor_id = $1`, ada.id)

	if _, err := e.pool.Exec(t.Context(), `UPDATE user_two_factor SET enabled_at = now()`); err != nil {
		t.Fatal(err)
	}
	browser := e.newClient()
	var out obj
	status, resp := passwordLogin(browser, "ada", &out)
	if status != http.StatusAccepted || len(out) != 1 || out["two_factor_required"] != true {
		t.Fatalf("login = %d %v, want 202 {two_factor_required: true}", status, out)
	}
	cookie := cookieOf(resp, "lanes_2fa")
	if cookie == nil || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode ||
		cookie.Path != "/api/auth/two-factor" || cookie.MaxAge != 300 {
		t.Fatalf("challenge cookie = %+v", cookie)
	}
	if cookieOf(resp, "lanes_session") != nil {
		t.Error("the password alone made a session cookie")
	}
	if raw, _ := json.Marshal(out); strings.Contains(string(raw), cookie.Value) {
		t.Error("the challenge secret is in the body")
	}
	browser.expectStatus(http.StatusUnauthorized, "GET", "/api/me", nil)
	if n := e.count(`SELECT count(*) FROM login_challenges WHERE user_id = $1`, ada.id); n != 1 {
		t.Errorf("%d challenges, want 1", n)
	}
	if n := e.count(`SELECT count(*) FROM audit_log WHERE kind = 'auth.login' AND actor_id = $1`, ada.id); n != loginRows {
		t.Errorf("the password alone wrote %d auth.login rows", n-loginRows)
	}

	// The challenge is not a session: as the session cookie it opens nothing.
	req, err := http.NewRequest("GET", e.url+"/api/me", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: "lanes_session", Value: cookie.Value})
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusUnauthorized {
		t.Errorf("the challenge secret as a session cookie: status %d", resp2.StatusCode)
	}

	// A wrong password and an unknown email are what they were: no challenge, no hint.
	other := e.newClient()
	wrong := other.expect(http.StatusUnauthorized, "POST", "/api/auth/login", obj{"email": "ada@example.com", "password": "nope-nope"})
	unknown := other.expect(http.StatusUnauthorized, "POST", "/api/auth/login", obj{"email": "nobody@example.com", "password": "nope-nope"})
	if wrong["error"] != unknown["error"] || wrong["error"] != "wrong email or password" {
		t.Errorf("wrong password %v, unknown email %v", wrong, unknown)
	}
	if n := e.count(`SELECT count(*) FROM login_challenges`); n != 1 {
		t.Errorf("%d challenges, want 1", n)
	}
}

func TestARightCodeTradesTheChallengeForAStampedSession(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	e := newEnv(t, withClock(clock))
	ada := e.register("ada")
	secret, _ := e.enableTwoFactor(t, ada.id)
	browser := startSecondStep(e, "ada")

	var out obj
	status, resp := browser.send("POST", "/api/auth/two-factor", obj{"code": totpAt(secret, clock.Now())}, true, &out)
	if status != http.StatusOK || out["email"] != "ada@example.com" {
		t.Fatalf("second step = %d %v", status, out)
	}
	if _, has := out["recovery_codes_left"]; has {
		t.Error("an app code reports recovery codes")
	}
	if cookieOf(resp, "lanes_session") == nil {
		t.Error("no session cookie")
	}
	if cleared := cookieOf(resp, "lanes_2fa"); cleared == nil || cleared.MaxAge >= 0 {
		t.Errorf("challenge cookie not cleared: %+v", cleared)
	}
	browser.expectStatus(http.StatusOK, "GET", "/api/me", nil)
	if n := e.count(`SELECT count(*) FROM login_challenges`); n != 0 {
		t.Errorf("%d challenges left", n)
	}
	if n := e.count(`SELECT count(*) FROM sessions WHERE user_id = $1 AND second_factor_at IS NOT NULL AND auth_method = 'password'`, ada.id); n != 1 {
		t.Errorf("%d stamped sessions, want 1", n)
	}
	if n := e.count(`SELECT count(*) FROM audit_log WHERE kind = 'auth.login' AND actor_id = $1 AND details->>'second_factor' = 'totp' AND details->>'method' = 'password'`, ada.id); n != 1 {
		t.Errorf("%d login rows with second_factor, want 1", n)
	}
	// The same challenge is gone: it makes no second session.
	if status, _ := sendCode(browser, totpAt(secret, clock.Now())); status != http.StatusUnauthorized {
		t.Errorf("second use of a challenge: status %d", status)
	}
}

func TestACodeIsAcceptedOnlyForALaterStepThanTheLastOne(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	e := newEnv(t, withClock(clock))
	ada := e.register("ada")
	secret, _ := e.enableTwoFactor(t, ada.id)

	first := startSecondStep(e, "ada")
	if status, _ := sendCode(first, totpAt(secret, clock.Now())); status != http.StatusOK {
		t.Fatalf("first code: status %d", status)
	}

	again := startSecondStep(e, "ada")
	status, out := sendCode(again, totpAt(secret, clock.Now()))
	if status != http.StatusUnauthorized || out["code"] != "code_used" {
		t.Errorf("replay = %d %v, want 401 code_used", status, out)
	}

	// A later step is fine, and then the earlier one, still inside the window, is a replay too.
	clock.advance(30 * time.Second)
	if status, _ := sendCode(again, totpAt(secret, clock.Now())); status != http.StatusOK {
		t.Fatalf("code of the next step: status %d", status)
	}
	older := startSecondStep(e, "ada")
	status, out = sendCode(older, totpAt(secret, clock.Now().Add(-30*time.Second)))
	if status != http.StatusUnauthorized || out["code"] != "code_used" {
		t.Errorf("an older step after a newer one = %d %v, want 401 code_used", status, out)
	}

	// Two steps off is not accepted at all.
	status, out = sendCode(older, totpAt(secret, clock.Now().Add(-2*time.Minute)))
	if status != http.StatusUnauthorized || out["code"] != "wrong_code" {
		t.Errorf("a code of two minutes ago = %d %v, want 401 wrong_code", status, out)
	}
}

func TestFiveWrongCodesEndTheChallengeAndAreAuditedWithoutTheCode(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	e := newEnv(t, withClock(clock))
	ada := e.register("ada")
	secret, recoveryCodes := e.enableTwoFactor(t, ada.id)
	browser := startSecondStep(e, "ada")

	wrong := fmt.Sprintf("%06d", (mustAtoi(t, totpAt(secret, clock.Now()))+1)%1_000_000)
	for i := 1; i <= 4; i++ {
		status, out := sendCode(browser, wrong)
		if status != http.StatusUnauthorized || out["code"] != "wrong_code" {
			t.Fatalf("wrong code %d = %d %v", i, status, out)
		}
	}
	status, out := sendCode(browser, wrong)
	if status != http.StatusUnauthorized || out["code"] != "sign_in_again" {
		t.Errorf("the fifth wrong code = %d %v, want 401 sign_in_again", status, out)
	}
	if n := e.count(`SELECT count(*) FROM login_challenges`); n != 0 {
		t.Errorf("%d challenges left", n)
	}
	// The right code no longer helps: the password is needed again.
	status, out = sendCode(browser, totpAt(secret, clock.Now()))
	if status != http.StatusUnauthorized || out["code"] != "sign_in_again" {
		t.Errorf("right code after the challenge ended = %d %v", status, out)
	}

	if n := e.count(`SELECT count(*) FROM audit_log WHERE kind = 'auth.two_factor_failed' AND target_id = $1 AND details->>'reason' = 'wrong_code'`, ada.id); n != 5 {
		t.Errorf("%d wrong_code rows, want 5", n)
	}
	var text string
	if err := e.pool.QueryRow(t.Context(), `SELECT coalesce(string_agg(details::text, ' '), '') FROM audit_log`).Scan(&text); err != nil {
		t.Fatal(err)
	}
	for _, secretText := range []string{wrong, totpAt(secret, clock.Now()), strings.ReplaceAll(recoveryCodes[0], "-", ""), totp.EncodeSecret(secret)} {
		if strings.Contains(text, secretText) {
			t.Errorf("the audit log holds %q", secretText)
		}
	}
}

func mustAtoi(t *testing.T, s string) int {
	t.Helper()
	var n int
	if _, err := fmt.Sscanf(s, "%d", &n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestARecoveryCodeWorksOnceNormalisedAndCounted(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	_, recoveryCodes := e.enableTwoFactor(t, ada.id)

	browser := startSecondStep(e, "ada")
	typed := " " + strings.ToLower(strings.ReplaceAll(recoveryCodes[0], "-", " ")) + " "
	status, out := sendCode(browser, typed)
	if status != http.StatusOK || out["recovery_codes_left"] != float64(9) {
		t.Fatalf("recovery code = %d %v, want 200 with 9 left", status, out)
	}
	if n := e.count(`SELECT count(*) FROM audit_log WHERE kind = 'auth.login' AND details->>'second_factor' = 'recovery' AND details->>'recovery_codes_left' = '9'`); n != 1 {
		t.Errorf("%d recovery login rows, want 1", n)
	}

	again := startSecondStep(e, "ada")
	status, out = sendCode(again, recoveryCodes[0])
	if status != http.StatusUnauthorized || out["code"] != "wrong_code" {
		t.Errorf("a used recovery code = %d %v, want 401 wrong_code", status, out)
	}
	if status, _ := sendCode(again, recoveryCodes[1]); status != http.StatusOK {
		t.Errorf("another recovery code: status %d", status)
	}

	// Too long, and empty, are bad requests that cost nothing.
	third := startSecondStep(e, "ada")
	for _, code := range []string{strings.Repeat("A", 33), "  - "} {
		if status, _ := sendCode(third, code); status != http.StatusBadRequest {
			t.Errorf("code %q: status %d, want 400", code, status)
		}
	}
	if n := e.count(`SELECT attempts FROM login_challenges`); n != 0 {
		t.Errorf("a bad request counted as %d attempts", n)
	}
}

func TestAChallengeIsBoundToItsBrowserAndExpires(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	e := newEnv(t, withClock(clock))
	ada := e.register("ada")
	secret, _ := e.enableTwoFactor(t, ada.id)
	code := totpAt(secret, clock.Now())

	startSecondStep(e, "ada")
	// Another browser does not have the cookie, and a made-up one is no challenge either.
	stranger := e.newClient()
	if status, out := sendCode(stranger, code); status != http.StatusUnauthorized || out["code"] != "sign_in_again" {
		t.Errorf("no cookie = %d %v", status, out)
	}
	base, _ := url.Parse(e.url + "/api/auth/two-factor")
	stranger.http.Jar.SetCookies(base, []*http.Cookie{{Name: "lanes_2fa", Value: strings.Repeat("a", 43), Path: "/api/auth/two-factor"}})
	if status, out := sendCode(stranger, code); status != http.StatusUnauthorized || out["code"] != "sign_in_again" {
		t.Errorf("made-up cookie = %d %v", status, out)
	}

	expired := startSecondStep(e, "ada")
	if _, err := e.pool.Exec(t.Context(), `UPDATE login_challenges SET expires_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if status, out := sendCode(expired, code); status != http.StatusUnauthorized || out["code"] != "sign_in_again" {
		t.Errorf("expired challenge = %d %v", status, out)
	}

	// No challenge, no audit row: those requests need nothing and anyone could repeat them.
	if n := e.count(`SELECT count(*) FROM audit_log WHERE kind = 'auth.two_factor_failed'`); n != 0 {
		t.Errorf("%d audit rows for requests without a challenge", n)
	}

	deleted, err := api.DeleteExpiredLoginChallenges(t.Context(), e.pool)
	if err != nil || deleted != 2 {
		t.Errorf("sweep deleted %d (%v), want the two expired ones", deleted, err)
	}
	if n := e.count(`SELECT count(*) FROM login_challenges`); n != 0 {
		t.Errorf("%d challenges left", n)
	}
}

func TestWhatChangesTheLoginEndsThePendingChallenges(t *testing.T) {
	t.Parallel()
	actions := map[string]func(e *env, admin, ada *client){
		"a password change": func(_ *env, _, ada *client) {
			ada.expect(http.StatusOK, "PATCH", "/api/me", obj{"current_password": ada.password, "password": "a-new-password"})
		},
		"signing out everywhere": func(_ *env, _, ada *client) {
			ada.expectStatus(http.StatusNoContent, "POST", "/api/me/sign-out-everywhere", obj{})
		},
		"signing out the other sessions": func(_ *env, _, ada *client) {
			ada.expect(http.StatusOK, "POST", "/api/me/sessions/sign-out-others", nil)
		},
		"a deactivation": func(_ *env, admin, ada *client) {
			admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+ada.id, obj{"deactivated": true})
		},
		"an admin's password": func(_ *env, admin, ada *client) {
			admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+ada.id, obj{"password": "chosen-by-admin"})
		},
		"a mail reset": func(e *env, _, ada *client) {
			token := strings.Repeat("r", 43)
			if _, err := e.pool.Exec(e.t.Context(), `INSERT INTO password_resets (token_hash, user_id, expires_at) VALUES (sha256($1::bytea), $2, now() + interval '1 hour')`, token, ada.id); err != nil {
				e.t.Fatal(err)
			}
			e.newClient().expectStatus(http.StatusNoContent, "POST", "/api/auth/reset", obj{"token": token, "password": "reset-password"})
		},
	}
	for name, act := range actions {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			clock := newTestClock()
			e := newEnv(t, withClock(clock))
			admin := e.register("admin")
			ada := e.register("ada")
			secret, _ := e.enableTwoFactor(t, ada.id)
			browser := startSecondStep(e, "ada")

			act(e, admin, ada)

			if n := e.count(`SELECT count(*) FROM login_challenges WHERE user_id = $1`, ada.id); n != 0 {
				t.Errorf("%d challenges survived %s", n, name)
			}
			status, out := sendCode(browser, totpAt(secret, clock.Now()))
			if status != http.StatusUnauthorized || out["code"] != "sign_in_again" {
				t.Errorf("code after %s = %d %v, want 401 sign_in_again", name, status, out)
			}
		})
	}
}

func TestTurningTwoStepOffBetweenPasswordAndCodeStartsOver(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	e := newEnv(t, withClock(clock))
	ada := e.register("ada")
	secret, _ := e.enableTwoFactor(t, ada.id)
	browser := startSecondStep(e, "ada")

	if _, err := e.pool.Exec(t.Context(), `DELETE FROM user_two_factor`); err != nil {
		t.Fatal(err)
	}
	status, out := sendCode(browser, totpAt(secret, clock.Now()))
	if status != http.StatusUnauthorized || out["code"] != "sign_in_again" {
		t.Errorf("code after the factor went = %d %v, want 401 sign_in_again", status, out)
	}
	if n := e.count(`SELECT count(*) FROM login_challenges`); n != 0 {
		t.Errorf("%d challenges left", n)
	}
	e.login("ada").expectStatus(http.StatusOK, "GET", "/api/me", nil)
}

func TestSecondStepOfAccountsThatMustChangeThePasswordOrAreDeactivated(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	e := newEnv(t, withClock(clock))
	ada, bob := e.register("ada"), e.register("bob")
	secret, _ := e.enableTwoFactor(t, ada.id)
	e.enableTwoFactor(t, bob.id)

	if _, err := e.pool.Exec(t.Context(), `UPDATE users SET must_change_password = true WHERE id = $1`, ada.id); err != nil {
		t.Fatal(err)
	}
	browser := startSecondStep(e, "ada")
	status, out := sendCode(browser, totpAt(secret, clock.Now()))
	if status != http.StatusOK || out["must_change_password"] != true {
		t.Errorf("second step of an account that must change its password = %d %v", status, out)
	}

	// A deactivated account gets its 403 after the right password, before any challenge.
	if _, err := e.pool.Exec(t.Context(), `UPDATE users SET deactivated = true WHERE id = $1`, bob.id); err != nil {
		t.Fatal(err)
	}
	if status, _ := passwordLogin(e.newClient(), "bob", nil); status != http.StatusForbidden {
		t.Errorf("deactivated account: status %d, want 403", status)
	}
	if n := e.count(`SELECT count(*) FROM login_challenges WHERE user_id = $1`, bob.id); n != 0 {
		t.Errorf("%d challenges for a deactivated account", n)
	}
}

func TestTokensAreNoWayThroughTheSecondStep(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	e := newEnv(t, withClock(clock))
	ada := e.register("ada")
	// The tokens exist before two-step is on: a session that did not pass the second step cannot make one.
	read := ada.expect(http.StatusCreated, "POST", "/api/me/tokens", obj{"name": "read", "scope": "read"})
	write := ada.expect(http.StatusCreated, "POST", "/api/me/tokens", obj{"name": "write", "scope": "write"})
	secret, _ := e.enableTwoFactor(t, ada.id)

	browser := startSecondStep(e, "ada")
	for name, refused := range map[string]struct {
		header string
		status int
	}{
		// A read token cannot make a POST at all: the token scope refuses it before the handler.
		"a read token":      {"Bearer " + strOf(t, read, "token"), http.StatusForbidden},
		"a write token":     {"Bearer " + strOf(t, write, "token"), http.StatusUnauthorized},
		"a malformed value": {"Bearer", http.StatusUnauthorized},
		"another scheme":    {"Basic Zm9vOmJhcg==", http.StatusUnauthorized},
	} {
		// The challenge cookie is in the jar and goes along with the header.
		body := strings.NewReader(fmt.Sprintf(`{"code": %q}`, totpAt(secret, clock.Now())))
		req, err := http.NewRequest("POST", e.url+"/api/auth/two-factor", body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", refused.header)
		req.Header.Set("X-Requested-With", "lanes")
		resp, err := browser.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != refused.status {
			t.Errorf("%s: status %d, want %d", name, resp.StatusCode, refused.status)
		}
	}
	// None of them spent the challenge or the code.
	if status, _ := sendCode(browser, totpAt(secret, clock.Now())); status != http.StatusOK {
		t.Errorf("the code after the refused requests: status %d", status)
	}
}

func TestTwoRequestsWithOneCodeMakeOneSession(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	e := newEnv(t, withClock(clock))
	ada := e.register("ada")
	secret, _ := e.enableTwoFactor(t, ada.id)
	browser := startSecondStep(e, "ada")
	code := totpAt(secret, clock.Now())
	sessionsBefore := e.count(`SELECT count(*) FROM sessions`)

	statuses := make(chan int, 4)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			status, _ := sendCode(browser, code)
			statuses <- status
		})
	}
	wg.Wait()
	close(statuses)
	var ok int
	for status := range statuses {
		if status == http.StatusOK {
			ok++
		}
	}
	if ok != 1 {
		t.Errorf("%d requests logged in, want 1", ok)
	}
	if n := e.count(`SELECT count(*) FROM sessions`); n != sessionsBefore+1 {
		t.Errorf("%d sessions, want %d", n, sessionsBefore+1)
	}

	// One code, two challenges: the step is spent for both.
	first, second := startSecondStep(e, "ada"), startSecondStep(e, "ada")
	clock.advance(time.Minute)
	code = totpAt(secret, clock.Now())
	results := make(chan int, 2)
	for _, browser := range []*client{first, second} {
		wg.Go(func() {
			status, _ := sendCode(browser, code)
			results <- status
		})
	}
	wg.Wait()
	close(results)
	ok = 0
	for status := range results {
		if status == http.StatusOK {
			ok++
		}
	}
	if ok != 1 {
		t.Errorf("%d of two challenges accepted one code, want 1", ok)
	}
}

func TestChallengeStartsAreLimitedAndTheRightPasswordDoesNotRefundThem(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withLimits(limitsOf(func(l *api.Limits) {
		l.TwoFactorStartsPerAccount, l.TwoFactorStartsPerAddress = 3, 4
	})))
	ada, bob := e.register("ada"), e.register("bob")
	e.enableTwoFactor(t, ada.id)
	e.enableTwoFactor(t, bob.id)

	for range 3 {
		startSecondStep(e, "ada")
	}
	browser := e.newClient()
	status, resp := passwordLogin(browser, "ada", nil)
	if status != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" {
		t.Errorf("fourth start of one account: status %d, Retry-After %q", status, resp.Header.Get("Retry-After"))
	}
	// The address has one start left of its four; the account that was refused used none.
	startSecondStep(e, "bob")
	if status, _ := passwordLogin(e.newClient(), "bob", nil); status != http.StatusTooManyRequests {
		t.Errorf("fifth start from one address: status %d, want 429", status)
	}
	if n := e.count(`SELECT count(*) FROM audit_log WHERE kind = 'auth.two_factor_failed' AND details->>'reason' = 'throttled'`); n != 2 {
		t.Errorf("%d throttled rows, want one per limit key (2)", n)
	}
}

func TestAnAccountHasAtMostFiveLiveChallengesAndTheYoungOnesStay(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	e.enableTwoFactor(t, ada.id)
	for range 5 {
		startSecondStep(e, "ada")
	}

	// All five are young and without a wrong code: a sixth start must not evict one of them.
	if status, _ := passwordLogin(e.newClient(), "ada", nil); status != http.StatusTooManyRequests {
		t.Fatalf("sixth start: status %d, want 429", status)
	}
	if n := e.count(`SELECT count(*) FROM login_challenges`); n != 5 {
		t.Fatalf("%d challenges, want 5", n)
	}

	// The oldest one is old enough: the sixth start makes room by deleting it.
	if _, err := e.pool.Exec(t.Context(),
		`UPDATE login_challenges SET created_at = now() - interval '2 minutes'
		 WHERE cookie_hash = (SELECT cookie_hash FROM login_challenges ORDER BY created_at LIMIT 1)`); err != nil {
		t.Fatal(err)
	}
	startSecondStep(e, "ada")
	if n := e.count(`SELECT count(*) FROM login_challenges`); n != 5 {
		t.Errorf("%d challenges after the eviction, want 5", n)
	}

	// A challenge with a wrong code can go at once.
	if _, err := e.pool.Exec(t.Context(),
		`UPDATE login_challenges SET attempts = 1
		 WHERE cookie_hash = (SELECT cookie_hash FROM login_challenges ORDER BY created_at LIMIT 1)`); err != nil {
		t.Fatal(err)
	}
	startSecondStep(e, "ada")
	if n := e.count(`SELECT count(*) FROM login_challenges`); n != 5 {
		t.Errorf("%d challenges after the second eviction, want 5", n)
	}
}

func TestWrongCodesAreLimitedPerAccountAddressAndDayAndRightCodesGiveTheAttemptBack(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	// 4 per account and window, 6 per address, 2 per account and day.
	limits := func(account, address, day int) envOption {
		return withLimits(limitsOf(func(l *api.Limits) {
			l.TwoFactorWrongPerAccount, l.TwoFactorWrongPerAddress, l.TwoFactorWrongPerAccountDay = account, address, day
		}))
	}

	t.Run("per account, across challenges, recovery codes included", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t, withClock(clock), limits(4, 100, 100))
		ada := e.register("ada")
		secret, recoveryCodes := e.enableTwoFactor(t, ada.id)
		first, second := startSecondStep(e, "ada"), startSecondStep(e, "ada")
		for i := range 4 {
			browser := first
			if i%2 == 1 {
				browser = second
			}
			code := "000000"
			if i == 3 {
				code = "WRONG-WRONG-WRONG" // a recovery code counts with the others
			}
			if status, _ := sendCode(browser, code); status != http.StatusUnauthorized {
				t.Fatalf("wrong code %d: status %d", i, status)
			}
		}
		var out obj
		status := first.do("POST", "/api/auth/two-factor", obj{"code": totpAt(secret, clock.Now())}, &out)
		if status != http.StatusTooManyRequests {
			t.Errorf("a right code over the account limit: status %d, want 429", status)
		}
		if status, _ := sendCode(second, recoveryCodes[0]); status != http.StatusTooManyRequests {
			t.Errorf("a recovery code over the account limit: status %d, want 429", status)
		}
	})

	t.Run("a right code does not use up the budget", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t, withClock(clock), limits(2, 100, 100))
		ada := e.register("ada")
		secret, recoveryCodes := e.enableTwoFactor(t, ada.id)
		for _, code := range recoveryCodes[:5] {
			if status, _ := sendCode(startSecondStep(e, "ada"), code); status != http.StatusOK {
				t.Fatalf("recovery code %s: status %d", code, status)
			}
		}
		if status, _ := sendCode(startSecondStep(e, "ada"), totpAt(secret, clock.Now())); status != http.StatusOK {
			t.Errorf("an app code after five right codes: status %d", status)
		}
	})

	t.Run("per address, across accounts, before any work", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t, withClock(clock), limits(100, 3, 100))
		ada, bob := e.register("ada"), e.register("bob")
		e.enableTwoFactor(t, ada.id)
		e.enableTwoFactor(t, bob.id)
		adas, bobs := startSecondStep(e, "ada"), startSecondStep(e, "bob")
		for _, browser := range []*client{adas, bobs, adas} {
			sendCode(browser, "000000")
		}
		// Not even a request without a challenge gets to the database any more.
		if status, _ := sendCode(e.newClient(), "000000"); status != http.StatusTooManyRequests {
			t.Errorf("fourth request from the address: status %d, want 429", status)
		}
	})

	t.Run("per account and day", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t, withClock(clock), limits(100, 100, 2))
		ada := e.register("ada")
		secret, recoveryCodes := e.enableTwoFactor(t, ada.id)
		browser := startSecondStep(e, "ada")
		sendCode(browser, "000000")
		sendCode(browser, "000001")
		for _, code := range []string{totpAt(secret, clock.Now()), recoveryCodes[0]} {
			if status, _ := sendCode(browser, code); status != http.StatusTooManyRequests {
				t.Errorf("code %q over the daily cap: status %d, want 429", code, status)
			}
		}
		if n := e.count(`SELECT count(*) FROM audit_log WHERE kind = 'auth.two_factor_failed' AND details->>'reason' = 'throttled' AND details->>'limit' = 'daily'`); n != 1 {
			t.Errorf("%d daily throttle rows, want 1", n)
		}
	})
}

func TestARefusalFloodWritesFewAuditRows(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withLimits(limitsOf(func(l *api.Limits) {
		l.TwoFactorWrongPerAddress = 1000
	})))
	var browsers []*client
	for i := range 5 {
		name := fmt.Sprintf("user%d", i)
		account := e.register(name)
		e.enableTwoFactor(t, account.id)
		browsers = append(browsers, startSecondStep(e, name))
	}
	// 25 wrong codes: the budget is 20 rows a minute, and the rest becomes a summary row.
	for _, browser := range browsers {
		for range 5 {
			sendCode(browser, "000000")
		}
	}
	if n := e.count(`SELECT count(*) FROM audit_log WHERE kind = 'auth.two_factor_failed' AND details->>'reason' = 'wrong_code'`); n != 20 {
		t.Errorf("%d wrong_code rows, want the budget of 20", n)
	}
	if n := e.count(`SELECT count(*) FROM audit_log WHERE kind = 'auth.two_factor_failed' AND details->>'reason' = 'budget_exceeded'`); n != 1 {
		t.Errorf("%d summary rows, want 1", n)
	}

	// A flood without a challenge or over a limit writes nothing per request.
	flood := e.newClient()
	for range 200 {
		sendCode(flood, "000000")
	}
	if n := e.count(`SELECT count(*) FROM audit_log WHERE kind = 'auth.two_factor_failed'`); n > 22 {
		t.Errorf("%d rows after a flood, want at most the budget and its summary", n)
	}
}

// A challenge that holds the lock of its user waits for it before it holds anything of its own:
// users, then the challenge, then user_two_factor.
func TestTheSecondStepTakesItsLocksInTheOrderOfThePlan(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	e := newEnv(t, withClock(clock))
	ada := e.register("ada")
	secret, _ := e.enableTwoFactor(t, ada.id)
	browser := startSecondStep(e, "ada")

	holder, err := e.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback(t.Context()) //nolint:errcheck // no-op after commit
	if _, err := holder.Exec(t.Context(), `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, ada.id); err != nil {
		t.Fatal(err)
	}

	done := make(chan int)
	go func() {
		status, _ := sendCode(browser, totpAt(secret, clock.Now()))
		done <- status
	}()
	waitForLockWaits(t, e, 1)

	// While the request waits for the user it holds neither of the other two rows.
	for _, query := range []string{
		`SELECT 1 FROM login_challenges FOR UPDATE NOWAIT`,
		`SELECT 1 FROM user_two_factor FOR UPDATE NOWAIT`,
	} {
		if _, err := holder.Exec(t.Context(), query); err != nil {
			t.Fatalf("the request holds a row while it waits for its user (%s): %v", query, err)
		}
	}
	if err := holder.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if status := <-done; status != http.StatusOK {
		t.Errorf("second step: status %d", status)
	}
}

// The second step reads its challenge without a lock to learn whose it is, then waits for the lock
// of that user and reads the challenge again. A challenge that was deleted or handed to another
// user in between is a stale plan: 401 sign_in_again, and nothing is spent. The lock the test
// holds on the user is the barrier between the two reads.
func TestAChallengeThatChangesBetweenTheReadAndTheLockIsRefusedAndSpendsNothing(t *testing.T) {
	t.Parallel()
	changes := map[string]string{
		"it disappears":         `DELETE FROM login_challenges`,
		"it belongs to another": `UPDATE login_challenges SET user_id = (SELECT id FROM users WHERE email = 'bob@example.com')`,
	}
	for name, change := range changes {
		for _, kind := range []string{"app code", "recovery code"} {
			t.Run(name+", "+kind, func(t *testing.T) {
				t.Parallel()
				clock := newTestClock()
				e := newEnv(t, withClock(clock))
				ada := e.register("ada")
				e.register("bob")
				secret, recoveryCodes := e.enableTwoFactor(t, ada.id)
				browser := startSecondStep(e, "ada")
				code := totpAt(secret, clock.Now())
				if kind == "recovery code" {
					code = recoveryCodes[0]
				}
				sessions := e.count(`SELECT count(*) FROM sessions`)

				holder, err := e.pool.Begin(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				defer holder.Rollback(t.Context()) //nolint:errcheck // no-op after commit
				if _, err := holder.Exec(t.Context(), `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, ada.id); err != nil {
					t.Fatal(err)
				}
				type answer struct {
					status int
					out    obj
				}
				done := make(chan answer)
				go func() {
					status, out := sendCode(browser, code)
					done <- answer{status, out}
				}()
				waitForLockWaits(t, e, 1)
				if _, err := holder.Exec(t.Context(), change); err != nil {
					t.Fatal(err)
				}
				if err := holder.Commit(t.Context()); err != nil {
					t.Fatal(err)
				}

				got := <-done
				if got.status != http.StatusUnauthorized || got.out["code"] != "sign_in_again" {
					t.Errorf("code = %d %v, want 401 sign_in_again", got.status, got.out)
				}
				if n := e.count(`SELECT count(*) FROM sessions`); n != sessions {
					t.Errorf("%d sessions, want %d: a stale challenge made one", n, sessions)
				}
				if n := e.count(`SELECT count(*) FROM user_two_factor WHERE user_id = $1 AND last_used_step = 0`, ada.id); n != 1 {
					t.Error("the step of the code was spent")
				}
				if n := e.count(`SELECT count(*) FROM two_factor_recovery_codes WHERE user_id = $1 AND used_at IS NOT NULL`, ada.id); n != 0 {
					t.Errorf("%d recovery codes were spent", n)
				}
			})
		}
	}
}

// The cipher of the secrets is not loaded inside the transaction: verifications that wait for the
// lock of one user hold the only connections of a small pool, and a nested pool request would
// never be served.
func TestVerificationsFinishOnAPoolOfTwoConnections(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	e := newEnv(t, withClock(clock))
	ada := e.register("ada")
	e.enableTwoFactor(t, ada.id)

	config := e.pool.Config()
	config.MaxConns = 2
	small, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(small.Close)
	store, err := storage.NewFilesystem(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	// A fresh server: its cipher is not cached yet.
	server := httptest.NewServer(api.NewWithOptions(t.Context(), small, openRegistration, store,
		api.Options{PasswordCost: bcrypt.MinCost, NoWorkers: true, Now: clock.Now}))
	t.Cleanup(server.Close)
	smallEnv := &env{t: t, url: server.URL, pool: e.pool}

	var browsers []*client
	for range 5 {
		browsers = append(browsers, startSecondStep(smallEnv, "ada"))
	}
	finished := make(chan int, len(browsers))
	for _, browser := range browsers {
		go func() {
			status, _ := sendCode(browser, "000000")
			finished <- status
		}()
	}
	for range browsers {
		select {
		case status := <-finished:
			if status != http.StatusUnauthorized {
				t.Errorf("status %d, want 401", status)
			}
		case <-time.After(30 * time.Second):
			t.Fatal("verifications did not finish on a pool of two connections")
		}
	}
}
