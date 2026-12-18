package api_test

import (
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/api"
)

const iPhoneSafari = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 Safari/604.1"

// sessionCookie is the session cookie the client holds.
func (c *client) sessionCookie() *http.Cookie {
	c.t.Helper()
	u, err := url.Parse(c.url)
	if err != nil {
		c.t.Fatal(err)
	}
	for _, cookie := range c.http.Jar.Cookies(u) {
		if cookie.Name == "lanes_session" {
			return cookie
		}
	}
	c.t.Fatal("no session cookie")
	return nil
}

// listedSessions is what GET /api/me/sessions shows the client.
func (c *client) listedSessions() []obj {
	c.t.Helper()
	return objsOf(c.t, c.expect(http.StatusOK, "GET", "/api/me/sessions", nil), "sessions")
}

// otherSessionID is the id of the one listed session that is not the client's own.
func (c *client) otherSessionID() string {
	c.t.Helper()
	var found []string
	for _, session := range c.listedSessions() {
		if session["current"] != true {
			found = append(found, id(session))
		}
	}
	if len(found) != 1 {
		c.t.Fatalf("%d other sessions listed, want 1", len(found))
	}
	return found[0]
}

func TestSessionListShowsOnlyTheCallersSessionsAndMarksTheCurrentOne(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	phone := e.newClient()
	phone.userAgent = iPhoneSafari
	phone.expect(http.StatusOK, "POST", "/api/auth/login", obj{"email": "ada@example.com", "password": ada.password})

	sessions := ada.listedSessions()
	if len(sessions) != 2 {
		t.Fatalf("ada sees %d sessions, want 2: %v", len(sessions), sessions)
	}
	var current, other obj
	for _, session := range sessions {
		if session["current"] == true {
			current = session
		} else {
			other = session
		}
	}
	if current == nil || other == nil {
		t.Fatalf("exactly one session is current: %v", sessions)
	}
	if other["device"] != "Safari on iPhone" || other["auth_method"] != "password" || other["created_ip"] == "" || other["last_used_at"] != nil {
		t.Errorf("the phone's session: %v", other)
	}
	for _, session := range sessions {
		for key := range session {
			if strings.Contains(key, "token") || strings.Contains(key, "secret") || strings.Contains(key, "hash") {
				t.Errorf("the list shows %q", key)
			}
		}
	}
	// From the phone, the other session is ada's first one.
	for _, session := range phone.listedSessions() {
		if (id(session) == id(current)) == (session["current"] == true) {
			t.Errorf("the phone sees %v: its own session, not ada's first, must be the current one", session)
		}
	}
	if bobSessions := bob.listedSessions(); len(bobSessions) != 1 || id(bobSessions[0]) == id(current) || id(bobSessions[0]) == id(other) {
		t.Errorf("bob sees %v, want only his own", bobSessions)
	}
}

// The secret that a sudo rotation replaced still works for a minute: it is the same session.
func TestSessionListMarksTheCurrentSessionAlsoByTheGraceSecret(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.newClient()
	ada.expect(http.StatusCreated, "POST", "/api/auth/register", obj{"email": "ada@example.com", "name": "ada", "password": "password-ada"})
	staleCookie := ada.sessionCookie()
	ada.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": "password-ada"})

	stale := e.newClient()
	u, _ := url.Parse(stale.url)
	stale.http.Jar.SetCookies(u, []*http.Cookie{staleCookie})
	sessions := stale.listedSessions()
	if len(sessions) != 1 || sessions[0]["current"] != true {
		t.Fatalf("the grace secret's session: %v", sessions)
	}
}

func TestSessionListPagesByCursor(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	e.login("ada")
	e.login("ada")

	first := ada.expect(http.StatusOK, "GET", "/api/me/sessions?limit=2", nil)
	next, ok := first["next_cursor"].(string)
	if !ok || len(objsOf(t, first, "sessions")) != 2 {
		t.Fatalf("first page: %v", first)
	}
	second := ada.expect(http.StatusOK, "GET", "/api/me/sessions?limit=2&cursor="+url.QueryEscape(next), nil)
	if second["next_cursor"] != nil || len(objsOf(t, second, "sessions")) != 1 {
		t.Fatalf("second page: %v", second)
	}
	seen := map[string]bool{}
	for _, page := range []obj{first, second} {
		for _, session := range objsOf(t, page, "sessions") {
			if seen[id(session)] {
				t.Errorf("session %s on two pages", id(session))
			}
			seen[id(session)] = true
		}
	}
	ada.expectStatus(http.StatusBadRequest, "GET", "/api/me/sessions?cursor=nonsense", nil)
	ada.expectStatus(http.StatusBadRequest, "GET", "/api/me/sessions?limit=0", nil)
	ada.expectStatus(http.StatusBadRequest, "GET", "/api/me/sessions?limit=101", nil)
}

func TestEndingASessionNeedsTheConfirmedPasswordAndEndsItAtOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	phone := e.login("ada")
	phoneStream := phone.mustOpenStream("")
	adaStream := ada.mustOpenStream("")
	phoneSession := ada.otherSessionID()

	e.endSudo()
	if code := ada.expect(http.StatusForbidden, "DELETE", "/api/me/sessions/"+phoneSession, nil)["code"]; code != "password_required" {
		t.Fatalf("without the password: code %v", code)
	}
	phone.expect(http.StatusOK, "GET", "/api/me", nil)

	ada.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": ada.password})
	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/me/sessions/"+phoneSession, nil)

	phone.expectStatus(http.StatusUnauthorized, "GET", "/api/me", nil)
	phoneStream.expectClosed()
	adaStream.expectNoEvent()
	ada.expect(http.StatusOK, "GET", "/api/me", nil)
	if sessions := ada.listedSessions(); len(sessions) != 1 || sessions[0]["current"] != true {
		t.Errorf("sessions after ending the phone's: %v", sessions)
	}
	row := e.onlyAuditRow("auth.session_ended")
	if row.TargetID != ada.id || *row.ActorID != ada.id || row.Details["session_id"] != phoneSession || row.Details["auth_method"] != "password" {
		t.Errorf("audit row: %+v", row)
	}
}

func TestEndingASessionRefusesTheCurrentOneAndHidesOtherPeoplesSessions(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	bobSession := bob.listedSessions()[0]
	adaSession := ada.listedSessions()[0]

	ada.expectStatus(http.StatusConflict, "DELETE", "/api/me/sessions/"+id(adaSession), nil)
	ada.expect(http.StatusOK, "GET", "/api/me", nil)

	// Another person's id, one that does not exist and one that is not an id answer alike.
	answers := map[string]int{}
	for name, sessionID := range map[string]string{
		"another user's": id(bobSession), "unknown": "00000000-0000-4000-8000-000000000000", "malformed": "not-an-id",
	} {
		answers[name] = ada.do("DELETE", "/api/me/sessions/"+sessionID, nil, nil)
	}
	for name, status := range answers {
		if status != http.StatusNotFound {
			t.Errorf("%s id: status %d, want 404", name, status)
		}
	}
	bob.expect(http.StatusOK, "GET", "/api/me", nil)
	if len(e.auditRows("auth.session_ended")) != 0 {
		t.Error("a refused call left an audit row")
	}
}

func TestSignOutOthersKeepsTheCurrentSessionAndDropsEveryPushSubscription(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t)
	ada := e.register("ada")
	phone := e.login("ada")
	tablet := e.login("ada")
	ada.addDevice(t, fcmEndpoint("ada-laptop"))
	phone.addDevice(t, fcmEndpoint("ada-phone"))
	if _, err := e.pool.Exec(t.Context(), `UPDATE push_subscriptions SET session_id = NULL WHERE endpoint = $1`, fcmEndpoint("ada-phone")); err != nil {
		t.Fatal(err)
	}
	phoneStream := phone.mustOpenStream("")
	tabletStream := tablet.mustOpenStream("")
	adaStream := ada.mustOpenStream("")

	e.endSudo()
	ada.expectStatus(http.StatusForbidden, "POST", "/api/me/sessions/sign-out-others", nil)
	phone.expect(http.StatusOK, "GET", "/api/me", nil)

	ada.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": ada.password})
	if answer := ada.expect(http.StatusOK, "POST", "/api/me/sessions/sign-out-others", nil); answer["ended"] != float64(2) {
		t.Fatalf("answer %v, want 2 ended", answer)
	}

	ada.expect(http.StatusOK, "GET", "/api/me", nil)
	phone.expectStatus(http.StatusUnauthorized, "GET", "/api/me", nil)
	tablet.expectStatus(http.StatusUnauthorized, "GET", "/api/me", nil)
	phoneStream.expectClosed()
	tabletStream.expectClosed()
	adaStream.expectNoEvent()
	if n := e.subscriptionCount(ada.id); n != 0 {
		t.Errorf("%d push subscriptions left, want none: the current browser subscribes again", n)
	}
	row := e.onlyAuditRow("auth.other_sessions_ended")
	if row.Details["sessions_ended"] != float64(2) || row.Details["push_subscriptions_dropped"] != float64(2) {
		t.Errorf("audit details: %v", row.Details)
	}
}

func TestAPasswordChangeEndsTheStreamsOfOtherSessionsToo(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	phone := e.login("ada")
	phoneStream := phone.mustOpenStream("")
	adaStream := ada.mustOpenStream("")

	ada.expect(http.StatusOK, "PATCH", "/api/me", obj{"password": "a-new-password", "current_password": ada.password})

	phoneStream.expectClosed()
	adaStream.expectNoEvent()
	ada.expect(http.StatusOK, "GET", "/api/me", nil)
}

func TestSessionRoutesAreForTheLoginSessionAndNeedTheCSRFHeader(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	e.login("ada")
	token := createToken(t, ada, "ci", nil)
	phoneSession := ada.otherSessionID()

	for _, call := range []struct{ method, path string }{
		{"GET", "/api/me/sessions"},
		{"DELETE", "/api/me/sessions/" + phoneSession},
		{"POST", "/api/me/sessions/sign-out-others"},
	} {
		if status, _ := e.withToken(token, call.method, call.path, nil); status != http.StatusForbidden {
			t.Errorf("%s %s with a token: status %d, want 403", call.method, call.path, status)
		}
	}
	for _, call := range []struct{ method, path string }{
		{"DELETE", "/api/me/sessions/" + phoneSession},
		{"POST", "/api/me/sessions/sign-out-others"},
	} {
		if status, _ := ada.send(call.method, call.path, nil, false, nil); status != http.StatusForbidden {
			t.Errorf("%s %s without the header: status %d, want 403", call.method, call.path, status)
		}
	}
	if sessions := ada.listedSessions(); len(sessions) != 2 {
		t.Errorf("a refused call ended a session: %v", sessions)
	}
	e.newClient().expectStatus(http.StatusUnauthorized, "GET", "/api/me/sessions", nil)
}

func TestTheHundredAndFirstSessionEndsTheLeastRecentlyUsedOne(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t)
	ada := e.register("ada")
	oldest := e.insertSessions(ada.id, 99)
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO push_subscriptions (user_id, endpoint, p256dh, auth, label, session_id)
		VALUES ($1, $2, decode(repeat('04', 65), 'hex'), decode(repeat('00', 16), 'hex'), 'Old', $3)`, ada.id, fcmEndpoint("oldest"), oldest); err != nil {
		t.Fatal(err)
	}
	if n := e.count(`SELECT count(*) FROM sessions WHERE user_id = $1`, ada.id); n != 100 {
		t.Fatalf("%d sessions before, want 100", n)
	}

	e.login("ada")

	if n := e.count(`SELECT count(*) FROM sessions WHERE user_id = $1`, ada.id); n != 100 {
		t.Errorf("%d sessions after the 101st sign-in, want the cap of 100", n)
	}
	if n := e.count(`SELECT count(*) FROM sessions WHERE id = $1`, oldest); n != 0 {
		t.Error("the least recently used session is still there")
	}
	if n := e.subscriptionCount(ada.id); n != 0 {
		t.Errorf("%d push subscriptions of the ended session left", n)
	}
	ada.expect(http.StatusOK, "GET", "/api/me", nil)
}

func TestTheCapCountsOnlyLiveSessionsAndOnlyThePersonsOwn(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	e.insertSessions(ada.id, 98)
	if _, err := e.pool.Exec(t.Context(),
		`INSERT INTO sessions (token_hash, user_id, expires_at) SELECT sha256(i::text::bytea || 'expired'), $1, now() - interval '1 hour' FROM generate_series(1, 20) i`, ada.id); err != nil {
		t.Fatal(err)
	}

	e.login("ada")

	if n := e.count(`SELECT count(*) FROM sessions WHERE user_id = $1 AND expires_at > now()`, ada.id); n != 100 {
		t.Errorf("%d live sessions, want 100: expired rows do not count and nothing live was ended", n)
	}
	bob.expect(http.StatusOK, "GET", "/api/me", nil)
}

// insertSessions gives the user n live sessions that were last used some minutes ago, the first
// returned being the one used longest ago.
func (e *env) insertSessions(userID string, n int) (oldestID string) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.t.Context(),
		`INSERT INTO sessions (token_hash, user_id, expires_at, created_at, last_used_at)
		 SELECT sha256(i::text::bytea || 'inserted'), $1, now() + interval '1 day', now() - interval '1 day',
		        now() - make_interval(mins => i + 10) FROM generate_series(1, $2::int) i`, userID, n); err != nil {
		e.t.Fatal(err)
	}
	if err := e.pool.QueryRow(e.t.Context(),
		`SELECT id FROM sessions WHERE user_id = $1 ORDER BY coalesce(last_used_at, created_at) LIMIT 1`, userID).Scan(&oldestID); err != nil {
		e.t.Fatal(err)
	}
	return oldestID
}

func TestAStreamOpenedWhileItsSessionEndsIsRefused(t *testing.T) {
	t.Parallel()
	var armed atomic.Bool
	var e *env
	e = newEnv(t, withOptions(func(o *api.Options) {
		o.AfterStreamAuthenticated = func() {
			if armed.Load() {
				if _, err := e.pool.Exec(t.Context(), `DELETE FROM sessions`); err != nil {
					t.Error(err)
				}
			}
		}
	}))
	ada := e.register("ada")

	armed.Store(true)
	if stream, status := ada.openStream(""); stream != nil || status != http.StatusUnauthorized {
		t.Fatalf("a stream whose session ended between authentication and subscription: status %d, want 401", status)
	}
}

func TestLogoutClosesTheStreamsOfAnotherConnectionWithTheSameSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	twin := e.newClient()
	u, _ := url.Parse(twin.url)
	twin.http.Jar.SetCookies(u, []*http.Cookie{ada.sessionCookie()})
	twinStream := twin.mustOpenStream("")

	ada.expectStatus(http.StatusNoContent, "POST", "/api/auth/logout", nil)

	twinStream.expectClosed()
}

// The recheck after subscribing fails closed: when it cannot be made, no stream opens.
func TestAStreamIsNotOpenedWhenItsAdmissionCheckFails(t *testing.T) {
	t.Parallel()
	var armed atomic.Bool
	var e *env
	e = newEnv(t, withOptions(func(o *api.Options) {
		o.AfterStreamAuthenticated = func() {
			if armed.Load() {
				// Every later lookup of the user fails with a database error.
				if _, err := e.pool.Exec(t.Context(), `ALTER TABLE users RENAME COLUMN name TO name_gone`); err != nil {
					t.Error(err)
				}
			}
		}
	}))
	ada := e.register("ada")

	armed.Store(true)
	if stream, status := ada.openStream(""); stream != nil || status != http.StatusInternalServerError {
		t.Fatalf("a stream whose admission check failed: status %d, want 500 and no stream", status)
	}
}
