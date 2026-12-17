package mail_test

import (
	"errors"
	netmail "net/mail"
	"strings"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/mail"
	"github.com/gentoomaniac/lanes/pkg/mail/mailtest"
)

func TestExtraHeadersAreSent(t *testing.T) {
	server := mailtest.New(t, mail.TLSNone)
	cfg := server.Config()
	cfg.ReplyTo = "admin@example.com"
	err := send(cfg, mail.Message{To: "bob@example.com", Subject: "x", Text: "x", Headers: map[string]string{
		"list-unsubscribe":      "<https://lanes.example.com/u?token=1>",
		"List-Unsubscribe-Post": "List-Unsubscribe=One-Click",
		"Auto-Submitted":        "auto-generated",
	}})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := netmail.ReadMessage(strings.NewReader(server.Messages()[0].Data))
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"List-Unsubscribe":      "<https://lanes.example.com/u?token=1>",
		"List-Unsubscribe-Post": "List-Unsubscribe=One-Click",
		"Auto-Submitted":        "auto-generated",
		"Reply-To":              "admin@example.com",
	} {
		if got := parsed.Header.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

func TestNoReplyToWithoutConfig(t *testing.T) {
	server := mailtest.New(t, mail.TLSNone)
	if err := send(server.Config(), mail.Message{To: "bob@example.com", Subject: "x", Text: "x"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(server.Messages()[0].Data, "Reply-To") {
		t.Error("a Reply-To was set without being configured")
	}
}

func TestBadHeadersAreRefusedBeforeConnecting(t *testing.T) {
	server := mailtest.New(t, mail.TLSNone)
	for name, headers := range map[string]map[string]string{
		"line break in a value": {"List-Unsubscribe": "<https://x>\r\nBcc: spy@example.com"},
		"line break in a name":  {"List-Unsubscribe\nBcc": "x"},
		"bare line feed":        {"Precedence": "bulk\nBcc: spy@example.com"},
		"header not allowed":    {"Bcc": "spy@example.com"},
		"reply-to of a message": {"Reply-To": "spy@example.com"},
		"subject replaced":      {"subject": "other"},
	} {
		t.Run(name, func(t *testing.T) {
			if err := send(server.Config(), mail.Message{To: "bob@example.com", Subject: "x", Text: "x", Headers: headers}); err == nil {
				t.Error("the headers were accepted")
			}
		})
	}
	if got := server.Messages(); len(got) != 0 {
		t.Errorf("%d messages reached the server", len(got))
	}
}

func TestPermanentRecipientRefusalIsTyped(t *testing.T) {
	server := mailtest.New(t, mail.TLSNone)
	msg := mail.Message{To: "bob@example.com", Subject: "x", Text: "x"}

	server.RefuseRecipients("550 no such user")
	var refused *mail.RecipientRefusedError
	if err := send(server.Config(), msg); !errors.As(err, &refused) || refused.Err.Code != 550 {
		t.Errorf("a 550 on RCPT TO gave %v", err)
	}

	server.RefuseRecipients("451 try later")
	if err := send(server.Config(), msg); err == nil || errors.As(err, &refused) {
		t.Errorf("a 451 on RCPT TO must fail without being a refusal, got %v", err)
	}
}
