package api_test

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const firefoxOnLinux = "Mozilla/5.0 (X11; Linux x86_64; rv:130.0) Gecko/20100101 Firefox/130.0"

// pushKeys are the keys of a browser's subscription, as PushSubscription.toJSON() gives them.
func pushKeys(t *testing.T) obj {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	if _, err := rand.Read(auth); err != nil {
		t.Fatal(err)
	}
	return obj{
		"p256dh": base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()),
		"auth":   base64.RawURLEncoding.EncodeToString(auth),
	}
}

func fcmEndpoint(name string) string { return "https://fcm.googleapis.com/fcm/send/" + name }

// subscription is the body of the PUT of a subscription.
func subscription(t *testing.T, endpoint string, more ...obj) obj {
	t.Helper()
	body := obj{"endpoint": endpoint, "keys": pushKeys(t)}
	for _, extra := range more {
		for key, value := range extra {
			body[key] = value
		}
	}
	return body
}

// addDevice saves a subscription and returns its id.
func (c *client) addDevice(t *testing.T, endpoint string, more ...obj) string {
	t.Helper()
	return strOf(t, c.expect(http.StatusOK, "PUT", "/api/me/push-subscriptions", subscription(t, endpoint, more...)), "id")
}

func (e *env) subscriptionCount(userID string) int {
	e.t.Helper()
	var count int
	if err := e.pool.QueryRow(e.t.Context(), `SELECT count(*) FROM push_subscriptions WHERE user_id = $1`, userID).Scan(&count); err != nil {
		e.t.Fatal(err)
	}
	return count
}

func (e *env) tombstoneCount() int {
	e.t.Helper()
	var count int
	if err := e.pool.QueryRow(e.t.Context(), `SELECT count(*) FROM push_endpoint_tombstones`).Scan(&count); err != nil {
		e.t.Fatal(err)
	}
	return count
}

func TestPushSubscriptionIsSavedOnceAndListedWithoutEndpointOrKeys(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t)
	ada := e.register("ada")
	endpoint := fcmEndpoint("secret-endpoint-token")
	body := subscription(t, endpoint)

	first := ada.expect(http.StatusOK, "PUT", "/api/me/push-subscriptions", body)
	again := ada.expect(http.StatusOK, "PUT", "/api/me/push-subscriptions", body)

	if first["id"] == nil || first["id"] != again["id"] || e.subscriptionCount(ada.id) != 1 {
		t.Fatalf("a repeated PUT must confirm the same subscription: %v, %v, %d rows", first, again, e.subscriptionCount(ada.id))
	}
	list := ada.expectList(http.StatusOK, "GET", "/api/me/push-subscriptions", nil)
	if len(list) != 1 || list[0]["id"] != first["id"] || list[0]["label"] == "" || list[0]["last_success_at"] != nil {
		t.Fatalf("list: %v", list)
	}
	for key, value := range list[0] {
		if text, ok := value.(string); ok && (strings.Contains(text, "secret-endpoint-token") || strings.Contains(text, fmt.Sprint(body["keys"].(obj)["auth"]))) {
			t.Errorf("%s leaks the endpoint or a key: %v", key, list[0])
		}
	}
	e.newClient().expectStatus(http.StatusUnauthorized, "GET", "/api/me/push-subscriptions", nil)
}

func TestPushSubscriptionLabelNamesBrowserAndSystem(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t)
	ada := e.register("ada")
	ada.userAgent = firefoxOnLinux
	ada.addDevice(t, fcmEndpoint("one"))

	if label := ada.expectList(http.StatusOK, "GET", "/api/me/push-subscriptions", nil)[0]["label"]; label != "Firefox on Linux" {
		t.Errorf("label = %v", label)
	}
}

func TestPushSubscriptionRefusesEverythingThatIsNotAPushService(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t)
	ada := e.register("ada")
	keys := pushKeys(t)
	for _, endpoint := range []string{
		"http://fcm.googleapis.com/fcm/send/x",
		"https://evilfcm.googleapis.com/x",
		"https://fcm.googleapis.com.evil.com/x",
		"https://user@fcm.googleapis.com/x",
		"https://fcm.googleapis.com:8443/x",
		"https://fcm.googleapis.com/x#fragment",
		"https://127.0.0.1/x",
		"https://169.254.169.254/latest/meta-data",
		"https://[::1]/x",
		"https://localhost/x",
		"https://example.com/x",
		"https://fcm.googleapis.com/" + strings.Repeat("a", 1024),
		"",
	} {
		ada.expect(http.StatusBadRequest, "PUT", "/api/me/push-subscriptions", obj{"endpoint": endpoint, "keys": keys})
	}
	for name, badKeys := range map[string]obj{
		"short p256dh":  {"p256dh": "AAAA", "auth": keys["auth"]},
		"no point":      {"p256dh": base64.RawURLEncoding.EncodeToString(make([]byte, 65)), "auth": keys["auth"]},
		"short auth":    {"p256dh": keys["p256dh"], "auth": "AAAA"},
		"not base64url": {"p256dh": "%%%", "auth": keys["auth"]},
		"missing":       {},
	} {
		if status := ada.do("PUT", "/api/me/push-subscriptions", obj{"endpoint": fcmEndpoint("ok"), "keys": badKeys}, nil); status != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, status)
		}
	}
	if e.subscriptionCount(ada.id) != 0 {
		t.Error("a refused subscription was saved")
	}
}

func TestPushSubscriptionNeedsPushToBeOn(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t)
	ada := e.register("ada")
	ada.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"push_enabled": false})

	ada.expect(http.StatusConflict, "PUT", "/api/me/push-subscriptions", subscription(t, fcmEndpoint("one")))
}

func TestPushSubscriptionOfAnotherAccountMovesOnlyOnRequest(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t)
	ada, bob := e.register("ada"), e.register("bob")
	endpoint := fcmEndpoint("shared-browser")
	ada.addDevice(t, endpoint)

	if answer := bob.expect(http.StatusConflict, "PUT", "/api/me/push-subscriptions", subscription(t, endpoint)); answer["code"] != "push_endpoint_taken" {
		t.Fatalf("answer: %v", answer)
	}
	if e.subscriptionCount(ada.id) != 1 || e.subscriptionCount(bob.id) != 0 {
		t.Fatal("the endpoint moved without being asked to")
	}
	bobsID := bob.addDevice(t, endpoint, obj{"move": true})

	if e.subscriptionCount(ada.id) != 0 || e.subscriptionCount(bob.id) != 1 {
		t.Fatalf("after the move ada has %d, bob %d", e.subscriptionCount(ada.id), e.subscriptionCount(bob.id))
	}
	ada.expectStatus(http.StatusNotFound, "DELETE", "/api/me/push-subscriptions/"+bobsID, nil)
	if e.subscriptionCount(bob.id) != 1 {
		t.Error("ada removed bob's device")
	}
}

func TestPushSubscriptionsAreCappedPerAccount(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t)
	ada := e.register("ada")
	for i := range 10 {
		ada.addDevice(t, fcmEndpoint(fmt.Sprint("device-", i)))
	}

	if answer := ada.expect(http.StatusConflict, "PUT", "/api/me/push-subscriptions", subscription(t, fcmEndpoint("one-too-many"))); answer["code"] != "push_device_limit" {
		t.Fatalf("answer: %v", answer)
	}
	ada.addDevice(t, fcmEndpoint("device-3")) // a known device is no new one
	if e.subscriptionCount(ada.id) != 10 {
		t.Errorf("%d devices", e.subscriptionCount(ada.id))
	}
}

func TestRemovingADeviceFromAnotherDeviceKeepsItFromComingBack(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t)
	laptop, phone := e.register("ada"), e.newClient()
	phone.expect(http.StatusOK, "POST", "/api/auth/login", obj{"email": "ada@example.com", "password": laptop.password})
	phonesEndpoint := fcmEndpoint("phone")
	phonesID := phone.addDevice(t, phonesEndpoint)
	laptop.addDevice(t, fcmEndpoint("laptop"))

	laptop.expectStatus(http.StatusNoContent, "DELETE", "/api/me/push-subscriptions/"+phonesID, nil)

	if answer := phone.expect(http.StatusGone, "PUT", "/api/me/push-subscriptions", subscription(t, phonesEndpoint)); answer["code"] != "push_device_removed" {
		t.Fatalf("answer: %v", answer)
	}
	// The pushsubscriptionchange handler names the endpoint it replaces.
	phone.expect(http.StatusGone, "PUT", "/api/me/push-subscriptions", subscription(t, fcmEndpoint("renewed"), obj{"old_endpoint": phonesEndpoint}))
	if e.subscriptionCount(laptop.id) != 1 {
		t.Fatal("a removed device came back")
	}
	phone.addDevice(t, fcmEndpoint("phone-after-turning-on-again"))
	if e.subscriptionCount(laptop.id) != 2 {
		t.Fatal("a new endpoint of the same device must be allowed")
	}
}

func TestRemovingADeviceByItselfLeavesNoTombstone(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t)
	ada := e.register("ada")
	endpoint := fcmEndpoint("browser")
	id := ada.addDevice(t, endpoint)

	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/me/push-subscriptions/"+id+"?self=1", nil)

	if e.tombstoneCount() != 0 {
		t.Fatal("logging out or turning push off wrote a tombstone")
	}
	ada.addDevice(t, endpoint)
	ada.expectStatus(http.StatusNotFound, "DELETE", "/api/me/push-subscriptions/"+id, nil)
	ada.expectStatus(http.StatusNotFound, "DELETE", "/api/me/push-subscriptions/not-an-id", nil)
}

func TestPushRoutesRefuseTokensAndVisitors(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t)
	ada := e.register("ada")
	id := ada.addDevice(t, fcmEndpoint("browser"))
	token := createToken(t, ada, "script", nil)

	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/me/push-subscriptions"},
		{"PUT", "/api/me/push-subscriptions"},
		{"DELETE", "/api/me/push-subscriptions/" + id},
		{"GET", "/api/me/push/config"},
	} {
		if status, _ := e.withToken(token, tc.method, tc.path, subscription(t, fcmEndpoint("planted"))); status != http.StatusForbidden {
			t.Errorf("%s %s with a token: %d, want 403", tc.method, tc.path, status)
		}
	}
	if e.subscriptionCount(ada.id) != 1 {
		t.Error("a token changed the subscriptions")
	}
	e.newClient().expect(http.StatusUnauthorized, "PUT", "/api/me/push-subscriptions", subscription(t, fcmEndpoint("anonymous")))
}

func TestExtraPushHostsNeedThePasswordAndAreChecked(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t)
	ada := e.register("ada")
	ada.expect(http.StatusBadRequest, "PUT", "/api/me/push-subscriptions", subscription(t, "https://push.example.org/x"))

	for _, bad := range []string{"com", "*.example.org", "example.org:443", "10.0.0.1", "https://example.org"} {
		ada.expect(http.StatusBadRequest, "PATCH", "/api/admin/settings", obj{"push_extra_hosts": bad})
	}
	e.endSudo()
	if answer := ada.expect(http.StatusForbidden, "PATCH", "/api/admin/settings", obj{"push_extra_hosts": "push.example.org"}); answer["code"] != "password_required" {
		t.Fatalf("without the password: %v", answer)
	}
	ada.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": ada.password})
	settings := ada.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"push_extra_hosts": " Push.Example.org , other.example.net"})

	if settings["push_extra_hosts"] != "push.example.org,other.example.net" {
		t.Fatalf("stored value: %v", settings["push_extra_hosts"])
	}
	ada.addDevice(t, "https://push.example.org/x")
	ada.addDevice(t, "https://eu.push.example.org/x")
	ada.expect(http.StatusBadRequest, "PUT", "/api/me/push-subscriptions", subscription(t, "https://xpush.example.org/x"))
	if rows := e.auditRows("setting.changed"); len(rows) == 0 {
		t.Error("changing the extra hosts was not audited")
	}
}

func TestResettingTheKeysDeletesSubscriptionsAndTombstones(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t)
	ada, bob := e.register("ada"), e.register("bob")
	ada.addDevice(t, fcmEndpoint("ada"))
	removed := bob.addDevice(t, fcmEndpoint("removed"))
	bob.addDevice(t, fcmEndpoint("bob"))
	bob.expectStatus(http.StatusNoContent, "DELETE", "/api/me/push-subscriptions/"+removed, nil)
	if e.tombstoneCount() != 1 {
		t.Fatal("setup: no tombstone")
	}

	ada.expect(http.StatusOK, "POST", "/api/admin/push/reset-keys", nil)

	if e.subscriptionCount(ada.id)+e.subscriptionCount(bob.id) != 0 || e.tombstoneCount() != 0 {
		t.Errorf("subscriptions left: ada %d, bob %d, tombstones %d", e.subscriptionCount(ada.id), e.subscriptionCount(bob.id), e.tombstoneCount())
	}
	if row := e.onlyAuditRow("push.keys_rotated"); row.Details["subscriptions_deleted"] != float64(2) {
		t.Errorf("audit details: %v", row.Details)
	}
}

func TestEndingAccessDeletesThePushSubscriptionsWithoutATombstone(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t)
	admin := e.register("admin")

	withDevice := func(name string) *client {
		c := e.register(name)
		c.addDevice(t, fcmEndpoint(name))
		return c
	}
	assertGone := func(what string, c *client) {
		t.Helper()
		if n := e.subscriptionCount(c.id); n != 0 {
			t.Errorf("%s left %d subscriptions", what, n)
		}
		if n := e.tombstoneCount(); n != 0 {
			t.Errorf("%s wrote %d tombstones", what, n)
		}
	}

	signedOut := withDevice("signedout")
	signedOut.expectStatus(http.StatusNoContent, "POST", "/api/me/sign-out-everywhere", obj{})
	assertGone("sign out everywhere", signedOut)

	reset := withDevice("reset")
	admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+reset.id, obj{"password": "reset-password"})
	assertGone("an admin's password reset", reset)

	deactivated := withDevice("deactivated")
	admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+deactivated.id, obj{"deactivated": true})
	assertGone("deactivation", deactivated)

	changed := withDevice("changed")
	otherDevice := e.login("changed")
	otherDevice.addDevice(t, fcmEndpoint("changed-phone"))
	changed.expect(http.StatusOK, "PATCH", "/api/me", obj{"password": "a-new-password", "current_password": "password-changed"})
	assertGone("a password change", changed)
	changed.addDevice(t, fcmEndpoint("changed")) // the browser that changed it brings its own back
}

func TestAMailedPasswordResetDeletesThePushSubscriptions(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	bob.addDevice(t, fcmEndpoint("bob"))
	token := m.requestResetToken("bob@example.com")

	m.reset(http.StatusNoContent, token, "a-brand-new-password")

	if n := m.subscriptionCount(bob.id); n != 0 {
		t.Errorf("%d subscriptions left", n)
	}
	if n := m.tombstoneCount(); n != 0 {
		t.Errorf("%d tombstones", n)
	}
}

func TestADeletedAccountTakesItsPushRowsAlong(t *testing.T) {
	t.Parallel()
	e := newPushEnv(t)
	e.register("ada")
	bob := e.register("bob")
	id := bob.addDevice(t, fcmEndpoint("bob"))
	bob.expectStatus(http.StatusNoContent, "DELETE", "/api/me/push-subscriptions/"+id, nil)
	bob.addDevice(t, fcmEndpoint("bob-again"))

	if _, err := e.pool.Exec(t.Context(), `DELETE FROM users WHERE id = $1`, bob.id); err != nil {
		t.Fatal(err)
	}

	if e.subscriptionCount(bob.id) != 0 || e.tombstoneCount() != 0 {
		t.Error("rows of a deleted account are left")
	}
}
