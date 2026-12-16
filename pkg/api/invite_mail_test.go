package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

const inviteLinkPrefix = "https://lanes.example.com/register?invite="

// tokenIn returns the invite token of the link in a mail text.
func tokenIn(t *testing.T, text string) string {
	t.Helper()
	_, rest, found := strings.Cut(text, inviteLinkPrefix)
	if !found {
		t.Fatalf("no invite link in %q", text)
	}
	token, _, _ := strings.Cut(rest, "\n")
	return strings.TrimSpace(token)
}

func TestInviteIsMailedAndTheLinkWorks(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	m.setRegistrationMode(m.admin, "invite")

	created := m.admin.expect(http.StatusCreated, "POST", "/api/invites",
		obj{"emails": []string{"bob@example.com", "carol@example.com", "BOB@example.com"}})
	if mailed, _ := created["mailed"].([]any); len(mailed) != 2 || created["mail_failed"] != nil {
		t.Fatalf("response: %v", created)
	}
	messages := m.smtp.Messages()
	if len(messages) != 2 || messages[0].To != "bob@example.com" || messages[1].To != "carol@example.com" {
		t.Fatalf("messages: %+v", messages)
	}
	text := messages[0].Text(t)
	if !strings.Contains(text, "ada invited you") {
		t.Errorf("the mail should name the inviter: %q", text)
	}
	token := tokenIn(t, text)
	if token != created["token"] {
		t.Fatalf("token in the mail %q, created %q", token, created["token"])
	}
	m.signup(http.StatusCreated, "bob", token)
}

func TestInviteMailNeedsMailAndValidAddresses(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("ada")
	admin.expect(http.StatusBadRequest, "POST", "/api/invites", obj{"emails": []string{"bob@example.com"}})
	admin.expect(http.StatusCreated, "POST", "/api/invites", obj{"emails": []string{}})

	m := newMailEnv(t)
	tooMany := make([]string, 21)
	for i := range tooMany {
		tooMany[i] = path("user%d@example.com", i)
	}
	m.admin.expect(http.StatusBadRequest, "POST", "/api/invites", obj{"emails": tooMany})
	for _, bad := range []string{"nobody", "Bob <bob@example.com>", "bob@example.com\r\nBcc: spy@example.com"} {
		m.admin.expect(http.StatusBadRequest, "POST", "/api/invites", obj{"emails": []string{"ok@example.com", bad}})
	}
	if got := m.smtp.Messages(); len(got) != 0 {
		t.Errorf("nothing may be sent for a bad request: %+v", got)
	}
	if invites := m.admin.expectList(http.StatusOK, "GET", "/api/invites", nil); len(invites) != 0 {
		t.Errorf("a bad request created %d invites", len(invites))
	}
}

func TestInviteMailFailureIsReportedWithoutDetails(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	m.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"smtp_port": 1})

	created := m.admin.expect(http.StatusCreated, "POST", "/api/invites", obj{"emails": []string{"bob@example.com"}})
	failed, _ := created["mail_failed"].([]any)
	if len(failed) != 1 || failed[0] != "bob@example.com" || created["token"] == "" {
		t.Fatalf("response: %v", created)
	}
	raw, _ := json.Marshal(created)
	if strings.Contains(string(raw), "connect") || strings.Contains(string(raw), "127.0.0.1") {
		t.Errorf("SMTP details leaked: %s", raw)
	}
}

func TestInviteMailsAreRateLimited(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	twenty := make([]string, 20)
	for i := range twenty {
		twenty[i] = path("user%d@example.com", i)
	}
	m.admin.expect(http.StatusCreated, "POST", "/api/invites", obj{"emails": twenty})
	m.admin.expect(http.StatusCreated, "POST", "/api/invites", obj{"emails": twenty})
	m.admin.expect(http.StatusCreated, "POST", "/api/invites", obj{"emails": twenty[:10]})
	m.admin.expect(http.StatusTooManyRequests, "POST", "/api/invites", obj{"emails": twenty[:1]})
	// Invites without mail are not limited.
	m.admin.expect(http.StatusCreated, "POST", "/api/invites", obj{})
	if got := len(m.smtp.Messages()); got != 50 {
		t.Errorf("%d mails sent, want 50", got)
	}
}
