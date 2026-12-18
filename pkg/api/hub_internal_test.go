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
	t.Parallel()
	h := newHub()
	for range maxStreamsPerUser {
		if _, err := h.subscribe("ada", "", "", "", overviewNone); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.subscribe("ada", "", "", "", overviewNone); err != errTooManyStreams {
		t.Fatalf("stream over the user cap: %v", err)
	}
	for h.count < maxStreams {
		if _, err := h.subscribe(fmt.Sprint("user-", h.count), "", "", "", overviewNone); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.subscribe("bob", "", "", "", overviewNone); err != errServerStreamsAtLimit {
		t.Fatalf("stream over the server cap: %v", err)
	}
}

func TestHubCapsTheStreamsOpenedWithTokens(t *testing.T) {
	t.Parallel()
	h := newHub()
	var tokenStreams []*subscriber
	for i := range maxTokenStreamsPerUser {
		sub, err := h.subscribe("ada", fmt.Sprint("token-", i%2), "", "", overviewNone)
		if err != nil {
			t.Fatal(err)
		}
		tokenStreams = append(tokenStreams, sub)
	}
	if _, err := h.subscribe("ada", "token-0", "", "", overviewNone); err != errTooManyTokenStreams {
		t.Fatalf("token stream over the token cap: %v", err)
	}

	// Tabs fill the rest of the user's allowance, and other users are not affected.
	for range maxStreamsPerUser - maxTokenStreamsPerUser {
		if _, err := h.subscribe("ada", "", "tab-session", "", overviewNone); err != nil {
			t.Fatalf("a tab stream while the tokens are at their cap: %v", err)
		}
	}
	if _, err := h.subscribe("ada", "", "tab-session", "", overviewNone); err != errTooManyStreams {
		t.Fatalf("tab stream over the user cap: %v", err)
	}
	if _, err := h.subscribe("bob", "token-0", "", "", overviewNone); err != nil {
		t.Fatalf("another user's token stream: %v", err)
	}

	h.unsubscribe(tokenStreams[0])
	if _, err := h.subscribe("ada", "token-0", "", "", overviewNone); err != nil {
		t.Fatalf("token stream after one was closed: %v", err)
	}
}

func TestDroppedStreamIsDoneWithEventsStillQueued(t *testing.T) {
	t.Parallel()
	h := newHub()
	sub, err := h.subscribe("ada", "", "", "board", overviewNone)
	if err != nil {
		t.Fatal(err)
	}
	h.publish(event{BoardID: "board", Type: eventCardCreated})

	h.revokeUser("ada")

	if !sub.isDropped() || len(sub.events) != 1 {
		t.Fatalf("dropped %v with %d queued events, want dropped with the one event still queued", sub.isDropped(), len(sub.events))
	}
	h.publish(event{BoardID: "board", Type: eventCardMoved})
	if len(sub.events) != 1 {
		t.Fatal("a dropped stream still gets events")
	}
}

func TestBoardEventsReachOnlyStreamsOfThatBoard(t *testing.T) {
	t.Parallel()
	h := newHub()
	onBoard, _ := h.subscribe("ada", "", "", "board", overviewNone)
	offBoard, _ := h.subscribe("ada", "", "", "", overviewNone)

	h.publish(event{BoardID: "board", Type: eventCardCreated})
	h.publish(event{Type: eventCardCreated})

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
	t.Parallel()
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
