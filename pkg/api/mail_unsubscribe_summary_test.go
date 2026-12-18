package api_test

import (
	"context"
	"encoding/base64"
	"net/http"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/api"
)

const summaryUnsubscribePath = "/api/notification-mail/unsubscribe-summary"

// summaryFixture is the digest fixture with the summary switched on for bob, who has a confirmed
// address; the scopes of the links are tested without the summary mail, which comes later.
type summaryFixture struct{ digestFixture }

func newSummaryFixture(t *testing.T) summaryFixture {
	t.Helper()
	f := summaryFixture{newDigestFixture(t)}
	f.exec(`UPDATE users SET daily_summary = true WHERE id = $1`, f.bob.id)
	return f
}

func (f summaryFixture) token(scope string) string {
	f.t.Helper()
	token, err := api.UnsubscribeToken(context.Background(), f.pool, scope, f.bob.id, "bob@example.com")
	if err != nil {
		f.t.Fatal(err)
	}
	return token
}

func (f summaryFixture) summaryIsOn() bool {
	f.t.Helper()
	return f.bob.expect(http.StatusOK, "GET", mailSettingsPath, nil)["daily_summary"] == true
}

func TestSummaryUnsubscribeTurnsOffTheSummaryOnly(t *testing.T) {
	t.Parallel()
	f := newSummaryFixture(t)

	resp := f.linkRequestAt(&http.Client{}, "POST", summaryUnsubscribePath, f.token("summary"), "List-Unsubscribe=One-Click")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "private, no-store" {
		t.Fatalf("POST: %d, Cache-Control %q", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
	if f.summaryIsOn() {
		t.Error("the summary is still on")
	}
	if !f.copiesAreOn() {
		t.Error("the summary link turned the mail copies off")
	}
}

func TestCopiesUnsubscribeLeavesTheSummaryOn(t *testing.T) {
	t.Parallel()
	f := newSummaryFixture(t)

	if got := f.linkRequest(&http.Client{}, "POST", f.token("copies"), "List-Unsubscribe=One-Click").StatusCode; got != http.StatusOK {
		t.Fatalf("POST: %d", got)
	}
	if f.copiesAreOn() || !f.summaryIsOn() {
		t.Error("the link of the copies must turn off the copies and nothing else")
	}
}

func TestEachUnsubscribeRouteRefusesTheTokenOfTheOtherScope(t *testing.T) {
	t.Parallel()
	f := newSummaryFixture(t)

	if got := f.linkRequestAt(&http.Client{}, "POST", summaryUnsubscribePath, f.token("copies"), "").StatusCode; got != http.StatusBadRequest {
		t.Errorf("a copies token on the summary route: %d, want 400", got)
	}
	if got := f.linkRequest(&http.Client{}, "POST", f.token("summary"), "").StatusCode; got != http.StatusBadRequest {
		t.Errorf("a summary token on the copies route: %d, want 400", got)
	}
	if !f.copiesAreOn() || !f.summaryIsOn() {
		t.Fatal("a token of the wrong scope switched something off")
	}
}

func TestSummaryUnsubscribeByGetOnlyRedirectsToThePage(t *testing.T) {
	t.Parallel()
	f := newSummaryFixture(t)
	token := f.token("summary")

	resp := f.linkRequestAt(withoutRedirects(), "GET", summaryUnsubscribePath, token, "")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/unsubscribe?token="+token+"&scope=summary" {
		t.Fatalf("GET: %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if !f.summaryIsOn() {
		t.Fatal("a GET unsubscribed")
	}
}

func TestSummaryUnsubscribeIgnoresCookiesAndRefusesForgedTokens(t *testing.T) {
	t.Parallel()
	f := newSummaryFixture(t)
	token := f.token("summary")
	cleo := f.register("cleo")
	f.exec(`UPDATE users SET daily_summary = true, notification_mail_confirmed_email = email WHERE id = $1`, cleo.id)

	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 49 || raw[0] != 2 {
		t.Fatalf("token %q: version byte 2, 16 bytes of user and 32 of signature expected", token)
	}
	changed := append([]byte(nil), raw...)
	changed[len(changed)-1] ^= 1
	for name, forged := range map[string]string{
		"a changed signature": base64.RawURLEncoding.EncodeToString(changed),
		"cut short":           token[:len(token)-4],
		"empty":               "",
	} {
		if got := f.linkRequestAt(&http.Client{}, "POST", summaryUnsubscribePath, forged, "").StatusCode; got != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", name, got)
		}
	}
	otherUser, err := api.UnsubscribeToken(context.Background(), f.pool, "summary", cleo.id, "bob@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if got := f.linkRequestAt(&http.Client{}, "POST", summaryUnsubscribePath, otherUser, "").StatusCode; got != http.StatusBadRequest {
		t.Errorf("a token signed for another address: %d, want 400", got)
	}
	if !f.summaryIsOn() {
		t.Fatal("a forged token turned the summary off")
	}

	// The cookie of another account neither helps nor hurts: the token decides.
	if got := f.linkRequestAt(cleo.http, "POST", summaryUnsubscribePath, token, "").StatusCode; got != http.StatusOK {
		t.Fatalf("POST with a cookie: %d", got)
	}
	if f.summaryIsOn() || f.count(`SELECT count(*) FROM users WHERE id = $1 AND daily_summary`, cleo.id) != 1 {
		t.Error("the link acted as the session that sent it")
	}

	// A token is for the address the mails went to.
	f.exec(`UPDATE users SET daily_summary = true, notification_mail_confirmed_email = 'bob@elsewhere.example' WHERE id = $1`, f.bob.id)
	if got := f.linkRequestAt(&http.Client{}, "POST", summaryUnsubscribePath, token, "").StatusCode; got != http.StatusBadRequest {
		t.Errorf("a token of another address: %d, want 400", got)
	}
}
