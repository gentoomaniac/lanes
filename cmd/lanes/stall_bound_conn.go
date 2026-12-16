package main

import (
	"errors"
	"net"
	"os"
	"sync"
	"time"
)

// writeStallTimeout is how long a connection may accept no byte at all while a response is
// written to it. A response write has no general deadline (events and uploads need long ones),
// and a client that stops reading its socket would otherwise hold its handler, the buffered
// response and, for the anonymous board view, its slot for ever. On HTTP/2 the per-response
// write deadline cannot help: it is delivered as a stream reset, which such a client keeps from
// being written.
const writeStallTimeout = 30 * time.Second

// newStallBoundListener wraps the connections of a TCP listener in stallBoundConns. It goes
// beneath TLS: a timed-out tls.Conn write fails for good, even when the kernel made progress.
func newStallBoundListener(l net.Listener, stall time.Duration) net.Listener {
	return stallBoundListener{Listener: l, stall: stall}
}

type stallBoundListener struct {
	net.Listener
	stall time.Duration
}

func (l stallBoundListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &stallBoundConn{Conn: conn, stall: l.stall}, nil
}

// stallBoundConn fails a Write that gets no byte accepted for the stall time; any progress
// restarts the clock, so a slow reader that keeps reading is served for as long as it likes.
// The write deadline the server sets itself is kept: the earlier of the two applies.
type stallBoundConn struct {
	net.Conn
	stall time.Duration

	// writing serializes Writes, which hold it across blocking I/O. mu only guards the two
	// deadlines and their installation on the connection, and is never held while blocked.
	writing sync.Mutex
	mu      sync.Mutex
	caller  time.Time // the write deadline the server set, zero for none
	stalled time.Time // the deadline of the running Write, zero while none runs
}

// install puts the earlier of the two deadlines on the connection; mu is held.
func (c *stallBoundConn) install() error {
	deadline := c.caller
	if !c.stalled.IsZero() && (deadline.IsZero() || c.stalled.Before(deadline)) {
		deadline = c.stalled
	}
	return c.Conn.SetWriteDeadline(deadline)
}

func (c *stallBoundConn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.Conn.SetReadDeadline(t); err != nil {
		return err
	}
	c.caller = t
	return c.install()
}

func (c *stallBoundConn) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.caller = t
	return c.install()
}

func (c *stallBoundConn) Write(p []byte) (int, error) {
	c.writing.Lock()
	defer c.writing.Unlock()
	defer func() {
		c.mu.Lock()
		c.stalled = time.Time{}
		_ = c.install()
		c.mu.Unlock()
	}()
	written := 0
	for {
		c.mu.Lock()
		c.stalled = time.Now().Add(c.stall)
		err := c.install()
		c.mu.Unlock()
		if err != nil {
			return written, err
		}
		n, err := c.Conn.Write(p[written:])
		written += n
		if err == nil || !errors.Is(err, os.ErrDeadlineExceeded) || n == 0 {
			return written, err
		}
		// The deadline hit after some bytes went out: that is progress, unless it was the
		// caller's own deadline that passed.
		c.mu.Lock()
		callerPassed := !c.caller.IsZero() && !time.Now().Before(c.caller)
		c.mu.Unlock()
		if callerPassed {
			return written, err
		}
	}
}
