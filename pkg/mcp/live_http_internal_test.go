package mcp

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func newTestRegistry() *liveRegistry { return newLiveRegistry(&fakeAPI{}) }

// counts is how many listens the registry holds and how many tokens have a feed.
func (reg *liveRegistry) counts() (listens, feeds int) {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	return reg.listens, len(reg.feeds)
}

func admit(t *testing.T, reg *liveRegistry, token, user string) (*liveListen, error) {
	t.Helper()
	return reg.admit(token, user, "", func() {})
}

func mustAdmit(t *testing.T, reg *liveRegistry, token, user string) *liveListen {
	t.Helper()
	l, err := admit(t, reg, token, user)
	if err != nil {
		t.Fatalf("admitting a listen of %s: %v", token, err)
	}
	return l
}

func TestTheCapsOfListensHoldAtTheEdgeAndAReleaseFreesThem(t *testing.T) {
	t.Run("per token", func(t *testing.T) {
		reg := newTestRegistry()
		var listens []*liveListen
		for range maxLiveListensPerToken {
			listens = append(listens, mustAdmit(t, reg, "t", "u"))
		}
		if _, err := admit(t, reg, "t", "u"); err != errTooManyTokenListens {
			t.Fatalf("one past the cap: %v, want %v", err, errTooManyTokenListens)
		}
		if got, feeds := reg.counts(); got != maxLiveListensPerToken || feeds != 1 {
			t.Errorf("the refusal changed the counts: %d listens, %d feeds", got, feeds)
		}
		reg.release(listens[0])
		mustAdmit(t, reg, "t", "u")
	})

	t.Run("per user, over all tokens", func(t *testing.T) {
		reg := newTestRegistry()
		for i := range maxLiveListensPerUser {
			mustAdmit(t, reg, fmt.Sprintf("token-%d", i/maxLiveListensPerToken), "u")
		}
		if _, err := admit(t, reg, "another token", "u"); err != errTooManyUserListens {
			t.Fatalf("one past the cap: %v, want %v", err, errTooManyUserListens)
		}
		if got, feeds := reg.counts(); got != maxLiveListensPerUser || feeds != 2 {
			t.Errorf("the refusal changed the counts: %d listens, %d feeds", got, feeds)
		}
		mustAdmit(t, reg, "token of somebody else", "v")
	})

	t.Run("per process", func(t *testing.T) {
		reg := newTestRegistry()
		for i := range maxLiveListens {
			mustAdmit(t, reg, fmt.Sprintf("token-%d", i/maxLiveListensPerToken), fmt.Sprintf("user-%d", i/maxLiveListensPerUser))
		}
		if _, err := admit(t, reg, "late", "late"); err != errTooManyServerListens {
			t.Fatalf("one past the cap: %v, want %v", err, errTooManyServerListens)
		}
	})

	t.Run("feeds", func(t *testing.T) {
		reg := newTestRegistry()
		var first *liveListen
		for i := range maxLiveFeeds {
			l := mustAdmit(t, reg, fmt.Sprintf("token-%d", i), fmt.Sprintf("user-%d", i))
			if first == nil {
				first = l
			}
		}
		if _, err := admit(t, reg, "one more token", "one more user"); err != errTooManyServerListens {
			t.Fatalf("one feed past the cap: %v, want %v", err, errTooManyServerListens)
		}
		mustAdmit(t, reg, "token-0", "user-0") // a token that has a feed is not a new feed
		reg.release(first)
		if _, feeds := reg.counts(); feeds != maxLiveFeeds {
			t.Fatalf("%d feeds, the token still holds a listen", feeds)
		}
	})
}

func TestTheFeedEndsWithTheLastListenOfItsToken(t *testing.T) {
	reg := newTestRegistry()
	first, second := mustAdmit(t, reg, "t", "u"), mustAdmit(t, reg, "t", "u")
	feed := first.feed

	reg.release(first)
	if feed.token.ctx.Err() != nil {
		t.Fatal("the feed ended with its first listen")
	}
	reg.release(second)
	if feed.token.ctx.Err() == nil {
		t.Error("the feed's context is still open after its last listen")
	}
	if listens, feeds := reg.counts(); listens != 0 || feeds != 0 || len(reg.userListens) != 0 {
		t.Errorf("%d listens, %d feeds and %d users are left", listens, feeds, len(reg.userListens))
	}
}

// What ends everything of a token ends its listens and gives the next listen a feed of its own.
func TestAFailedFeedCancelsItsListensAndMakesWayForANewOne(t *testing.T) {
	reg := newTestRegistry()
	isCancelled := false
	l, err := reg.admit("t", "u", "", func() { isCancelled = true })
	if err != nil {
		t.Fatal(err)
	}

	l.feed.token.closeAll(errTokenInvalid)

	if !isCancelled {
		t.Error("the listen was not cancelled")
	}
	if _, feeds := reg.counts(); feeds != 0 {
		t.Error("the failed feed is still found by new listens")
	}
	next := mustAdmit(t, reg, "t", "u")
	next.sub.notify = func(context.Context, string) error { return nil }
	if next.feed == l.feed {
		t.Error("the new listen joined the failed feed")
	}
	if err := next.feed.token.subscribe(t.Context(), next.sub, notificationsURI); err != nil {
		t.Errorf("a subscription of the new feed: %v", err)
	}
	if err := l.feed.token.subscribe(t.Context(), l.sub, notificationsURI); err == nil {
		t.Error("the failed feed took a subscription")
	}
}

// A listen ends when its last subscription is gone, and not before.
func TestAListenEndsWhenItsLastSubscriptionIsGone(t *testing.T) {
	live, sub, told := newFakeLive(t, &fakeAPI{})
	ended := make(chan struct{}, 4)
	sub.onEmpty = func() { ended <- struct{}{} }
	for _, uri := range []string{notificationsURI, boardsURI} {
		if err := live.subscribe(t.Context(), sub, uri); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "the catch-up updates", func() bool { return len(told.taken()) == 2 })

	live.endPins(func(pin livePin) bool { return pin.kind == liveBoards })
	eventually(t, "the last update of the first", func() bool { return len(told.taken()) == 3 })
	settle()
	if len(ended) != 0 {
		t.Fatal("the listen ended with a subscription left")
	}

	live.endPins(func(pin livePin) bool { return pin.kind == liveNotifications })
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the listen did not end with its last subscription")
	}
	if got := told.taken(); len(got) != 4 {
		t.Errorf("the updates %v, want the last update of each before the end", got)
	}
}

// A listen that lost its last subscription while a flush was sending still gets the final
// updates, and only then ends.
func TestAListenDoesNotEndBeforeItsFinalUpdatesWereSent(t *testing.T) {
	live, sub, told := newFakeLive(t, &fakeAPI{})
	ended := make(chan int, 1)
	sub.onEmpty = func() { ended <- len(told.taken()) }
	for _, uri := range []string{notificationsURI, boardsURI} {
		if err := live.subscribe(t.Context(), sub, uri); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "the catch-up updates", func() bool { return len(told.taken()) == 2 })
	settle()

	told.block = make(chan struct{})
	live.mu.Lock()
	sub.markDirty(notificationsURI)
	live.mu.Unlock()
	eventually(t, "a flush to be sending", func() bool {
		live.mu.Lock()
		defer live.mu.Unlock()
		return sub.isSending
	})
	live.endPins(func(livePin) bool { return true })
	close(told.block)

	select {
	case got := <-ended:
		// Two catch-ups, the update that was being sent, and the last update of each.
		if got != 5 {
			t.Errorf("the listen ended after %d updates, want 5", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the listen did not end")
	}
}

// A feed of /mcp/live does not open a stream again: it ends, and its clients subscribe again.
func TestAFeedThatEndsWithItsStreamsFailsInsteadOfOpeningThemAgain(t *testing.T) {
	api := &fakeAPI{}
	live, sub, _ := newFakeLive(t, api)
	live.endsWithStreams = true
	if err := live.subscribe(t.Context(), sub, notificationsURI); err != nil {
		t.Fatal(err)
	}

	settle() // the stream has to be waiting to be cut
	api.cut()

	eventually(t, "the feed to fail", func() bool { return live.failed() == errStreamEnded })
	settle()
	if got := api.opened(""); got != 1 {
		t.Errorf("the stream was opened %d times, want once", got)
	}
}

// A listen whose request ended gives its slot back at once, although a stream of the token is
// still being opened, and the opening is cut with the request that waited for it.
func TestACancelledListenLeavesWhileAStreamIsStillOpening(t *testing.T) {
	api := &fakeAPI{}
	api.hangStreams.Store(true)
	reg := newLiveRegistry(api)
	first, second := mustAdmit(t, reg, "t", "u"), mustAdmit(t, reg, "t", "u")
	firstCtx, cancelFirst := context.WithCancel(t.Context())
	secondCtx, cancelSecond := context.WithCancel(t.Context())
	defer cancelFirst()
	defer cancelSecond()
	firstDone, secondDone := make(chan error, 1), make(chan error, 1)
	go func() { firstDone <- first.feed.token.subscribe(firstCtx, first.sub, cardURIPrefix+uuid(1)) }()
	eventually(t, "the stream to be opening", func() bool { return api.hung.Load() == 1 })
	go func() { secondDone <- second.feed.token.subscribe(secondCtx, second.sub, boardsURI) }()
	time.Sleep(100 * time.Millisecond) // the second one waits for the first now

	cancelSecond()
	select {
	case err := <-secondDone:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("the cancelled subscribe: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the cancelled subscribe still waits for the stream of another")
	}
	released := make(chan struct{})
	go func() {
		reg.release(second)
		close(released)
	}()
	select {
	case <-released:
	case <-time.After(2 * time.Second):
		t.Fatal("the slot of the cancelled listen was not given back")
	}
	if listens, _ := reg.counts(); listens != 1 {
		t.Errorf("%d listens are held, want the first", listens)
	}

	cancelFirst()
	select {
	case err := <-firstDone:
		if err == nil {
			t.Error("the opening that was cancelled succeeded")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the opening was not cut with its request")
	}
}

// A board is lost while the stream gate is busy: its stream is retired at once, so its end is not
// taken for the hub's, which would fail the feed and end the other listens; the final updates
// are still sent.
func TestABoardLostWhileTheGateIsBusyRetiresItsStreamAndKeepsTheFeed(t *testing.T) {
	api := &fakeAPI{boardOf: func(cardID string) string { return cardID }}
	live, sub, told := newFakeLive(t, api)
	live.endsWithStreams = true
	lost, kept := cardURIPrefix+uuid(1), cardURIPrefix+uuid(2)
	for _, uri := range []string{lost, kept} {
		if err := live.subscribe(t.Context(), sub, uri); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "the catch-up updates", func() bool { return len(told.taken()) == 2 })
	live.mu.Lock()
	retiring := live.streams[boardStreamKey(uuid(1))]
	live.mu.Unlock()

	if err := live.streamGate.lock(t.Context()); err != nil {
		t.Fatal(err)
	}
	live.endPins(func(pin livePin) bool { return pin.boardID == uuid(1) })
	if retiring.ctx.Err() == nil {
		t.Error("the stream of the lost board is still open while the gate is busy, so its end would look like the hub's")
	}
	live.streamGate.unlock()

	eventually(t, "the final update", func() bool { return len(told.taken()) == 3 })
	settle()
	if live.failed() != nil {
		t.Errorf("the feed failed: %v", live.failed())
	}
	live.mu.Lock()
	_, isKept := sub.pins[kept]
	live.mu.Unlock()
	if !isKept {
		t.Error("the subscription of the other board was dropped")
	}
}

// Giving up a listen never waits for a stream to be opened: the replacement of the stream that
// carried a notification subscription hangs, and the slot is still back at once.
func TestAListenLeavesAtOnceWhileItsReplacementStreamHangs(t *testing.T) {
	api := &fakeAPI{boardOf: func(cardID string) string { return cardID }}
	reg := newLiveRegistry(api)
	boards, notifications := mustAdmit(t, reg, "t", "u"), mustAdmit(t, reg, "t", "u")
	for _, l := range []*liveListen{boards, notifications} {
		l.sub.notify = func(context.Context, string) error { return nil }
	}
	if err := boards.feed.token.subscribe(t.Context(), boards.sub, cardURIPrefix+uuid(1)); err != nil {
		t.Fatal(err)
	}
	if err := notifications.feed.token.subscribe(t.Context(), notifications.sub, notificationsURI); err != nil {
		t.Fatal(err)
	}
	api.hangStreams.Store(true) // from now on a stream does not open

	released := make(chan struct{})
	go func() {
		reg.release(boards) // the stream of its board went, and notifications need one of their own
		close(released)
	}()
	select {
	case <-released:
	case <-time.After(2 * time.Second):
		t.Fatal("the listen waited for the replacement stream")
	}
	eventually(t, "the replacement to be opening", func() bool { return api.hung.Load() == 1 })
	if listens, _ := reg.counts(); listens != 1 {
		t.Errorf("%d listens held, want the one of the notifications", listens)
	}
	reg.release(notifications) // ends the feed, and with it the hung opening
}

// A listen whose acknowledgement is never seen does not hold its updates for ever, and the time
// limit starts when its setup is done, not before.
func TestAListenWhoseAcknowledgementIsNeverSeenIsNotHeldForEver(t *testing.T) {
	previous := liveAckTimeout
	liveAckTimeout = 600 * time.Millisecond
	t.Cleanup(func() { liveAckTimeout = previous })
	live, sub, told := newFakeLive(t, &fakeAPI{})
	hold := live.hold(sub, []string{notificationsURI}) // and nobody releases it
	if err := live.subscribe(t.Context(), sub, notificationsURI); err != nil {
		t.Fatal(err)
	}

	settle()
	settle() // longer than the limit, and the setup is not done
	if len(told.taken()) != 0 {
		t.Fatal("the update was told while its listen was held back")
	}
	start := time.Now()
	hold.subscribed(notificationsURI)
	eventually(t, "the update after the hold ran out", func() bool { return len(told.taken()) == 1 })
	if time.Since(start) < liveAckTimeout {
		t.Errorf("the update came %v after the setup, before the hold ran out", time.Since(start))
	}
}

// Two listens of one token for the same URI are two subscribers: the end of one leaves the pin and
// the stream of the other.
func TestAListenKeepsAURIThatAnotherListenOfTheTokenSharedAndEnded(t *testing.T) {
	reg := newLiveRegistry(&fakeAPI{})
	first, second := mustAdmit(t, reg, "t", "u"), mustAdmit(t, reg, "t", "u")
	for _, l := range []*liveListen{first, second} {
		l.sub.notify = func(context.Context, string) error { return nil }
		if err := l.feed.token.subscribe(t.Context(), l.sub, cardURIPrefix+uuid(1)); err != nil {
			t.Fatal(err)
		}
	}

	reg.release(first)

	token := second.feed.token
	token.mu.Lock()
	defer token.mu.Unlock()
	if _, isKept := second.sub.pins[cardURIPrefix+uuid(1)]; !isKept {
		t.Error("the pin of the second listen is gone")
	}
	if stream := token.streams[boardStreamKey(uuid(1))]; stream == nil || stream.ctx.Err() != nil {
		t.Error("the stream of the second listen is gone")
	}
}

// recordingWriter keeps what the SDK writes, write by write.
type recordingWriter struct {
	http.ResponseWriter
	mu     *sync.Mutex
	writes *[]string
}

func (r recordingWriter) Write(data []byte) (int, error) {
	r.mu.Lock()
	*r.writes = append(*r.writes, string(data))
	r.mu.Unlock()
	return r.ResponseWriter.Write(data)
}

func (r recordingWriter) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// The acknowledgement is looked for in single writes, on both transports (the SDK writes a
// message in one write); this fails loudly if the SDK ever cuts its messages, instead of leaving
// the updates held back until liveAckTimeout.
func TestTheSDKWritesTheAcknowledgementOfAListenInOneWrite(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "t"}, &mcp.ServerOptions{
		SubscribeHandler:   func(context.Context, *mcp.SubscribeRequest) error { return nil },
		UnsubscribeHandler: func(context.Context, *mcp.UnsubscribeRequest) error { return nil },
	})
	var mu sync.Mutex
	var writes []string
	inner := newStatelessHandler(server)
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inner.ServeHTTP(recordingWriter{w, &mu, &writes}, r)
	}))
	t.Cleanup(httpServer.Close)

	resp, err := listenOn(t, httpServer.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	lines := bufio.NewScanner(resp.Body)
	for lines.Scan() && !strings.Contains(lines.Text(), "acknowledged") {
	}
	mu.Lock()
	defer mu.Unlock()
	if len(writes) == 0 || !bytes.Contains([]byte(writes[0]), acknowledgedMarker) || !strings.HasSuffix(writes[0], "\n\n") {
		t.Fatalf("the first write of a listen's answer is %q, want the whole acknowledgement event", writes)
	}
}

// A stream that comes back after it was down says "read again" only to what it carried.
func TestAReopenedStreamTellsOnlyWhatItCarried(t *testing.T) {
	live, sub, told := newFakeLive(t, &fakeAPI{})
	sub.pins = map[string]livePin{
		"lanes://board/one":    {kind: liveBoard, boardID: uuid(1)},
		"lanes://card/one":     {kind: liveCard, boardID: uuid(1), cardID: uuid(11)},
		"lanes://board/two":    {kind: liveBoard, boardID: uuid(2)},
		"lanes://boards":       {kind: liveBoards},
		"lanes://notification": {kind: liveNotifications},
	}

	live.markCarriedDirty(&liveStream{boardID: uuid(1)})
	eventually(t, "the updates", func() bool { return len(told.taken()) == 3 })
	settle()
	want := map[string]bool{"lanes://board/one": true, "lanes://card/one": true, "lanes://notification": true}
	for _, uri := range told.taken() {
		if !want[uri] {
			t.Errorf("update for %s, which the stream of board 1 did not carry", uri)
		}
	}

	live.markCarriedDirty(&liveStream{}) // the user's own stream
	eventually(t, "the updates of the user's stream", func() bool { return len(told.taken()) == 5 })
}

// A client that stops reading cannot hold a write for longer than the deadline, and the failed
// write ends the listen.
func TestAWriteToAClientThatDoesNotReadIsCutAtItsDeadline(t *testing.T) {
	type outcome struct {
		err       error
		laterErr  error
		elapsed   time.Duration
		hasCancel bool
	}
	done := make(chan outcome, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		dw := &deadlineWriter{ResponseWriter: w, controller: http.NewResponseController(w), onFailure: cancel}
		chunk := make([]byte, 1<<20)
		start := time.Now()
		var out outcome
		for range 512 { // far more than the buffers of both ends hold
			if _, out.err = dw.Write(chunk); out.err != nil {
				break
			}
			dw.Flush()
		}
		out.elapsed = time.Since(start)
		out.hasCancel = ctx.Err() != nil
		_, out.laterErr = dw.Write([]byte("more"))
		done <- out
	}))
	t.Cleanup(server.Close)

	conn, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	_ = conn.(*net.TCPConn).SetReadBuffer(1)
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: x\r\n\r\n"); err != nil {
		t.Fatal(err)
	}

	select {
	case out := <-done:
		if out.err == nil || !out.hasCancel {
			t.Errorf("the write ended with %v and the listen was cancelled: %v; want an error and a cancel", out.err, out.hasCancel)
		}
		if out.laterErr != errStreamBroken {
			t.Errorf("a later write: %v, want %v", out.laterErr, errStreamBroken)
		}
		if out.elapsed > 20*liveWriteTimeout {
			t.Errorf("the write was held for %v, want about %v", out.elapsed, liveWriteTimeout)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the write was never cut")
	}
}

// listenOn opens a listen for the notifications with plain HTTP and returns its response, which
// stays open.
func listenOn(t *testing.T, url string) (*http.Response, error) {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"subscriptions/listen","params":{"notifications":{"resourceSubscriptions":["lanes://notifications"]},` +
		`"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"t","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}}}`
	req, err := http.NewRequestWithContext(t.Context(), "POST", url, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer lanes_x")
	req.Header.Set("Mcp-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", "subscriptions/listen")
	// Not http.DefaultClient: httptest.Server.Close of a parallel test closes its idle connections.
	return (&http.Client{Transport: http.DefaultTransport.(*http.Transport).Clone()}).Do(req)
}

// The dispatcher answers a listen over the cap with 429 and frees the slot when a listen ends.
func TestAListenOverTheCapIsAnswered429(t *testing.T) {
	handler := newLiveHandler(&fakeAPI{}, time.Minute, func(*http.Request) string { return "" })
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	var held []*http.Response
	for range maxLiveListensPerToken {
		resp, err := listenOn(t, server.URL)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("a listen below the cap: %v %v", resp, err)
		}
		held = append(held, resp)
	}
	resp, err := listenOn(t, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	message, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests || !strings.Contains(string(message), "too many") {
		t.Errorf("the listen over the cap: %d %s, want 429", resp.StatusCode, message)
	}

	held[0].Body.Close()
	eventually(t, "the slot to be free", func() bool {
		listens, _ := handler.registry.counts()
		return listens == maxLiveListensPerToken-1
	})
	if resp, err = listenOn(t, server.URL); err != nil || resp.StatusCode != 200 {
		t.Errorf("a listen after one ended: %v %v", resp, err)
	}
}
