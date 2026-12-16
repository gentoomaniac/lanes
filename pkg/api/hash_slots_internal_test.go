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

// blockedWriter is a client that never reads: its writes do not return until released.
type blockedWriter struct {
	header  http.Header
	release chan struct{}
	writing chan struct{}
}

func (b *blockedWriter) Header() http.Header { return b.header }
func (b *blockedWriter) WriteHeader(int)     {}
func (b *blockedWriter) Write(p []byte) (int, error) {
	close(b.writing)
	<-b.release
	return len(p), nil
}

func TestAnonymousBoardSlotIsFreeWhileTheAnswerIsSent(t *testing.T) {
	t.Parallel()
	s := &Server{anonymousBoardReads: make(chan struct{}, 1), anonymousBoardReadWait: 20 * time.Millisecond}
	gated := s.gateAnonymousBoardRead(func(w http.ResponseWriter, _ *http.Request, _ *user) error {
		writeJSON(w, http.StatusOK, "view")
		return nil
	})
	slow := &blockedWriter{header: http.Header{}, release: make(chan struct{}), writing: make(chan struct{})}
	done := make(chan error)
	go func() { done <- gated(slow, httptest.NewRequest("GET", "/api/boards/x", nil), nil) }()
	<-slow.writing

	release, err := acquireSlot(t.Context(), s.anonymousBoardReads, time.Second)
	if err != nil {
		t.Fatalf("the slot is held while the answer is sent: %v", err)
	}
	release()
	close(slow.release)
	if err := <-done; err != nil {
		t.Error(err)
	}
}
