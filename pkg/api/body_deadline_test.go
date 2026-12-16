package api_test

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/config"
)

// slowLogin opens a connection, sends the headers of a login whose body is promised but only
// started, and returns it.
func slowLogin(t *testing.T, e *env) net.Conn {
	t.Helper()
	address, err := url.Parse(e.url)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("tcp", address.Host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	fmt.Fprintf(conn, "POST /api/auth/login HTTP/1.1\r\nHost: lanes\r\nX-Requested-With: lanes\r\n"+
		"Content-Type: application/json\r\nContent-Length: 100\r\n\r\n{\"email\": \"slow@exam")
	return conn
}

func TestSlowRequestBodiesAreCutOffAndLoginCountsBeforeReadingThem(t *testing.T) {
	t.Parallel()
	lim := api.DefaultLimits()
	lim.BodyReadTimeout = 300 * time.Millisecond
	lim.LoginFailuresPerAddress = 1
	e := newEnv(t, withConfig(config.Config{RegistrationMode: config.RegistrationOpen, MaxUploadMB: 1}), withLimits(lim))
	slow := slowLogin(t, e)

	// The unfinished login has used the address's only attempt already, so another login from
	// the same address is throttled without waiting for the slow body.
	settle(t, "the server counts the unfinished login") // nothing marks the moment it has
	if status, _ := e.newClient().send("POST", "/api/auth/login", obj{"email": "a@example.com", "password": "x"}, true, nil); status != http.StatusTooManyRequests {
		t.Fatalf("a login while another one is still sending its body: %d", status)
	}

	// The slow body is given up on at the deadline and answered with 400.
	slow.SetReadDeadline(time.Now().Add(5 * time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(slow), nil)
	if err != nil {
		t.Fatalf("no answer to the slow login: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("slow login: %d", resp.StatusCode)
	}
}
