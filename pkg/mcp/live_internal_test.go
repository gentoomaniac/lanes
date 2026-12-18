package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The tests of the live core that need no database run against a fake API: it answers what
// pinning a resource reads, holds event streams open and says what its test makes it say about
// the token.

func uuid(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

type fakeAPI struct {
	// boardOf says which board a card is on; every card is on board 1 when it is nil.
	boardOf func(cardID string) string
	// me answers GET /api/me; nil is a valid token. Tests change it with setMe.
	me   func(w http.ResponseWriter, r *http.Request)
	meMu sync.Mutex
	// refuseStreamsFrom, when not zero, makes the event stream opened as its Nth or later answer 401.
	refuseStreamsFrom atomic.Int32
	// refuseStatus is the status of the refused streams, 401 when it is zero.
	refuseStatus atomic.Int32
	opens        atomic.Int32
	// hangStreams makes an event stream hang before it answers, until its request ends; hung counts them.
	hangStreams atomic.Bool
	hung        atomic.Int32
	// endStreams is how many of the next event streams end as soon as they are open.
	endStreams atomic.Int32
	cutMu      sync.Mutex
	cutSignal  chan struct{}
	// firstFrame is written to every event stream after its connection notice.
	firstFrame string
	// streams counts the opened event streams by their board ("" for the user's own).
	streams sync.Map
	meCalls atomic.Int32
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	switch {
	case path == "/api/me/events":
		if from := f.refuseStreamsFrom.Load(); from > 0 && f.opens.Add(1) >= from {
			status := cmp.Or(int(f.refuseStatus.Load()), http.StatusUnauthorized)
			http.Error(w, `{"error":"refused"}`, status)
			return
		}
		if f.hangStreams.Load() {
			f.hung.Add(1)
			<-r.Context().Done()
			return
		}
		counter, _ := f.streams.LoadOrStore(r.URL.Query().Get("board"), new(atomic.Int32))
		counter.(*atomic.Int32).Add(1)
		_, _ = w.Write([]byte(": connected\n\n" + f.firstFrame))
		w.(http.Flusher).Flush()
		if f.endStreams.Add(-1) >= 0 {
			return
		}
		select {
		case <-r.Context().Done():
		case <-f.cutChannel():
		}
	case path == "/api/me":
		f.meCalls.Add(1)
		f.meMu.Lock()
		me := f.me
		f.meMu.Unlock()
		if me != nil {
			me(w, r)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	case strings.HasPrefix(path, "/api/cards/"):
		cardID := strings.TrimPrefix(path, "/api/cards/")
		boardID := uuid(1)
		if f.boardOf != nil {
			boardID = f.boardOf(cardID)
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"id": cardID, "board_id": boardID})
	case path == "/api/notifications":
		_, _ = w.Write([]byte(`{"notifications":[]}`))
	default:
		_, _ = w.Write([]byte(`{}`))
	}
}

func (f *fakeAPI) cutChannel() chan struct{} {
	f.cutMu.Lock()
	defer f.cutMu.Unlock()
	if f.cutSignal == nil {
		f.cutSignal = make(chan struct{})
	}
	return f.cutSignal
}

// cut ends the event streams that are open.
func (f *fakeAPI) cut() {
	f.cutMu.Lock()
	defer f.cutMu.Unlock()
	if f.cutSignal != nil {
		close(f.cutSignal)
		f.cutSignal = nil
	}
}

func (f *fakeAPI) setMe(me func(w http.ResponseWriter, r *http.Request)) {
	f.meMu.Lock()
	defer f.meMu.Unlock()
	f.me = me
}

func (f *fakeAPI) opened(boardID string) int {
	counter, ok := f.streams.Load(boardID)
	if !ok {
		return 0
	}
	return int(counter.(*atomic.Int32).Load())
}

// updates collects what a subscriber is told.
type updates struct {
	mu    sync.Mutex
	uris  []string
	block chan struct{}
}

func (u *updates) notify(ctx context.Context, uri string) error {
	if u.block != nil {
		<-u.block
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.uris = append(u.uris, uri)
	return nil
}

func (u *updates) taken() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.uris...)
}

func newFakeLive(t *testing.T, api *fakeAPI) (*liveToken, *liveSubscriber, *updates) {
	t.Helper()
	live := newLiveToken(t.Context(), NewInProcessClient(api, "lanes_x"))
	sub := live.newSubscriber()
	told := &updates{}
	sub.notify = told.notify
	return live, sub, told
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// settle waits for more than a few flush windows.
func settle() { time.Sleep(6 * liveFlushWindow) }

func TestAResourceIsWokenByTheEventsThatChangeIt(t *testing.T) {
	board, card, otherCard := uuid(1), uuid(2), uuid(3)
	boardPin := livePin{kind: liveBoard, boardID: board}
	cardPin := livePin{kind: liveCard, boardID: board, cardID: card}
	inboxPin := livePin{kind: liveInbox, boardID: board}

	tests := []struct {
		name  string
		pin   livePin
		event boardEvent
		want  bool
	}{
		{"board, any event of the board", boardPin, boardEvent{BoardID: board, Type: "list.moved"}, true},
		{"board, members changed", boardPin, boardEvent{BoardID: board, Type: "members.changed"}, true},
		{"board, an event of another board", boardPin, boardEvent{BoardID: uuid(9), Type: "card.created", CardID: card}, false},
		{"inbox, any event of the inbox board", inboxPin, boardEvent{BoardID: board, Type: "card.created", CardID: card}, true},
		{"card, its own update", cardPin, boardEvent{BoardID: board, Type: "card.updated", CardID: card}, true},
		{"card, its detail", cardPin, boardEvent{BoardID: board, Type: "card.detail", CardID: card}, true},
		{"card, its links", cardPin, boardEvent{BoardID: board, Type: "card.links", CardID: card}, true},
		{"card, its deletion", cardPin, boardEvent{BoardID: board, Type: "card.deleted", CardID: card}, true},
		{"card, a detail event of no card in particular", cardPin, boardEvent{BoardID: board, Type: "card.detail"}, true},
		{"card, another card on the same board", cardPin, boardEvent{BoardID: board, Type: "card.updated", CardID: otherCard}, false},
		{"card, another card's detail", cardPin, boardEvent{BoardID: board, Type: "card.detail", CardID: otherCard}, false},
		{"card, an update of no card in particular", cardPin, boardEvent{BoardID: board, Type: "card.updated"}, false},
		{"card, a board event", cardPin, boardEvent{BoardID: board, Type: "board.updated"}, false},
		{"card, a list event", cardPin, boardEvent{BoardID: board, Type: "list.updated"}, false},
		{"card, the same card id on another board", cardPin, boardEvent{BoardID: uuid(9), Type: "card.updated", CardID: card}, false},
		{"boards, a board event", livePin{kind: liveBoards}, boardEvent{BoardID: board, Type: "card.updated"}, false},
		{"notifications, a board event", livePin{kind: liveNotifications}, boardEvent{Type: "card.updated"}, false},
	}
	for _, test := range tests {
		if got := test.pin.isWokenBy(test.event); got != test.want {
			t.Errorf("%s: %v, want %v", test.name, got, test.want)
		}
	}
}

func TestManyEventsAreOneUpdatePerResourceAndNothingRunsWhenIdle(t *testing.T) {
	live, sub, told := newFakeLive(t, &fakeAPI{})
	if err := live.subscribe(t.Context(), sub, notificationsURI); err != nil {
		t.Fatal(err)
	}
	settle() // the catch-up update
	told.mu.Lock()
	told.uris = nil
	told.mu.Unlock()

	for range 100 {
		live.wakeKind(liveNotifications)
	}
	eventually(t, "the update", func() bool { return len(told.taken()) > 0 })
	settle()
	if got := told.taken(); len(got) != 1 || got[0] != notificationsURI {
		t.Errorf("updates %v, want one for %s", got, notificationsURI)
	}

	// Idle: no timer is armed.
	live.mu.Lock()
	isIdle := sub.timer == nil && len(sub.dirty) == 0
	live.mu.Unlock()
	if !isIdle {
		t.Error("the subscriber has a timer or a dirty URI while nothing changed")
	}
}

func TestACatchUpUpdateComesFromTheTimerNotFromSubscribe(t *testing.T) {
	live, sub, told := newFakeLive(t, &fakeAPI{})
	if err := live.subscribe(t.Context(), sub, notificationsURI); err != nil {
		t.Fatal(err)
	}
	if got := told.taken(); len(got) != 0 {
		t.Fatalf("subscribe sent %v inline", got)
	}
	eventually(t, "the catch-up update", func() bool { return len(told.taken()) == 1 })
}

func TestASlowSendStallsOnlyItsSubscriberAndTheTimerRearmsAfterIt(t *testing.T) {
	live, sub, told := newFakeLive(t, &fakeAPI{})
	told.block = make(chan struct{})
	if err := live.subscribe(t.Context(), sub, notificationsURI); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the send to start", func() bool {
		live.mu.Lock()
		defer live.mu.Unlock()
		return sub.isSending
	})

	live.wakeKind(liveNotifications)
	settle()
	live.mu.Lock()
	isTimerArmed := sub.timer != nil
	live.mu.Unlock()
	if isTimerArmed {
		t.Error("the timer was armed while a send is still running")
	}

	close(told.block)
	eventually(t, "the second update after the send returned", func() bool { return len(told.taken()) == 2 })
}

func TestTheCapsOfURIsAndBoardsHoldAtTheEdgeAndReleaseFreesThem(t *testing.T) {
	// Card n is on its own board.
	api := &fakeAPI{boardOf: func(cardID string) string { return cardID }}
	live, sub, _ := newFakeLive(t, api)
	cardURI := func(n int) string { return cardURIPrefix + uuid(n) }

	for n := range maxLiveBoards {
		if err := live.subscribe(t.Context(), sub, cardURI(n)); err != nil {
			t.Fatalf("subscription %d: %v", n, err)
		}
	}
	if err := live.subscribe(t.Context(), sub, cardURI(maxLiveBoards)); err != errTooManyLiveBoards {
		t.Fatalf("a sixth board: %v, want %v", err, errTooManyLiveBoards)
	}
	if got := len(sub.pins); got != maxLiveBoards {
		t.Errorf("%d subscriptions after a refusal, want %d", got, maxLiveBoards)
	}
	if got := api.opened(uuid(maxLiveBoards)); got != 0 {
		t.Errorf("a stream was opened for the refused board")
	}

	live.unsubscribe(t.Context(), sub, cardURI(0))
	if err := live.subscribe(t.Context(), sub, cardURI(maxLiveBoards)); err != nil {
		t.Errorf("after one was released: %v", err)
	}
}

func TestTheCapOfTwentyURIsHoldsAtTheEdge(t *testing.T) {
	live, sub, _ := newFakeLive(t, &fakeAPI{}) // all cards on one board
	for n := range maxLiveURIs {
		if err := live.subscribe(t.Context(), sub, cardURIPrefix+uuid(n)); err != nil {
			t.Fatalf("subscription %d: %v", n, err)
		}
	}
	if err := live.subscribe(t.Context(), sub, cardURIPrefix+uuid(maxLiveURIs)); err != errTooManyLiveURIs {
		t.Fatalf("the 21st: %v, want %v", err, errTooManyLiveURIs)
	}
	// Subscribing again to what is subscribed is not one more.
	if err := live.subscribe(t.Context(), sub, cardURIPrefix+uuid(0)); err != nil {
		t.Errorf("subscribing again: %v", err)
	}
	live.unsubscribe(t.Context(), sub, cardURIPrefix+uuid(0))
	if err := live.subscribe(t.Context(), sub, cardURIPrefix+uuid(maxLiveURIs)); err != nil {
		t.Errorf("after one was released: %v", err)
	}
}

func TestStreamsAreSharedAndClosedWithTheLastSubscription(t *testing.T) {
	api := &fakeAPI{}
	live, sub, _ := newFakeLive(t, api)
	for n := range 3 {
		if err := live.subscribe(t.Context(), sub, cardURIPrefix+uuid(n)); err != nil {
			t.Fatal(err)
		}
	}
	if got := api.opened(uuid(1)); got != 1 {
		t.Errorf("%d streams for three cards of one board, want 1", got)
	}
	for n := range 3 {
		live.unsubscribe(t.Context(), sub, cardURIPrefix+uuid(n))
	}
	live.mu.Lock()
	open := len(live.streams)
	isWatching := live.stopWatch != nil
	live.mu.Unlock()
	if open != 0 || isWatching {
		t.Errorf("%d streams and a check (%v) are left after the last unsubscribe", open, isWatching)
	}
}

func TestOnlyANotificationSubscriptionOpensOnePlainUserStream(t *testing.T) {
	api := &fakeAPI{}
	live, sub, _ := newFakeLive(t, api)
	if err := live.subscribe(t.Context(), sub, notificationsURI); err != nil {
		t.Fatal(err)
	}
	if err := live.subscribe(t.Context(), sub, boardsURI); err != nil {
		t.Fatal(err)
	}
	live.mu.Lock()
	user := live.streams[userStreamKey]
	live.mu.Unlock()
	if user == nil || user.query.Get("overview") != "boards" || len(live.streams) != 1 {
		t.Errorf("streams %v, want one user stream with the boards overview", live.streams)
	}
}

func TestACheckThatCannotTellOnceIsRepeatedAndTwiceClosesEverything(t *testing.T) {
	calls := atomic.Int32{}
	api := &fakeAPI{me: func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 { // one failure, then the API is fine again
			http.Error(w, `{"error":"try later"}`, http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}}
	live, sub, told := newFakeLive(t, api)
	if err := live.subscribe(t.Context(), sub, notificationsURI); err != nil {
		t.Fatal(err)
	}
	eventually(t, "two checks", func() bool { return calls.Load() >= 2 })
	settle()
	live.mu.Lock()
	kept := len(sub.pins)
	live.mu.Unlock()
	if kept != 1 {
		t.Fatalf("a single failed check closed the subscription")
	}

	api.setMe(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"database down"}`, http.StatusInternalServerError)
	})
	eventually(t, "everything to close", func() bool {
		live.mu.Lock()
		defer live.mu.Unlock()
		return len(sub.pins) == 0
	})
	eventually(t, "the last update", func() bool { return len(told.taken()) >= 2 })
	if got := live.failed(); got != errTokenUnchecked {
		t.Errorf("the token's live updates ended with %v, want %v", got, errTokenUnchecked)
	}
}

func TestAStatusThatSaysInvalidClosesEverythingAtOnce(t *testing.T) {
	api := &fakeAPI{me: func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
	}}
	live, sub, _ := newFakeLive(t, api)
	if err := live.subscribe(t.Context(), sub, notificationsURI); err != nil {
		t.Fatal(err)
	}
	eventually(t, "everything to close", func() bool {
		live.mu.Lock()
		defer live.mu.Unlock()
		return len(sub.pins) == 0
	})
	if got := api.meCalls.Load(); got != 1 {
		t.Errorf("%d checks, want the first to settle it", got)
	}
}

// A check whose API never answers is cut at liveValidateTimeout and counts as uncertain, so two
// of them close everything within the bound, over the network as well.
func TestAHungCheckIsCutAndCountsAsUncertain(t *testing.T) {
	hung := atomic.Int32{}
	api := &fakeAPI{me: func(w http.ResponseWriter, r *http.Request) {
		hung.Add(1)
		<-r.Context().Done()
	}}
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	live := newLiveToken(t.Context(), NewClient(server.URL, "lanes_x"))
	sub := live.newSubscriber()
	told := &updates{}
	sub.notify = told.notify
	if err := live.subscribe(t.Context(), sub, notificationsURI); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	eventually(t, "everything to close", func() bool {
		live.mu.Lock()
		defer live.mu.Unlock()
		return len(sub.pins) == 0
	})
	bound := liveRevalidateInterval + 2*liveValidateTimeout + liveRevalidateRetry + 2*time.Second
	if took := time.Since(start); took > bound {
		t.Errorf("closing took %v, want within %v", took, bound)
	}
	if got := hung.Load(); got != 2 {
		t.Errorf("%d hung checks, want 2", got)
	}
}

func TestASuspendedOverviewIsReadAgainOnATimer(t *testing.T) {
	api := &fakeAPI{firstFrame: "event: overview\ndata: {\"topic\":\"boards\",\"suspended\":true}\n\n"}
	live, sub, told := newFakeLive(t, api)
	if err := live.subscribe(t.Context(), sub, boardsURI); err != nil {
		t.Fatal(err)
	}
	// The catch-up, the frame itself and then one update for each interval.
	eventually(t, "updates on the timer", func() bool { return len(told.taken()) >= 3 })
	for _, uri := range told.taken() {
		if uri != boardsURI {
			t.Errorf("update for %s, want only %s", uri, boardsURI)
		}
	}
}

func TestAStreamThatEndsIsOpenedAgainAndTheSubscriptionsAreToldToReadAgain(t *testing.T) {
	api := &fakeAPI{}
	live, sub, told := newFakeLive(t, api)
	if err := live.subscribe(t.Context(), sub, notificationsURI); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the catch-up update", func() bool { return len(told.taken()) == 1 })
	settle()

	api.cut()

	eventually(t, "the stream to be opened again", func() bool { return api.opened("") >= 2 })
	eventually(t, "the update for the gap", func() bool { return len(told.taken()) == 2 })
	live.mu.Lock()
	kept := len(sub.pins)
	live.mu.Unlock()
	if kept != 1 {
		t.Error("a stream that ended closed the subscription; only the check of the token may")
	}
}

func TestAStreamThatTheAPIRefusesWithA401EndsEverything(t *testing.T) {
	api := &fakeAPI{}
	api.endStreams.Store(1)
	api.refuseStreamsFrom.Store(2)
	live, sub, told := newFakeLive(t, api)
	if err := live.subscribe(t.Context(), sub, notificationsURI); err != nil {
		t.Fatal(err)
	}

	eventually(t, "everything to close", func() bool {
		live.mu.Lock()
		defer live.mu.Unlock()
		return len(sub.pins) == 0
	})
	// The catch-up and the last update.
	eventually(t, "the updates", func() bool { return len(told.taken()) >= 1 })
}

func TestABoardLostWhileItsStreamWasDownEndsWhatFollowsIt(t *testing.T) {
	api := &fakeAPI{}
	api.refuseStreamsFrom.Store(2)
	api.refuseStatus.Store(http.StatusNotFound)
	live, sub, told := newFakeLive(t, api)
	if err := live.subscribe(t.Context(), sub, cardURIPrefix+uuid(1)); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the catch-up", func() bool { return len(told.taken()) == 1 })

	api.cut()

	eventually(t, "the subscription to end", func() bool {
		live.mu.Lock()
		defer live.mu.Unlock()
		return len(sub.pins) == 0
	})
	eventually(t, "the last update", func() bool { return len(told.taken()) == 2 })
}
