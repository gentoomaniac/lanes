// Package mail sends the server's emails over SMTP. It uses the standard library's net/smtp:
// that is all a client needs (STARTTLS, PLAIN auth, DATA), and it saves a dependency. The
// package is frozen but stable. The message is built here, in one place that rejects header
// injection.
package mail

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	netmail "net/mail"
	"net/smtp"
	"net/textproto"
	"slices"
	"strconv"
	"strings"
	"time"
)

// How the connection to the SMTP server is secured.
const (
	TLSNone     = "none"     // plain text; only for a trusted local relay
	TLSStartTLS = "starttls" // plain connection upgraded with STARTTLS, usually port 587
	TLSImplicit = "tls"      // TLS from the first byte, usually port 465
)

const (
	dialTimeout = 10 * time.Second
	// sendTimeout bounds the whole conversation with the server, so a stalled server cannot
	// hold a request or goroutine for long.
	sendTimeout = 30 * time.Second
)

// Message is one email to one recipient. Text is required; HTML is an optional second version.
type Message struct {
	To      string
	Subject string
	Text    string
	HTML    string
	// InlineImages travel inside the message and are shown by the HTML through "cid:" links,
	// so they load even where the recipient's mail client cannot reach the server.
	InlineImages []InlineImage
	// Headers are extra headers, only those of allowedHeaders. Send refuses CR or LF in a name or
	// a value instead of stripping it, so a header is never silently changed.
	Headers map[string]string
}

// allowedHeaders are the extra headers a message may carry, in canonical form. Everything else is
// set by render, so a caller cannot replace From, To or Subject through Headers. Reply-To is not
// one of them: it comes from Config.ReplyTo, so a message cannot add a second one.
var allowedHeaders = map[string]bool{
	"List-Unsubscribe":      true,
	"List-Unsubscribe-Post": true,
	"Auto-Submitted":        true,
	"Precedence":            true,
}

// RecipientRefusedError is the SMTP server's permanent refusal (a 5xx reply to RCPT TO) of the
// recipient: the address does not exist or does not take mail. Retrying cannot help, unlike
// every other failure of Send, which may be transient.
type RecipientRefusedError struct{ Err *textproto.Error }

func (e *RecipientRefusedError) Error() string {
	return "the server refused the recipient: " + e.Err.Error()
}
func (e *RecipientRefusedError) Unwrap() error { return e.Err }

// InlineImage is a picture the HTML refers to as <img src="cid:ContentID">.
type InlineImage struct {
	ContentID string // without angle brackets
	MediaType string // such as image/png
	Data      []byte
}

// Mailer sends messages. The server depends only on this interface, so the notification emails
// of a later task can use the same mailer.
type Mailer interface {
	Send(ctx context.Context, msg Message) error
}

// Config is what the SMTP mailer needs; the server settings page edits it.
type Config struct {
	Host     string
	Port     int
	Username string // empty: no authentication
	Password string
	// FromAddress is a bare address; FromName is shown next to it.
	FromAddress string
	FromName    string
	TLS         string
	// ReplyTo is the Reply-To address of every message; empty sets none, as nobody reads a reply
	// to a notification.
	ReplyTo string
	// RootCAs replaces the system roots when verifying the server; tests use it.
	RootCAs *x509.CertPool
}

// SMTP is a Mailer that opens one connection per message.
type SMTP struct{ cfg Config }

func NewSMTP(cfg Config) *SMTP { return &SMTP{cfg: cfg} }

// ValidateAddress returns the bare address, or an error if s is not exactly one plain address
// (no display name, no angle brackets, no control characters).
func ValidateAddress(s string) (string, error) {
	s = strings.TrimSpace(s)
	parsed, err := netmail.ParseAddress(s)
	if err != nil || parsed.Address != s {
		return "", fmt.Errorf("%q is not a valid email address", s)
	}
	return s, nil
}

func (m *SMTP) Send(ctx context.Context, msg Message) error {
	to, err := ValidateAddress(msg.To)
	if err != nil {
		return err
	}
	from, err := ValidateAddress(m.cfg.FromAddress)
	if err != nil {
		return err
	}
	data, err := m.render(msg, from, to)
	if err != nil {
		return err
	}

	conn, err := m.dial(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	// A cancelled context stops a conversation that is in progress by closing its connection;
	// without this it would only have stopped the dialing.
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	deadline := time.Now().Add(sendTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	client, err := smtp.NewClient(conn, m.cfg.Host)
	if err != nil {
		return err
	}
	defer client.Close()

	if m.cfg.TLS == TLSStartTLS {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return errors.New("the server does not offer STARTTLS")
		}
		if err := client.StartTLS(m.tlsConfig()); err != nil {
			return err
		}
	}
	if m.cfg.Username != "" {
		// PlainAuth refuses to send the password over an unencrypted connection to anything
		// but localhost.
		if err := client.Auth(smtp.PlainAuth("", m.cfg.Username, m.cfg.Password, m.cfg.Host)); err != nil {
			return err
		}
	}
	if err := client.Mail(from); err != nil {
		return err
	}
	if err := client.Rcpt(to); err != nil {
		var reply *textproto.Error
		if errors.As(err, &reply) && reply.Code >= 500 {
			return &RecipientRefusedError{Err: reply}
		}
		return err
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(data); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return client.Quit()
}

func (m *SMTP) tlsConfig() *tls.Config {
	return &tls.Config{ServerName: m.cfg.Host, RootCAs: m.cfg.RootCAs, MinVersion: tls.VersionTLS12}
}

func (m *SMTP) dial(ctx context.Context) (net.Conn, error) {
	addr := net.JoinHostPort(m.cfg.Host, strconv.Itoa(m.cfg.Port))
	dialer := net.Dialer{Timeout: dialTimeout}
	if m.cfg.TLS == TLSImplicit {
		return (&tls.Dialer{NetDialer: &dialer, Config: m.tlsConfig()}).DialContext(ctx, "tcp", addr)
	}
	return dialer.DialContext(ctx, "tcp", addr)
}

// render builds the RFC 5322 message: the text alone, or text and HTML as multipart/alternative.
// With inline images the HTML and its images form one multipart/related alternative:
// alternative { text/plain, related { text/html, image/... } }.
// Every header value is encoded by the standard library or has CR and LF removed, so no input
// can add a header.
func (m *SMTP) render(msg Message, from, to string) ([]byte, error) {
	var content bytes.Buffer
	contentType := "text/plain; charset=utf-8"
	if msg.HTML == "" {
		writeQuotedPrintable(&content, msg.Text)
	} else {
		parts := multipart.NewWriter(&content)
		contentType = "multipart/alternative; boundary=" + parts.Boundary()
		if err := writeTextPart(parts, "text/plain", msg.Text); err != nil {
			return nil, err
		}
		if err := writeHTMLPart(parts, msg); err != nil {
			return nil, err
		}
		if err := parts.Close(); err != nil {
			return nil, err
		}
	}

	messageID, err := newMessageID(from)
	if err != nil {
		return nil, err
	}
	sender := netmail.Address{Name: stripLineBreaks(m.cfg.FromName), Address: from}
	headers := [][2]string{
		{"From", sender.String()},
		{"To", to},
		{"Subject", mime.QEncoding.Encode("utf-8", stripLineBreaks(msg.Subject))},
		{"Date", time.Now().Format(time.RFC1123Z)},
		{"Message-ID", messageID},
		{"MIME-Version", "1.0"},
		{"Content-Type", contentType},
	}
	if msg.HTML == "" {
		headers = append(headers, [2]string{"Content-Transfer-Encoding", "quoted-printable"})
	}
	if m.cfg.ReplyTo != "" {
		headers = append(headers, [2]string{"Reply-To", stripLineBreaks(m.cfg.ReplyTo)})
	}
	extra, err := extraHeaders(msg.Headers)
	if err != nil {
		return nil, err
	}
	headers = append(headers, extra...)
	var out bytes.Buffer
	for _, header := range headers {
		fmt.Fprintf(&out, "%s: %s\r\n", header[0], header[1])
	}
	out.WriteString("\r\n")
	out.Write(content.Bytes())
	return out.Bytes(), nil
}

// extraHeaders checks the headers of a message and returns them in name order.
func extraHeaders(headers map[string]string) ([][2]string, error) {
	names := make([]string, 0, len(headers))
	for name, value := range headers {
		if strings.ContainsAny(name, "\r\n") || strings.ContainsAny(value, "\r\n") {
			return nil, fmt.Errorf("header %q contains a line break", name)
		}
		if !allowedHeaders[textproto.CanonicalMIMEHeaderKey(name)] {
			return nil, fmt.Errorf("header %q is not allowed", name)
		}
		names = append(names, name)
	}
	slices.Sort(names)
	out := make([][2]string, 0, len(names))
	for _, name := range names {
		out = append(out, [2]string{textproto.CanonicalMIMEHeaderKey(name), headers[name]})
	}
	return out, nil
}

func writeTextPart(parts *multipart.Writer, mediaType, body string) error {
	part, err := parts.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {mediaType + "; charset=utf-8"},
		"Content-Transfer-Encoding": {"quoted-printable"},
	})
	if err != nil {
		return err
	}
	writeQuotedPrintable(part, body)
	return nil
}

// writeHTMLPart adds the HTML alternative to parts, as multipart/related with its images when
// the message has any.
func writeHTMLPart(parts *multipart.Writer, msg Message) error {
	if len(msg.InlineImages) == 0 {
		return writeTextPart(parts, "text/html", msg.HTML)
	}
	var body bytes.Buffer
	related := multipart.NewWriter(&body)
	if err := writeTextPart(related, "text/html", msg.HTML); err != nil {
		return err
	}
	for _, image := range msg.InlineImages {
		part, err := related.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {stripLineBreaks(image.MediaType)},
			"Content-Transfer-Encoding": {"base64"},
			"Content-Disposition":       {"inline"}, // no filename: some clients then list the part as an attachment
			"Content-Id":                {"<" + stripLineBreaks(image.ContentID) + ">"},
		})
		if err != nil {
			return err
		}
		writeBase64(part, image.Data)
	}
	if err := related.Close(); err != nil {
		return err
	}
	part, err := parts.CreatePart(textproto.MIMEHeader{
		"Content-Type": {"multipart/related; type=\"text/html\"; boundary=" + related.Boundary()},
	})
	if err != nil {
		return err
	}
	_, err = part.Write(body.Bytes())
	return err
}

// writeBase64 writes data as base64 in lines of 76 characters, ended by CRLF (RFC 2045).
func writeBase64(w io.Writer, data []byte) {
	encoded := base64.StdEncoding.EncodeToString(data)
	for len(encoded) > 0 {
		n := min(76, len(encoded))
		io.WriteString(w, encoded[:n]+"\r\n") //nolint:errcheck // the destination is a buffer
		encoded = encoded[n:]
	}
}

func writeQuotedPrintable(w io.Writer, text string) {
	encoder := quotedprintable.NewWriter(w)
	encoder.Write([]byte(text)) //nolint:errcheck // the destination is a buffer
	encoder.Close()
}

func stripLineBreaks(s string) string {
	return strings.NewReplacer("\r", "", "\n", "").Replace(s)
}

func newMessageID(from string) (string, error) {
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	_, domain, _ := strings.Cut(from, "@")
	return "<" + hex.EncodeToString(random) + "@" + domain + ">", nil
}
