package api_test

import (
	"encoding/base64"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"
)

var unsubscribeLink = regexp.MustCompile(`List-Unsubscribe: <https://lanes\.example\.com/api/notification-mail/unsubscribe\?token=([A-Za-z0-9_-]+)>`)

// sendDigest makes bob a notification, lets the job mail it and returns the token of the
// unsubscribe link in that mail.
func (f digestFixture) sendDigest() string {
	f.t.Helper()
	sent := len(f.smtp.Messages())
	f.comment("something happened")
	f.age(11 * time.Minute)
	f.exec(`UPDATE users SET notification_mail_last_at = NULL WHERE id = $1`, f.bob.id)
	f.run()
	data := f.smtp.WaitForMessages(f.t, sent+1)[sent].Data
	found := unsubscribeLink.FindStringSubmatch(data)
	if found == nil {
		f.t.Fatalf("no unsubscribe link in the mail:\n%s", data)
	}
	return found[1]
}

// linkRequest sends a request to the unsubscribe route like a mail client: no cookie unless the
// client has some, and no CSRF header.
func (f digestFixture) linkRequest(c *http.Client, method, token, body string) *http.Response {
	f.t.Helper()
	return f.linkRequestAt(c, method, "/api/notification-mail/unsubscribe", token, body)
}

// linkRequestAt is linkRequest for the route of another scope.
func (f digestFixture) linkRequestAt(c *http.Client, method, path, token, body string) *http.Response {
	f.t.Helper()
	req, err := http.NewRequest(method, f.url+path+"?token="+token, strings.NewReader(body))
	if err != nil {
		f.t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := c.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

// withoutRedirects is a client that shows the redirect instead of following it.
func withoutRedirects() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (f digestFixture) copiesAreOn() bool {
	f.t.Helper()
	return f.bob.expect(http.StatusOK, "GET", mailSettingsPath, nil)["mail_notifications"] == true
}

func TestUnsubscribeByPostNeedsNoLoginAndNoHeader(t *testing.T) {
	t.Parallel()
	f := newDigestFixture(t)
	token := f.sendDigest()

	resp := f.linkRequest(&http.Client{}, "POST", token, "List-Unsubscribe=One-Click")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "private, no-store" {
		t.Fatalf("POST: %d, Cache-Control %q", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
	if f.copiesAreOn() {
		t.Fatal("the copies are still on")
	}
	if f.linkRequest(&http.Client{}, "POST", token, "List-Unsubscribe=One-Click").StatusCode != http.StatusOK {
		t.Error("unsubscribing twice must work, as mail clients retry")
	}
}

func TestUnsubscribeByGetOnlyRedirectsToThePage(t *testing.T) {
	t.Parallel()
	f := newDigestFixture(t)
	token := f.sendDigest()

	resp := f.linkRequest(withoutRedirects(), "GET", token, "")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/unsubscribe?token="+token {
		t.Fatalf("GET: %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if !f.copiesAreOn() {
		t.Fatal("a GET unsubscribed: a scanner that opens the links of a mail would do it too")
	}
	if got := f.linkRequest(withoutRedirects(), "GET", "bad-token", "").StatusCode; got != http.StatusSeeOther {
		t.Errorf("GET with a bad token: %d; the page tells, the redirect does not look at it", got)
	}
}

func TestUnsubscribeIgnoresTheCookieOfWhoeverSendsIt(t *testing.T) {
	t.Parallel()
	f := newDigestFixture(t)
	token := f.sendDigest()
	cleo := f.register("cleo")
	f.exec(`UPDATE users SET mail_notifications = true WHERE id = $1`, cleo.id)

	if got := f.linkRequest(cleo.http, "POST", token, "List-Unsubscribe=One-Click").StatusCode; got != http.StatusOK {
		t.Fatalf("POST with a cookie: %d", got)
	}
	if f.copiesAreOn() {
		t.Error("the copies of the token's user are still on")
	}
	if f.count(`SELECT count(*) FROM users WHERE id = $1 AND mail_notifications`, cleo.id) != 1 {
		t.Error("the link acted as the session that sent it")
	}
}

func TestUnsubscribeRefusesForgedTokens(t *testing.T) {
	t.Parallel()
	f := newDigestFixture(t)
	token := f.sendDigest()
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 49 || raw[0] != 1 {
		t.Fatalf("token %q: version byte, 16 bytes of user and 32 of signature expected", token)
	}
	cleo := f.register("cleo")
	f.exec(`UPDATE users SET mail_notifications = true, notification_mail_confirmed_email = email WHERE id = $1`, cleo.id)

	edit := func(change func(raw []byte)) string {
		forged := append([]byte(nil), raw...)
		change(forged)
		return base64.RawURLEncoding.EncodeToString(forged)
	}
	cleoID := strings.ReplaceAll(cleo.id, "-", "")
	for name, forged := range map[string]string{
		"a changed signature": edit(func(b []byte) { b[len(b)-1] ^= 1 }),
		"another version":     edit(func(b []byte) { b[0] = 2 }),
		"another user":        edit(func(b []byte) { copy(b[1:17], mustDecodeHex(t, cleoID)) }),
		"cut short":           token[:len(token)-4],
		"empty":               "",
		"not base64":          "!!!!",
	} {
		if got := f.linkRequest(&http.Client{}, "POST", forged, "List-Unsubscribe=One-Click").StatusCode; got != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", name, got)
		}
	}
	if !f.copiesAreOn() || f.count(`SELECT count(*) FROM users WHERE id = $1 AND mail_notifications`, cleo.id) != 1 {
		t.Fatal("a forged token turned copies off")
	}

	// A token is for the address the copies went to.
	f.exec(`UPDATE users SET notification_mail_confirmed_email = 'bob@elsewhere.example' WHERE id = $1`, f.bob.id)
	if got := f.linkRequest(&http.Client{}, "POST", token, "List-Unsubscribe=One-Click").StatusCode; got != http.StatusBadRequest {
		t.Errorf("a token of another address: %d, want 400", got)
	}
}

func mustDecodeHex(t *testing.T, s string) []byte {
	t.Helper()
	out := make([]byte, len(s)/2)
	for i := range out {
		var b byte
		for _, c := range s[2*i : 2*i+2] {
			b = b<<4 | byte(strings.IndexRune("0123456789abcdef", c))
		}
		out[i] = b
	}
	return out
}

func TestUnsubscribeIsLimitedPerClientAddress(t *testing.T) {
	t.Parallel()
	f := newDigestFixture(t)
	var last int
	for range 121 {
		last = f.linkRequest(&http.Client{}, "POST", "x", "").StatusCode
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("the 121st request of an hour: %d, want 429", last)
	}
}

func TestTheLinkKeyIsStoredOnceAndShownNowhere(t *testing.T) {
	t.Parallel()
	f := newDigestFixture(t)
	first := f.sendDigest()
	second := f.sendDigest()
	if first != second {
		t.Error("the key changed between two mails")
	}
	if keys := f.storedSettingKeys("mail_link"); len(keys) != 1 || keys[0] != "mail_link_key" {
		t.Fatalf("stored keys: %v", keys)
	}
	settings := f.admin.expect(http.StatusOK, "GET", "/api/admin/settings", nil)
	for key := range settings {
		if strings.Contains(key, "link_key") {
			t.Errorf("the settings API shows %s", key)
		}
	}
	if strings.Contains(f.auditText(), "mail_link_key") {
		t.Error("the key is in the audit log")
	}
}
