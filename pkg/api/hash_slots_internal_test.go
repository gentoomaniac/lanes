package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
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
