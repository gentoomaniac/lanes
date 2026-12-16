package main

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// responseSize is what the handler writes: more than any socket buffer holds.
const responseSize = 256 << 20

// testStall is the stall bound of the test server. The slow reader takes bytes every 20 ms; the
// rest is room for scheduling gaps on a loaded CI runner under the race detector, where 300 ms
// was not enough.
const testStall = 1500 * time.Millisecond

const (
	readsNormally = iota
	readsNothing
	readsSlowly
)

// controlledReader is the client's TCP connection under TLS. While it reads nothing, its socket
// buffer fills up with the HTTP/2 flow-control windows (large on this client) still open, so the
// server stalls in its socket write, not on flow control.
type controlledReader struct {
	net.Conn
	mode   *atomic.Int32
	closed chan struct{}
	once   sync.Once
}

func (c *controlledReader) Read(p []byte) (int, error) {
	switch c.mode.Load() {
	case readsNothing:
		select {
		case <-c.closed:
			return 0, net.ErrClosed
		case <-time.After(10 * time.Millisecond):
			return c.Read(p)
		}
	case readsSlowly:
		time.Sleep(20 * time.Millisecond)
		p = p[:min(len(p), 16<<10)]
	}
	return c.Conn.Read(p)
}

func (c *controlledReader) Close() error {
	c.once.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

// stallBoundServer answers every request with responseSize bytes in 1 MB writes; the handler's outcome is
// sent to the channel. It returns a client whose reading the test controls.
func stallBoundServer(t *testing.T) (*http.Client, string, *atomic.Int32, chan error) {
	t.Helper()
	handlerEnded := make(chan error, 1)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		chunk := make([]byte, 1<<20)
		for range responseSize >> 20 {
			if _, err := w.Write(chunk); err != nil {
				handlerEnded <- err
				return
			}
		}
		handlerEnded <- nil
	}))
	server.EnableHTTP2 = true
	server.Listener = newStallBoundListener(server.Listener, testStall)
	server.StartTLS()
	t.Cleanup(server.Close)

	var mode atomic.Int32
	transport := &http.Transport{
		ForceAttemptHTTP2: true,
		HTTP2:             &http.HTTP2Config{MaxReceiveBufferPerStream: 256 << 20, MaxReceiveBufferPerConnection: 256 << 20},
		DialTLSContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			raw, err := (&net.Dialer{}).DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			conn := tls.Client(&controlledReader{Conn: raw, mode: &mode, closed: make(chan struct{})},
				&tls.Config{InsecureSkipVerify: true, NextProtos: []string{"h2"}}) //nolint:gosec // test server
			return conn, conn.HandshakeContext(ctx)
		},
	}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport}, server.URL, &mode, handlerEnded
}

func TestConnectionThatStopsReadingIsClosed(t *testing.T) {
	t.Parallel()
	client, url, mode, handlerEnded := stallBoundServer(t)
	response, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.ProtoMajor != 2 {
		t.Fatalf("want HTTP/2, got %s", response.Proto)
	}
	mode.Store(readsNothing)

	select {
	case err := <-handlerEnded:
		if err == nil {
			t.Error("the whole response was written to a client that reads nothing")
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the server kept writing to a connection that stopped reading")
	}
}

// A reader that is slow but keeps taking bytes is not stalled, however long the response takes
// compared to the stall time.
func TestSlowButProgressingReaderIsServed(t *testing.T) {
	t.Parallel()
	client, url, mode, handlerEnded := stallBoundServer(t)
	response, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	mode.Store(readsSlowly)

	// Reading slowly for several stall times: the server must still be writing.
	select {
	case err := <-handlerEnded:
		t.Fatalf("the handler ended while the client was reading: %v", err)
	case <-time.After(3 * testStall):
	}
	mode.Store(readsNormally)
	received := make(chan int64, 1)
	go func() {
		n, err := io.Copy(io.Discard, response.Body)
		if err != nil {
			t.Errorf("reading the response: %v", err)
		}
		received <- n
	}()
	select {
	case err := <-handlerEnded:
		if err != nil {
			t.Errorf("a progressing reader was cut off: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the handler never finished")
	}
	if n := <-received; n != responseSize {
		t.Errorf("the client received %d bytes, want %d", n, responseSize)
	}
}

// recordingConn is a connection whose Write blocks until released and which remembers the write
// deadline that is installed on it.
type recordingConn struct {
	net.Conn
	writing, release chan struct{}

	mu       sync.Mutex
	deadline time.Time
}

func (c *recordingConn) Write(p []byte) (int, error) {
	c.writing <- struct{}{}
	<-c.release
	return len(p), nil
}

func (c *recordingConn) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deadline = t
	return nil
}

func (c *recordingConn) SetReadDeadline(time.Time) error { return nil }

func (c *recordingConn) installed() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.deadline
}

// TestCallerDeadlinesNeverLoosenTheStallBound sets deadlines while a Write is blocked: the one
// installed on the connection is always the earlier of the caller's and the stall deadline.
func TestCallerDeadlinesNeverLoosenTheStallBound(t *testing.T) {
	t.Parallel()
	stall := time.Hour
	raw := &recordingConn{writing: make(chan struct{}), release: make(chan struct{})}
	conn := &stallBoundConn{Conn: raw, stall: stall}
	done := make(chan error)
	go func() { _, err := conn.Write([]byte("x")); done <- err }()
	<-raw.writing

	for name, set := range map[string]func(time.Time) error{"SetWriteDeadline": conn.SetWriteDeadline, "SetDeadline": conn.SetDeadline} {
		if err := set(time.Time{}); err != nil {
			t.Fatal(err)
		}
		if got := raw.installed(); got.IsZero() || time.Until(got) > stall {
			t.Errorf("%s(zero) during a write: installed %v, want the stall deadline", name, got)
		}
		if err := set(time.Now().Add(100 * stall)); err != nil {
			t.Fatal(err)
		}
		if got := raw.installed(); time.Until(got) > stall {
			t.Errorf("%s(later) during a write: installed %v, want the stall deadline", name, got)
		}
		earlier := time.Now().Add(time.Minute)
		if err := set(earlier); err != nil {
			t.Fatal(err)
		}
		if got := raw.installed(); !got.Equal(earlier) {
			t.Errorf("%s(earlier) during a write: installed %v, want the caller's %v", name, got, earlier)
		}
	}

	later := time.Now().Add(100 * stall)
	if err := conn.SetWriteDeadline(later); err != nil {
		t.Fatal(err)
	}
	raw.release <- struct{}{}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := raw.installed(); !got.Equal(later) {
		t.Errorf("after the write: installed %v, want the caller's %v", got, later)
	}
}
