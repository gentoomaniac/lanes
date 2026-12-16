package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestHashSlotsRunOutQuickly(t *testing.T) {
	t.Parallel()
	s := &Server{hashSlots: make(chan struct{}, 1), hashSlotWait: 20 * time.Millisecond}
	release, err := s.acquireHashSlot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := s.hashPassword(t.Context(), "a password"); !errors.Is(err, errBusy) {
		t.Errorf("error %v, want busy", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("took %v", elapsed)
	}
	release()
	// A freed slot is taken again at once; no hash has to run for that.
	release, err = s.acquireHashSlot(t.Context())
	if err != nil {
		t.Errorf("after release: %v", err)
	}
	release()
}

func TestAnonymousBoardReadsAreGatedButMembersAreNot(t *testing.T) {
	t.Parallel()
	s := &Server{anonymousBoardReads: make(chan struct{}, 1), anonymousBoardReadWait: 20 * time.Millisecond}
	inHandler, finish := make(chan struct{}), make(chan struct{})
	gated := s.gateAnonymousBoardRead(func(w http.ResponseWriter, _ *http.Request, _ *user) error {
		inHandler <- struct{}{}
		<-finish
		writeJSON(w, http.StatusOK, "view")
		return nil
	})
	req := httptest.NewRequest("GET", "/api/boards/x", nil)
	done := make(chan error)
	go func() { done <- gated(httptest.NewRecorder(), req, nil) }()
	<-inHandler

	if err := gated(httptest.NewRecorder(), req, nil); !errors.Is(err, errBusy) {
		t.Errorf("second visitor: %v, want busy", err)
	}
	go func() { done <- gated(httptest.NewRecorder(), req, &user{}) }()
	<-inHandler // a logged-in reader runs although the slot is taken
	close(finish)
	for range 2 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
}

// stalledReaderWriter is a client that never reads: a write does not return until the write deadline
// set before it has passed.
type stalledReaderWriter struct {
	header   http.Header
	deadline time.Time
	writing  chan struct{}
	// deadlineAfterSend is the deadline as the connection is left in.
	deadlineAfterSend time.Time
}

func (b *stalledReaderWriter) Header() http.Header { return b.header }
func (b *stalledReaderWriter) WriteHeader(int)     {}
func (b *stalledReaderWriter) SetWriteDeadline(t time.Time) error {
	if b.deadline.IsZero() {
		b.deadline = t
	}
	b.deadlineAfterSend = t
	return nil
}

func (b *stalledReaderWriter) Write(p []byte) (int, error) {
	close(b.writing)
	time.Sleep(time.Until(b.deadline))
	return 0, errors.New("write deadline exceeded")
}

func TestAnonymousBoardSlotIsHeldWhileSendingAndFreedByTheDeadline(t *testing.T) {
	t.Parallel()
	s := &Server{
		anonymousBoardReads: make(chan struct{}, 1), anonymousBoardReadWait: 20 * time.Millisecond,
		anonymousBoardSendTimeout: 300 * time.Millisecond,
	}
	gated := s.gateAnonymousBoardRead(func(w http.ResponseWriter, _ *http.Request, _ *user) error {
		writeJSON(w, http.StatusOK, "view")
		return nil
	})
	req := httptest.NewRequest("GET", "/api/boards/x", nil)
	stalled := &stalledReaderWriter{header: http.Header{}, writing: make(chan struct{})}
	done := make(chan error)
	go func() { done <- gated(stalled, req, nil) }()
	<-stalled.writing

	if err := gated(httptest.NewRecorder(), req, nil); !errors.Is(err, errBusy) {
		t.Errorf("second visitor while the first is sending: %v, want busy", err)
	}
	if err := <-done; err != nil {
		t.Error(err)
	}
	if !stalled.deadlineAfterSend.IsZero() {
		t.Errorf("the write deadline stays on the connection: %v", stalled.deadlineAfterSend)
	}
	release, err := acquireSlot(t.Context(), s.anonymousBoardReads, time.Second)
	if err != nil {
		t.Fatalf("the slot is still held after the deadline: %v", err)
	}
	release()
}

// closableConn stands for the client connection: closing it ends the writes that wait on it.
type closableConn struct {
	closed chan struct{}
	once   *sync.Once
}

func newClosableConn() closableConn {
	return closableConn{closed: make(chan struct{}), once: &sync.Once{}}
}

func (c closableConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

// progressingWriter is a client that keeps accepting bytes slowly, so no write deadline fires,
// until its connection is closed.
type progressingWriter struct {
	header  http.Header
	conn    closableConn
	writing chan struct{}
}

func (w *progressingWriter) Header() http.Header { return w.header }
func (w *progressingWriter) WriteHeader(int)     {}
func (w *progressingWriter) Write([]byte) (int, error) {
	close(w.writing)
	<-w.conn.closed
	return 0, errors.New("connection closed")
}

func TestAnonymousBoardSendEndsWithItsConnectionAtTheBound(t *testing.T) {
	t.Parallel()
	s := &Server{
		anonymousBoardReads: make(chan struct{}, 1), anonymousBoardReadWait: 20 * time.Millisecond,
		anonymousBoardSendTimeout: 200 * time.Millisecond,
	}
	gated := s.gateAnonymousBoardRead(func(w http.ResponseWriter, _ *http.Request, _ *user) error {
		writeJSON(w, http.StatusOK, "view")
		return nil
	})
	conn := newClosableConn()
	req := httptest.NewRequest("GET", "/api/boards/x", nil)
	req = req.WithContext(WithConnection(req.Context(), conn))
	slow := &progressingWriter{header: http.Header{}, conn: conn, writing: make(chan struct{})}
	done := make(chan error)
	go func() { done <- gated(slow, req, nil) }()
	<-slow.writing

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the send was not ended at the bound")
	}
	release, err := acquireSlot(t.Context(), s.anonymousBoardReads, time.Second)
	if err != nil {
		t.Fatalf("the slot is still held: %v", err)
	}
	release()
}

func TestAnonymousBoardConnectionIsKeptWhenTheSendFinishes(t *testing.T) {
	t.Parallel()
	s := &Server{
		anonymousBoardReads: make(chan struct{}, 1), anonymousBoardReadWait: 20 * time.Millisecond,
		anonymousBoardSendTimeout: 50 * time.Millisecond,
	}
	gated := s.gateAnonymousBoardRead(func(w http.ResponseWriter, _ *http.Request, _ *user) error {
		writeJSON(w, http.StatusOK, "view")
		return nil
	})
	conn := newClosableConn()
	req := httptest.NewRequest("GET", "/api/boards/x", nil)
	req = req.WithContext(WithConnection(req.Context(), conn))
	if err := gated(httptest.NewRecorder(), req, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-conn.closed:
		t.Error("the connection was closed after the send had finished")
	case <-time.After(300 * time.Millisecond):
	}
}

// slotCheckingConn notes whether the slot was still held when the connection was closed.
type slotCheckingConn struct {
	slots       chan struct{}
	slotHeld    bool
	closedAtAll bool
}

func (c *slotCheckingConn) Close() error {
	c.closedAtAll = true
	c.slotHeld = len(c.slots) == 1
	return nil
}

// failingWriter errors, or accepts only part of the answer, like an HTTP/2 stream that was reset
// while its data frame is still queued.
type failingWriter struct {
	header http.Header
	short  bool
}

func (w *failingWriter) Header() http.Header { return w.header }
func (w *failingWriter) WriteHeader(int)     {}
func (w *failingWriter) Write(p []byte) (int, error) {
	if w.short {
		return len(p) / 2, nil
	}
	return 0, errors.New("stream reset")
}

func TestAnonymousBoardFailedSendClosesTheConnectionBeforeFreeingTheSlot(t *testing.T) {
	t.Parallel()
	for name, w := range map[string]*failingWriter{
		"error": {header: http.Header{}}, "short write": {header: http.Header{}, short: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := &Server{
				anonymousBoardReads: make(chan struct{}, 1), anonymousBoardReadWait: 20 * time.Millisecond,
				anonymousBoardSendTimeout: time.Hour,
			}
			gated := s.gateAnonymousBoardRead(func(w http.ResponseWriter, _ *http.Request, _ *user) error {
				writeJSON(w, http.StatusOK, "view")
				return nil
			})
			conn := &slotCheckingConn{slots: s.anonymousBoardReads}
			req := httptest.NewRequest("GET", "/api/boards/x", nil)
			req = req.WithContext(WithConnection(req.Context(), conn))
			if err := gated(w, req, nil); err != nil {
				t.Fatal(err)
			}
			if !conn.closedAtAll {
				t.Fatal("the connection of a failed send stays open")
			}
			if !conn.slotHeld {
				t.Error("the slot was freed before the connection was closed")
			}
		})
	}
}
