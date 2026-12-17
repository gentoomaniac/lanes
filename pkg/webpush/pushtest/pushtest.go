// Package pushtest is a fake push service for tests: an HTTPS server that checks what a real push
// service would, decrypts the messages with the key of a test subscription and records them.
package pushtest

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/asn1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/webpush"
)

var base64URL = base64.RawURLEncoding

// Receiver is the browser's side of a subscription: it holds the keys the sender encrypts for.
type Receiver struct {
	Subscription webpush.Subscription
	key          *ecdh.PrivateKey
}

// Message is one request the server accepted, with the payload decrypted.
type Message struct {
	Path    string
	Header  http.Header
	Payload []byte
}

// Reply is what the server answers to one request.
type Reply struct {
	Status     int
	RetryAfter time.Duration
	// Location makes a redirect of the status.
	Location string
}

// Server is the fake push service.
type Server struct {
	// URL is the origin of the service, which is also the audience of the VAPID tokens.
	URL string
	// Client trusts the server's certificate and connects to it only.
	Client *http.Client

	httpServer *httptest.Server
	mu         sync.Mutex
	receivers  map[string]*Receiver // by path
	replies    []Reply
	messages   []Message
	badRequest []string
}

// New starts the server; it stops when the test ends. Its requests answer 201 unless a script
// says otherwise.
func New(t testing.TB) *Server {
	t.Helper()
	s := &Server{receivers: map[string]*Receiver{}}
	s.httpServer = httptest.NewTLSServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.httpServer.Close)
	s.URL = s.httpServer.URL
	s.Client = s.httpServer.Client()
	return s
}

// Subscribe makes a subscription whose endpoint is on this server.
func (s *Server) Subscribe() *Receiver {
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	auth := make([]byte, 16)
	if _, err := rand.Read(auth); err != nil {
		panic(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path := fmt.Sprintf("/push/%d", len(s.receivers)+1)
	receiver := &Receiver{
		Subscription: webpush.Subscription{Endpoint: s.URL + path, P256dh: key.PublicKey().Bytes(), Auth: auth},
		key:          key,
	}
	s.receivers[path] = receiver
	return receiver
}

// Script sets the answers to the next requests, one each; after them the server answers 201 again.
func (s *Server) Script(replies ...Reply) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.replies = replies
}

// Messages are the requests accepted so far, whatever they were answered with.
func (s *Server) Messages() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Message(nil), s.messages...)
}

// Problems lists what a real push service would have refused in the requests so far: a missing
// or wrong header, a VAPID token that does not verify, a body that does not decrypt.
func (s *Server) Problems() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.badRequest...)
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 8192))
	s.mu.Lock()
	defer s.mu.Unlock()

	receiver := s.receivers[r.URL.Path]
	if receiver == nil {
		http.NotFound(w, r)
		return
	}
	payload, err := s.check(r, body, receiver)
	if err != nil {
		s.badRequest = append(s.badRequest, r.URL.Path+": "+err.Error())
	}
	s.messages = append(s.messages, Message{Path: r.URL.Path, Header: r.Header.Clone(), Payload: payload})

	reply := Reply{Status: http.StatusCreated}
	if len(s.replies) > 0 {
		reply, s.replies = s.replies[0], s.replies[1:]
	}
	if reply.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(reply.RetryAfter/time.Second)))
	}
	if reply.Location != "" {
		w.Header().Set("Location", reply.Location)
	}
	w.WriteHeader(reply.Status)
}

func (s *Server) check(r *http.Request, body []byte, receiver *Receiver) ([]byte, error) {
	if r.Method != http.MethodPost {
		return nil, fmt.Errorf("method %s", r.Method)
	}
	if got := r.Header.Get("Content-Encoding"); got != "aes128gcm" {
		return nil, fmt.Errorf("Content-Encoding %q", got)
	}
	if _, err := strconv.Atoi(r.Header.Get("TTL")); err != nil {
		return nil, fmt.Errorf("TTL %q", r.Header.Get("TTL"))
	}
	switch r.Header.Get("Urgency") {
	case "very-low", "low", "normal", "high":
	default:
		return nil, fmt.Errorf("Urgency %q", r.Header.Get("Urgency"))
	}
	if len(r.Header.Values("Cookie")) > 0 {
		return nil, errors.New("a cookie was sent")
	}
	if err := verifyVAPID(r.Header.Get("Authorization"), s.URL); err != nil {
		return nil, err
	}
	return receiver.Decrypt(body)
}

// verifyVAPID checks the header of RFC 8292 against the audience it must be for.
func verifyVAPID(header, audience string) error {
	rest, ok := strings.CutPrefix(header, "vapid ")
	if !ok {
		return fmt.Errorf("Authorization %q is not a vapid header", header)
	}
	fields := map[string]string{}
	for _, field := range strings.Split(rest, ",") {
		name, value, _ := strings.Cut(strings.TrimSpace(field), "=")
		fields[name] = value
	}
	publicBytes, err := base64URL.DecodeString(fields["k"])
	if err != nil {
		return fmt.Errorf("the vapid key: %w", err)
	}
	public, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), publicBytes)
	if err != nil {
		return fmt.Errorf("the vapid key: %w", err)
	}

	parts := strings.Split(fields["t"], ".")
	if len(parts) != 3 {
		return errors.New("the vapid token is not a JWT")
	}
	signingInput, signature := parts[0]+"."+parts[1], parts[2]
	raw, err := base64URL.DecodeString(signature)
	if err != nil || len(raw) != 64 {
		return errors.New("the vapid signature is not r||s")
	}
	der, err := asn1.Marshal(struct{ R, S *big.Int }{new(big.Int).SetBytes(raw[:32]), new(big.Int).SetBytes(raw[32:])})
	if err != nil {
		return err
	}
	digest := sha256.Sum256([]byte(signingInput))
	if !ecdsa.VerifyASN1(public, digest[:], der) {
		return errors.New("the vapid signature does not verify")
	}
	claimsJSON, err := base64URL.DecodeString(parts[1])
	if err != nil {
		return err
	}
	var claims struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub"`
	}
	if err := json.Unmarshal(claimsJSON, &claims); err != nil {
		return err
	}
	switch {
	case claims.Aud != audience:
		return fmt.Errorf("the vapid audience is %q, want %q", claims.Aud, audience)
	case time.Until(time.Unix(claims.Exp, 0)) > 24*time.Hour:
		return errors.New("the vapid token lives longer than 24 hours")
	case !strings.HasPrefix(claims.Sub, "mailto:") && !strings.HasPrefix(claims.Sub, "https://"):
		return fmt.Errorf("the vapid subject %q", claims.Sub)
	}
	return nil
}

// TrustedClient returns a client for tests that trusts the server's certificate and so reaches it.
func (s *Server) TrustedClient() *http.Client {
	pool := x509.NewCertPool()
	pool.AddCert(s.httpServer.Certificate())
	return &http.Client{
		Timeout:       5 * time.Second,
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Decrypt reads a request body the way a browser does (RFC 8291 section 3.4).
func (r *Receiver) Decrypt(body []byte) ([]byte, error) {
	const minimum = 16 + 4 + 1
	if len(body) < minimum {
		return nil, errors.New("the body is shorter than the header")
	}
	salt := body[:16]
	recordSize := binary.BigEndian.Uint32(body[16:20])
	keyIDLength := int(body[20])
	if len(body) < minimum+keyIDLength {
		return nil, errors.New("the body is shorter than the header")
	}
	senderPublic := body[minimum : minimum+keyIDLength]
	ciphertext := body[minimum+keyIDLength:]
	if int(recordSize) < len(ciphertext) {
		return nil, fmt.Errorf("the record is %d bytes, the header says %d", len(ciphertext), recordSize)
	}
	senderKey, err := ecdh.P256().NewPublicKey(senderPublic)
	if err != nil {
		return nil, err
	}
	shared, err := r.key.ECDH(senderKey)
	if err != nil {
		return nil, err
	}
	keyInfo := append([]byte("WebPush: info\x00"), r.key.PublicKey().Bytes()...)
	keyInfo = append(keyInfo, senderPublic...)
	prkKey, _ := hkdf.Extract(sha256.New, shared, r.Subscription.Auth)
	ikm, _ := hkdf.Expand(sha256.New, prkKey, string(keyInfo), 32)
	prk, _ := hkdf.Extract(sha256.New, ikm, salt)
	contentKey, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	block, err := aes.NewCipher(contentKey)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	record, err := aead.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return nil, err
	}
	end := bytes.LastIndexByte(record, 0x02)
	if end < 0 || len(bytes.TrimRight(record[end+1:], "\x00")) > 0 {
		return nil, errors.New("the record has no delimiter")
	}
	return record[:end], nil
}
