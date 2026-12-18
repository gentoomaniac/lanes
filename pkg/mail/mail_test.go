package mail_test

import (
	"context"
	"io"
	netmail "net/mail"
	"strings"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/mail"
	"github.com/gentoomaniac/lanes/pkg/mail/mailtest"
)

func send(cfg mail.Config, msg mail.Message) error {
	return mail.NewSMTP(cfg).Send(context.Background(), msg)
}

func TestSendInEveryTLSMode(t *testing.T) {
	for _, tlsMode := range []string{mail.TLSNone, mail.TLSStartTLS, mail.TLSImplicit} {
		t.Run(tlsMode, func(t *testing.T) {
			server := mailtest.New(t, tlsMode)
			cfg := server.Config()
			cfg.Username, cfg.Password = "robot", "s3cret"
			if err := send(cfg, mail.Message{To: "bob@example.com", Subject: "Hello", Text: "Hi Bob"}); err != nil {
				t.Fatal(err)
			}
			got := server.Messages()
			if len(got) != 1 || got[0].To != "bob@example.com" || got[0].From != "lanes@example.com" {
				t.Fatalf("messages: %+v", got)
			}
			if got[0].Username != "robot" || got[0].Password != "s3cret" {
				t.Errorf("credentials: %q %q", got[0].Username, got[0].Password)
			}
		})
	}
}

func TestMessageHeadersAndAlternatives(t *testing.T) {
	server := mailtest.New(t, mail.TLSNone)
	cfg := server.Config()
	cfg.FromName = "Lanes Kanban"
	if err := send(cfg, mail.Message{To: "bob@example.com", Subject: "Grüße", Text: "plain text", HTML: "<p>html</p>"}); err != nil {
		t.Fatal(err)
	}
	parsed, err := netmail.ReadMessage(strings.NewReader(server.Messages()[0].Data))
	if err != nil {
		t.Fatal(err)
	}
	from, err := parsed.Header.AddressList("From")
	if err != nil || from[0].Name != "Lanes Kanban" || from[0].Address != "lanes@example.com" {
		t.Errorf("From: %v %v", from, err)
	}
	for _, header := range []string{"Date", "Message-ID", "MIME-Version"} {
		if parsed.Header.Get(header) == "" {
			t.Errorf("missing %s header", header)
		}
	}
	if !strings.HasPrefix(parsed.Header.Get("Content-Type"), "multipart/alternative") {
		t.Errorf("Content-Type: %s", parsed.Header.Get("Content-Type"))
	}
	body, _ := io.ReadAll(parsed.Body)
	if !strings.Contains(string(body), "plain text") || !strings.Contains(string(body), "<p>html</p>") {
		t.Errorf("body: %s", body)
	}
}

func TestHeaderInjectionIsRejected(t *testing.T) {
	server := mailtest.New(t, mail.TLSNone)
	cfg := server.Config()
	cfg.FromName = "Lanes\r\nBcc: spy@example.com"

	for _, to := range []string{"bob@example.com\r\nBcc: spy@example.com", "bob@example.com>\r\nX: y", "Bob <bob@example.com>", "bob"} {
		if err := send(cfg, mail.Message{To: to, Subject: "x", Text: "x"}); err == nil {
			t.Errorf("recipient %q was accepted", to)
		}
	}
	if err := send(cfg, mail.Message{To: "bob@example.com", Subject: "Hi\r\nBcc: spy@example.com", Text: "x"}); err != nil {
		t.Fatal(err)
	}
	got := server.Messages()
	if len(got) != 1 {
		t.Fatalf("rejected recipients must not reach the server: %d messages", len(got))
	}
	parsed, err := netmail.ReadMessage(strings.NewReader(got[0].Data))
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Header.Get("Bcc") != "" {
		t.Error("a header was injected")
	}
}

func TestCancellingTheContextAbortsASendInProgress(t *testing.T) {
	server := mailtest.New(t, mail.TLSNone)
	ctx, cancel := context.WithCancel(context.Background())
	server.OnRecipient(func() {
		cancel()
		time.Sleep(300 * time.Millisecond) // the client has to notice before the server answers
	})
	err := mail.NewSMTP(server.Config()).Send(ctx, mail.Message{To: "bob@example.com", Subject: "Hello", Text: "Hi Bob"})
	if err == nil {
		t.Fatal("the mail was sent although the context was cancelled")
	}
	if got := server.Messages(); len(got) != 0 {
		t.Errorf("the server accepted %d messages", len(got))
	}
}

func TestSendFailsWithoutServer(t *testing.T) {
	cfg := mail.Config{Host: "127.0.0.1", Port: 1, FromAddress: "a@example.com", TLS: mail.TLSNone}
	if err := send(cfg, mail.Message{To: "bob@example.com", Subject: "x", Text: "x"}); err == nil {
		t.Fatal("expected a connection error")
	}
}
