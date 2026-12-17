package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/config"
	"github.com/gentoomaniac/lanes/pkg/mail"
	"github.com/gentoomaniac/lanes/pkg/mail/mailtest"
)

const smtpPassword = "hunter2-smtp"

// mailEnv is an API whose admin "ada" has pointed the server at a fake SMTP server.
type mailEnv struct {
	*env
	admin *client
	smtp  *mailtest.Server
}

// newMailEnv starts a server with mail: its first account becomes the admin who sets SMTP up.
func newMailEnv(t *testing.T, options ...envOption) mailEnv {
	t.Helper()
	e := newEnv(t, options...)
	m := mailEnv{env: e, admin: e.register("ada"), smtp: mailtest.New(t, mail.TLSNone)}
	m.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{
		"smtp_host": "127.0.0.1", "smtp_port": m.smtp.Port, "smtp_tls": "none",
		"smtp_username": "robot", "smtp_password": smtpPassword,
		"smtp_from_address": "lanes@example.com", "smtp_from_name": "Lanes",
		"public_url": "https://lanes.example.com/",
	})
	return m
}

func TestMailIsOffUntilConfigured(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("ada")

	settings := admin.expect(http.StatusOK, "GET", "/api/admin/settings", nil)
	if settings["mail_enabled"] != false || settings["smtp_password_set"] != false || settings["smtp_port"] != float64(587) || settings["smtp_tls"] != "starttls" {
		t.Fatalf("default mail settings: %v", settings)
	}
	if info := e.newClient().expect(http.StatusOK, "GET", "/api/auth/registration", nil); info["mail_enabled"] != false {
		t.Errorf("registration info: %v", info)
	}
	admin.expect(http.StatusBadRequest, "POST", "/api/admin/settings/test-mail", nil)

	// Host and sender alone are not enough: every mail carries a link, which needs the public URL.
	admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"smtp_host": "mail.example.com", "smtp_from_address": "lanes@example.com"})
	if settings := admin.expect(http.StatusOK, "GET", "/api/admin/settings", nil); settings["mail_enabled"] != false {
		t.Errorf("mail enabled without a public URL: %v", settings)
	}
}

func TestMailSettingsStartFromTheConfig(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withConfig(config.Config{
		SMTPHost: "mail.example.com", SMTPFromAddress: "lanes@example.com", PublicURL: "https://lanes.example.com",
		SMTPPassword: "from-env", SMTPPort: 465, SMTPTLS: mail.TLSImplicit,
	}))
	admin := e.register("ada")
	settings := admin.expect(http.StatusOK, "GET", "/api/admin/settings", nil)
	if settings["mail_enabled"] != true || settings["smtp_port"] != float64(465) || settings["smtp_tls"] != "tls" || settings["smtp_password_set"] != true {
		t.Fatalf("settings: %v", settings)
	}
}

func TestMailSettingsAreAdminOnlyAndKeepThePasswordSecret(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")

	bob.expect(http.StatusForbidden, "PATCH", "/api/admin/settings", obj{"smtp_host": "evil.example.com"})
	bob.expect(http.StatusForbidden, "POST", "/api/admin/settings/test-mail", nil)
	m.newClient().expect(http.StatusUnauthorized, "POST", "/api/admin/settings/test-mail", nil)

	settings := m.admin.expect(http.StatusOK, "GET", "/api/admin/settings", nil)
	if settings["mail_enabled"] != true || settings["smtp_password_set"] != true || settings["public_url"] != "https://lanes.example.com" {
		t.Fatalf("settings: %v", settings)
	}
	patched := m.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"smtp_from_name": "Kanban"})
	for _, response := range []obj{settings, patched} {
		raw, _ := json.Marshal(response)
		if strings.Contains(string(raw), smtpPassword) || response["smtp_password"] != nil {
			t.Errorf("the SMTP password is in the response: %s", raw)
		}
	}
	if patched["smtp_password_set"] != true {
		t.Errorf("a patch without a password must keep it: %v", patched)
	}

	cleared := m.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"smtp_password": ""})
	if cleared["smtp_password_set"] != false {
		t.Errorf("an empty password clears it: %v", cleared)
	}
}

func TestMailSettingsAreValidated(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	for _, invalid := range []obj{
		{"smtp_port": 0},
		{"smtp_port": 70000},
		{"smtp_tls": "ssl"},
		{"smtp_host": "mail.example.com/path"},
		{"smtp_from_address": "not an address"},
		{"smtp_from_address": "Lanes <lanes@example.com>"},
		{"smtp_from_name": "Lanes\r\nBcc: spy@example.com"},
		{"smtp_reply_to": "Lanes <lanes@example.com>"},
		{"smtp_reply_to": "x@example.com\r\nBcc: spy@example.com"},
		{"public_url": "ftp://lanes.example.com"},
		{"public_url": "lanes.example.com"},
		{"public_url": "https://lanes.example.com/?x=1"},
	} {
		m.admin.expect(http.StatusBadRequest, "PATCH", "/api/admin/settings", invalid)
	}
}

func TestReplyToIsSetOnlyWhenConfigured(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	m.admin.expect(http.StatusOK, "POST", "/api/admin/settings/test-mail", nil)
	m.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"smtp_reply_to": "desk@example.com"})
	m.admin.expect(http.StatusOK, "POST", "/api/admin/settings/test-mail", nil)

	got := m.smtp.WaitForMessages(t, 2)
	if strings.Contains(got[0].Data, "Reply-To") {
		t.Error("a Reply-To without smtp_reply_to")
	}
	if !strings.Contains(got[1].Data, "Reply-To: desk@example.com\n") {
		t.Errorf("no Reply-To after setting smtp_reply_to:\n%s", got[1].Data)
	}
}

func TestTestMailGoesToTheAdmin(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	m.admin.expect(http.StatusOK, "POST", "/api/admin/settings/test-mail", nil)

	got := m.smtp.Messages()
	if len(got) != 1 || got[0].To != "ada@example.com" || got[0].From != "lanes@example.com" {
		t.Fatalf("messages: %+v", got)
	}
	if got[0].Username != "robot" || got[0].Password != smtpPassword {
		t.Errorf("credentials: %q %q", got[0].Username, got[0].Password)
	}
}

func TestTestMailShowsTheAdminWhatWentWrong(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	m.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"smtp_port": 1})
	failed := m.admin.expect(http.StatusBadGateway, "POST", "/api/admin/settings/test-mail", nil)
	if !strings.Contains(strOf(t, failed, "error"), "connect") {
		t.Errorf("error for the admin: %v", failed)
	}
}

func TestMailsPerUserAreRateLimited(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	for range 50 {
		m.admin.expect(http.StatusOK, "POST", "/api/admin/settings/test-mail", nil)
	}
	m.admin.expect(http.StatusTooManyRequests, "POST", "/api/admin/settings/test-mail", nil)
}
