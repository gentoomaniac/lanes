package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestHubCapsStreamsPerOwnerAndInTotal(t *testing.T) {
	h := newHub()
	for range maxStreamsPerUser {
		if _, err := h.subscribe("ada", "", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.subscribe("ada", "", "", ""); err != errTooManyStreams {
		t.Fatalf("stream over the user cap: %v", err)
	}
	for range maxAnonymousStreamsPerIP {
		if _, err := h.subscribe("", "", "192.0.2.1", "board"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.subscribe("", "", "192.0.2.1", "board"); err != errTooManyStreams {
		t.Fatalf("stream over the address cap: %v", err)
	}
	if _, err := h.subscribe("", "", "192.0.2.2", "board"); err != nil {
		t.Fatalf("another address: %v", err)
	}

	for h.count < maxStreams {
		if _, err := h.subscribe(fmt.Sprint("user-", h.count), "", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.subscribe("bob", "", "", ""); err != errServerStreamsAtLimit {
		t.Fatalf("stream over the server cap: %v", err)
	}
}

func TestDroppedStreamIsDoneWithEventsStillQueued(t *testing.T) {
	h := newHub()
	sub, err := h.subscribe("ada", "", "", "board")
	if err != nil {
		t.Fatal(err)
	}
	h.publish(event{BoardID: "board", Type: "card.created"})

	h.revokeUser("ada")

	if !sub.isDropped() || len(sub.events) != 1 {
		t.Fatalf("dropped %v with %d queued events, want dropped with the one event still queued", sub.isDropped(), len(sub.events))
	}
	h.publish(event{BoardID: "board", Type: "card.moved"})
	if len(sub.events) != 1 {
		t.Fatal("a dropped stream still gets events")
	}
}

func TestBoardEventsReachOnlyStreamsOfThatBoard(t *testing.T) {
	h := newHub()
	onBoard, _ := h.subscribe("ada", "", "", "board")
	offBoard, _ := h.subscribe("ada", "", "", "")

	h.publish(event{BoardID: "board", Type: "card.created"})
	h.publish(event{Type: "card.created"})

	if len(onBoard.events) != 1 || len(offBoard.events) != 0 {
		t.Fatalf("queued on the board %d, off the board %d; want 1 and 0", len(onBoard.events), len(offBoard.events))
	}
}

// stalledWriter is a response whose reader never reads: a write without a deadline would block
// for good, one with a deadline fails when it passes.
type stalledWriter struct {
	*httptest.ResponseRecorder
	deadline             time.Time
	wroteWithoutDeadline bool
}

func (w *stalledWriter) SetWriteDeadline(deadline time.Time) error {
	w.deadline = deadline
	return nil
}

func (w *stalledWriter) Write([]byte) (int, error) {
	if w.deadline.IsZero() {
		w.wroteWithoutDeadline = true
	}
	return 0, os.ErrDeadlineExceeded
}

func TestStreamToAStalledReaderEndsAtTheWriteDeadline(t *testing.T) {
	s := &Server{ctx: t.Context(), hub: newHub()}
	close(s.hub.listening)
	w := &stalledWriter{ResponseRecorder: httptest.NewRecorder()}
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/me/events", nil)

	if write := s.startStream(w, r); write != nil {
		t.Fatal("the stream started although nothing could be written")
	}
	if w.wroteWithoutDeadline {
		t.Fatal("wrote without a deadline")
	}
	if wait := time.Until(w.deadline); wait <= 0 || wait > frameWriteTimeout {
		t.Fatalf("deadline in %v, want within %v", wait, frameWriteTimeout)
	}
}
