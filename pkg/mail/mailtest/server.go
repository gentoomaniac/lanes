// Package mailtest is an in-process SMTP server for tests: it accepts every message and records it.
package mailtest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"fmt"
	"io"
	"math/big"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	netmail "net/mail"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/mail"
)

// Received is one accepted message.
type Received struct {
	From, To string
	// Data is the message as sent: headers, blank line, body.
	Data string
	// Username and Password are those of the AUTH PLAIN login, empty without one.
	Username, Password string
}

// Text returns the decoded plain text body of the message.
func (r Received) Text(t *testing.T) string {
	t.Helper()
	parsed, err := netmail.ReadMessage(strings.NewReader(r.Data))
	if err != nil {
		t.Fatal(err)
	}
	mediaType, params, err := mime.ParseMediaType(parsed.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	// The multipart reader decodes quoted-printable parts itself; a plain message needs it done.
	body := io.Reader(quotedprintable.NewReader(parsed.Body))
	if strings.HasPrefix(mediaType, "multipart/") {
		part, err := multipart.NewReader(parsed.Body, params["boundary"]).NextPart() // the text comes first
		if err != nil {
			t.Fatal(err)
		}
		body = part
	}
	decoded, err := io.ReadAll(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(decoded)
}

// Server listens on a random localhost port until the test ends.
type Server struct {
	Host     string
	Port     int
	RootCAs  *x509.CertPool
	tlsMode  string
	tlsCfg   *tls.Config
	listener net.Listener

	mu       sync.Mutex
	messages []Received
	// recipientReply, when set, is the whole reply to RCPT TO, such as "550 no such user".
	recipientReply string
	// onRecipient runs at every RCPT TO, before the reply.
	onRecipient func()
}

// New starts a server whose connection security is one of the mail.TLS* modes.
func New(t *testing.T, tlsMode string) *Server {
	t.Helper()
	cert, pool := selfSignedCert(t)
	s := &Server{Host: "localhost", RootCAs: pool, tlsMode: tlsMode, tlsCfg: &tls.Config{Certificates: []tls.Certificate{cert}}}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.listener = listener
	s.Port = listener.Addr().(*net.TCPAddr).Port
	t.Cleanup(func() { listener.Close() })
	go s.accept()
	return s
}

// Messages returns the messages accepted so far.
func (s *Server) Messages() []Received {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Received(nil), s.messages...)
}

// RefuseRecipients makes the server answer every RCPT TO with reply (a status code and text,
// "550 no such user" or "451 try later"); an empty reply accepts again.
func (s *Server) RefuseRecipients(reply string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recipientReply = reply
}

// OnRecipient makes the server call fn at every RCPT TO, before it answers, so that a test can
// change the world while a mail is on its way. fn runs on the server's goroutine: it must not
// stop the test.
func (s *Server) OnRecipient(fn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onRecipient = fn
}

// WaitForMessages blocks until n messages arrived (for mail the server sends in the background).
func (s *Server) WaitForMessages(t *testing.T, n int) []Received {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if got := s.Messages(); len(got) >= n {
			return got
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("got %d messages, want %d", len(s.Messages()), n)
	return nil
}

func (s *Server) accept() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		go s.serve(conn)
	}
}

func (s *Server) serve(conn net.Conn) {
	defer conn.Close()
	if s.tlsMode == mail.TLSImplicit {
		conn = tls.Server(conn, s.tlsCfg)
	}
	text := textproto.NewConn(conn)
	reply := func(format string, args ...any) {
		text.W.WriteString(fmt.Sprintf(format, args...) + "\r\n")
		text.W.Flush()
	}
	reply("220 mailtest ready")

	var current Received
	var username, password string
	for {
		line, err := text.ReadLine()
		if err != nil {
			return
		}
		command, argument, _ := strings.Cut(line, " ")
		switch strings.ToUpper(command) {
		case "EHLO":
			reply("250-mailtest")
			if s.tlsMode == mail.TLSStartTLS {
				if _, isTLS := conn.(*tls.Conn); !isTLS {
					reply("250-STARTTLS")
				}
			}
			reply("250 AUTH PLAIN")
		case "STARTTLS":
			reply("220 go ahead")
			conn = tls.Server(conn, s.tlsCfg)
			text = textproto.NewConn(conn)
		case "AUTH":
			encoded := strings.TrimPrefix(strings.TrimSpace(argument), "PLAIN ")
			raw, _ := base64.StdEncoding.DecodeString(encoded)
			fields := strings.Split(string(raw), "\x00")
			if len(fields) == 3 {
				username, password = fields[1], fields[2]
			}
			reply("235 ok")
		case "MAIL":
			current = Received{From: addressIn(argument), Username: username, Password: password}
			reply("250 ok")
		case "RCPT":
			current.To = addressIn(argument)
			s.mu.Lock()
			refusal, hook := s.recipientReply, s.onRecipient
			s.mu.Unlock()
			if hook != nil {
				hook()
			}
			if refusal != "" {
				reply("%s", refusal)
				continue
			}
			reply("250 ok")
		case "DATA":
			reply("354 end with <CRLF>.<CRLF>")
			data, err := text.ReadDotBytes()
			if err != nil {
				return
			}
			current.Data = string(data)
			s.mu.Lock()
			s.messages = append(s.messages, current)
			s.mu.Unlock()
			reply("250 queued")
		case "QUIT":
			reply("221 bye")
			return
		default:
			reply("250 ok")
		}
	}
}

// addressIn extracts the address of "FROM:<a@b>".
func addressIn(argument string) string {
	_, rest, _ := strings.Cut(argument, "<")
	address, _, _ := strings.Cut(rest, ">")
	return address
}

// Config returns the mailer settings that reach this server.
func (s *Server) Config() mail.Config {
	return mail.Config{Host: s.Host, Port: s.Port, FromAddress: "lanes@example.com", FromName: "Lanes", TLS: s.tlsMode, RootCAs: s.RootCAs}
}

func selfSignedCert(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "localhost"},
		DNSNames:              []string{"localhost"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(parsed)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}
