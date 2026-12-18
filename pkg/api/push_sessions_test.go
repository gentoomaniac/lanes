package api_test

import (
	"net/http"
	"testing"
)

// pushSessionOf is the session a subscription of the endpoint is bound to, "" for none.
func (e *env) pushSessionOf(endpoint string) string {
	e.t.Helper()
	var sessionID *string
	if err := e.pool.QueryRow(e.t.Context(), `SELECT session_id::text FROM push_subscriptions WHERE endpoint = $1`, endpoint).Scan(&sessionID); err != nil {
		e.t.Fatal(err)
	}
	if sessionID == nil {
		return ""
	}
	return *sessionID
}

// currentSessionID is the id of the session the client's cookie belongs to.
func (c *client) currentSessionID() string {
	c.t.Helper()
	for _, session := range c.listedSessions() {
		if session["current"] == true {
			return id(session)
		}
	}
	c.t.Fatal("no current session listed")
	return ""
}

func TestAPushSubscriptionFollowsTheSessionThatSavedItLast(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t)
	ada := e.register("ada")
	laptop := e.login("ada")
	endpoint := fcmEndpoint("shared-browser")

	ada.addDevice(t, endpoint)
	if got := e.pushSessionOf(endpoint); got != ada.currentSessionID() {
		t.Fatalf("subscription bound to %q, want ada's session %q", got, ada.currentSessionID())
	}
	laptop.addDevice(t, endpoint)
	if got := e.pushSessionOf(endpoint); got != laptop.currentSessionID() || e.subscriptionCount(ada.id) != 1 {
		t.Fatalf("the same endpoint from a second session: bound to %q, %d rows; the last one wins", got, e.subscriptionCount(ada.id))
	}

	// A row from before sessions were recorded gets one when its browser is seen again.
	if _, err := e.pool.Exec(t.Context(), `UPDATE push_subscriptions SET session_id = NULL WHERE endpoint = $1`, endpoint); err != nil {
		t.Fatal(err)
	}
	ada.addDevice(t, endpoint)
	if got := e.pushSessionOf(endpoint); got != ada.currentSessionID() {
		t.Errorf("a legacy row seen again is bound to %q, want %q", got, ada.currentSessionID())
	}
	list := ada.expectList(http.StatusOK, "GET", "/api/me/push-subscriptions", nil)
	if len(list) != 1 || list[0]["has_session"] != true {
		t.Errorf("list: %v", list)
	}
}

func TestAPushSubscriptionMovedToAnotherAccountFollowsTheSessionOfThatAccount(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	endpoint := fcmEndpoint("family-browser")

	ada.addDevice(t, endpoint)
	bob.addDevice(t, endpoint, obj{"move": true})

	if got := e.pushSessionOf(endpoint); got != bob.currentSessionID() || e.subscriptionCount(ada.id) != 0 || e.subscriptionCount(bob.id) != 1 {
		t.Errorf("after the move: bound to %q, ada has %d, bob has %d", got, e.subscriptionCount(ada.id), e.subscriptionCount(bob.id))
	}
}

func TestEndingASessionDeletesItsPushSubscriptionsAndAlsoPushNamesLegacyOnesOnly(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t)
	ada := e.register("ada")
	phone := e.login("ada")
	tablet := e.login("ada")
	phone.addDevice(t, fcmEndpoint("phone"))
	tabletID := tablet.addDevice(t, fcmEndpoint("tablet"))
	legacy := ada.addDevice(t, fcmEndpoint("legacy"))
	other := ada.addDevice(t, fcmEndpoint("other-legacy"))
	if _, err := e.pool.Exec(t.Context(), `UPDATE push_subscriptions SET session_id = NULL WHERE id = ANY($1)`, []string{legacy, other}); err != nil {
		t.Fatal(err)
	}
	phoneSession := phone.currentSessionID()

	// also_push names a legacy subscription and a bound one: only the legacy one may go.
	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/me/sessions/"+phoneSession+"?also_push="+legacy+"&also_push="+tabletID, nil)

	var left []string
	rows, err := e.pool.Query(t.Context(), `SELECT endpoint FROM push_subscriptions WHERE user_id = $1 ORDER BY endpoint`, ada.id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var endpoint string
		if err := rows.Scan(&endpoint); err != nil {
			t.Fatal(err)
		}
		left = append(left, endpoint)
	}
	want := []string{fcmEndpoint("other-legacy"), fcmEndpoint("tablet")}
	if len(left) != 2 || left[0] != want[0] || left[1] != want[1] {
		t.Errorf("subscriptions left: %v, want %v (the phone's by its session, the named legacy one by also_push; a bound row is not named away)", left, want)
	}
}

// A subscription of a session that expired stays in the table up to a day, and gets nothing.
func TestAnExpiredSessionsPushSubscriptionGetsNoPush(t *testing.T) {
	t.Parallel()
	f := newPushFixture(t)
	bindAndExpire := func(expiresAt string) {
		f.t.Helper()
		if _, err := f.pool.Exec(f.t.Context(), `UPDATE push_subscriptions SET session_id = (SELECT id FROM sessions WHERE user_id = $1) WHERE user_id = $1`, f.bob.id); err != nil {
			f.t.Fatal(err)
		}
		if _, err := f.pool.Exec(f.t.Context(), `UPDATE sessions SET expires_at = `+expiresAt+` WHERE user_id = $1`, f.bob.id); err != nil {
			f.t.Fatal(err)
		}
	}

	bindAndExpire(`now() - interval '1 minute'`)
	f.comment("nobody is listening")
	f.expectNoMessage("a push to a subscription whose session expired")

	bindAndExpire(`now() + interval '1 day'`)
	f.comment("somebody is again")
	f.waitForMessages(1)
}
