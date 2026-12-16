package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"net/http"
	"net/http/cookiejar"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/config"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
	"github.com/gentoomaniac/lanes/pkg/storage"
	"github.com/gentoomaniac/lanes/pkg/tlscert"
)

// TestServeSelfSignedTLS runs the real server with --tls-self-signed: it must answer HTTPS over
// HTTP/2, set the session cookie Secure and carry the event stream, which stays open next to
// other requests on the one connection.
func TestServeSelfSignedTLS(t *testing.T) {
	pool := dbtest.New(t)
	store, err := storage.NewFilesystem(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	// serve reads the global settings; this test is not parallel, so it may replace them.
	saved := args.Config
	t.Cleanup(func() { args.Config = saved })
	args.Config = config.Config{
		RegistrationMode: config.RegistrationOpen,
		MaxUploadMB:      1,
		ListenAddr:       "127.0.0.1:0",
		AttachmentsDir:   t.TempDir(),
		TLSSelfSigned:    true,
	}
	listener, err := listen(args.Config, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	stopped, stop := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- serve(stopped, pool, store, listener) }()
	t.Cleanup(func() {
		stop()
		if err := <-served; err != nil {
			t.Errorf("serve: %v", err)
		}
	})

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // self-signed on purpose
		ForceAttemptHTTP2: true,
	}
	browser := &http.Client{Jar: jar, Transport: transport}
	base := "https://" + listener.Addr().String()

	registration, err := http.NewRequest("POST", base+"/api/auth/register",
		strings.NewReader(`{"email":"a@example.com","name":"a","password":"password-a-long"}`))
	if err != nil {
		t.Fatal(err)
	}
	registration.Header.Set("Content-Type", "application/json")
	registration.Header.Set("X-Requested-With", "lanes")
	register, err := browser.Do(registration)
	if err != nil {
		t.Fatal(err)
	}
	register.Body.Close()
	if register.StatusCode != http.StatusCreated {
		t.Fatalf("register: %s", register.Status)
	}
	if register.ProtoMajor != 2 || register.TLS == nil || register.TLS.NegotiatedProtocol != "h2" {
		t.Errorf("want HTTP/2 over TLS, got %s (%+v)", register.Proto, register.TLS)
	}
	cookies := register.Cookies()
	if len(cookies) != 1 || !cookies[0].Secure {
		t.Errorf("the session cookie must be Secure: %v", cookies)
	}

	stream, err := browser.Get(base + "/api/me/events")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	if stream.ProtoMajor != 2 {
		t.Errorf("event stream over %s, want HTTP/2", stream.Proto)
	}
	lines := bufio.NewScanner(stream.Body)
	for lines.Scan() && !strings.Contains(lines.Text(), "connected") {
	}
	if !strings.Contains(lines.Text(), "connected") {
		t.Fatalf("no connected frame on the stream: %v", lines.Err())
	}

	// The stream keeps its HTTP/2 stream open; another request still gets through.
	me, err := browser.Get(base + "/api/me")
	if err != nil {
		t.Fatal(err)
	}
	me.Body.Close()
	if me.StatusCode != http.StatusOK {
		t.Errorf("GET /api/me while streaming: %s", me.Status)
	}
}

// TestServerTLSConfigFromFiles covers --tls-cert and --tls-key with a pair made by the
// self-signed store, which is a valid PEM pair like any other.
func TestServerTLSConfigFromFiles(t *testing.T) {
	dir := t.TempDir()
	if _, err := tlscert.Load(dir, []string{"localhost"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{TLSCert: filepath.Join(dir, "self-signed.crt"), TLSKey: filepath.Join(dir, "self-signed.key")}
	tlsConfig, err := serverTLSConfig(cfg, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(tlsConfig.Certificates) != 1 || tlsConfig.NextProtos[0] != "h2" {
		t.Errorf("unexpected TLS config: %+v", tlsConfig)
	}
	cfg.TLSKey = filepath.Join(dir, "missing.key")
	if _, err := serverTLSConfig(cfg, time.Now()); err == nil {
		t.Error("a missing key file was accepted")
	}
}
