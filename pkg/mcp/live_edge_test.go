package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestAFailedSubscribeRestoresTheStreamOfWhatWasSubscribed(t *testing.T) {
	api := &fakeAPI{}
	live, sub, _ := newFakeLive(t, api)
	live.endsWithStreams = true
	if err := live.subscribe(t.Context(), sub, notificationsURI); err != nil {
		t.Fatal(err)
	}
	api.refuseStreamsFrom.Store(1)
	api.refuseStatus.Store(500)
	if err := live.subscribe(t.Context(), sub, cardURIPrefix+uuid(1)); err == nil {
		t.Fatal("expected the new stream to fail")
	}
	api.refuseStreamsFrom.Store(0)
	time.Sleep(500 * time.Millisecond)
	live.mu.Lock()
	defer live.mu.Unlock()
	if _, ok := live.streams[userStreamKey]; !ok {
		t.Errorf("existing notification subscription has no stream after failed subscribe: pins=%v, streams=%v", sub.pins, live.streams)
	}
}

func TestAStreamThatNobodyWantsAnyMoreIsNotKeptWhenItsOpeningEnds(t *testing.T) {
	api := &fakeAPI{}
	entered, proceed := make(chan struct{}), make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == eventsPath && r.URL.Query().Get("board") == "" {
			close(entered)
			select {
			case <-proceed:
			case <-r.Context().Done():
				return
			}
		}
		api.ServeHTTP(w, r)
	})
	// A stdio token lives until the process ends, even when its last listen ends.
	live := newLiveToken(t.Context(), NewInProcessClient(handler, "lanes_x"))
	sub := live.newSubscriber()
	sub.notify = func(context.Context, string) error { return nil }
	if err := live.subscribe(t.Context(), sub, cardURIPrefix+uuid(1)); err != nil {
		t.Fatal(err)
	}
	if err := live.subscribe(t.Context(), sub, notificationsURI); err != nil {
		t.Fatal(err)
	}
	live.unsubscribe(t.Context(), sub, cardURIPrefix+uuid(1))
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("replacement did not start")
	}
	live.unsubscribe(t.Context(), sub, notificationsURI)
	close(proceed)
	if err := live.streamGate.lock(t.Context()); err != nil {
		t.Fatal(err)
	}
	live.streamGate.unlock()
	live.mu.Lock()
	defer live.mu.Unlock()
	for key, stream := range live.streams {
		if stream.ctx.Err() == nil {
			t.Errorf("unwanted stream %s was installed after its listen was gone", key)
		}
	}
}

func TestAStreamThatIsOpeningEndsWithItsFeedOrItsRevocation(t *testing.T) {
	for _, revoked := range []bool{false, true} {
		t.Run(fmt.Sprint("revoked=", revoked), func(t *testing.T) {
			api := &fakeAPI{}
			entered, proceed, ended := make(chan struct{}), make(chan struct{}), make(chan struct{})
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == eventsPath && r.URL.Query().Get("board") == "" {
					defer close(ended)
					close(entered)
					select {
					case <-proceed:
						http.Error(w, `{"error":"revoked"}`, http.StatusUnauthorized)
					case <-r.Context().Done():
					}
					return
				}
				api.ServeHTTP(w, r)
			})
			reg := newLiveRegistry(handler)
			board, notifications := mustAdmit(t, reg, "t", "u"), mustAdmit(t, reg, "t", "u")
			live := board.feed.token
			for _, l := range []*liveListen{board, notifications} {
				l.sub.notify = func(context.Context, string) error { return nil }
			}
			if err := live.subscribe(t.Context(), board.sub, cardURIPrefix+uuid(1)); err != nil {
				t.Fatal(err)
			}
			if err := live.subscribe(t.Context(), notifications.sub, notificationsURI); err != nil {
				t.Fatal(err)
			}
			reg.release(board)
			select {
			case <-entered:
			case <-time.After(time.Second):
				t.Fatal("background open did not start")
			}
			if revoked {
				close(proceed)
				eventually(t, "revocation to fail the feed", func() bool { return live.failed() != nil && live.ctx.Err() != nil })
				reg.release(notifications)
			} else {
				reg.release(notifications)
			}
			select {
			case <-ended:
			case <-time.After(time.Second):
				t.Error("background opening did not end with feed")
			}
			if err := live.streamGate.lock(t.Context()); err != nil {
				t.Fatal(err)
			}
			live.streamGate.unlock()
			live.mu.Lock()
			for key, stream := range live.streams {
				if stream.ctx.Err() == nil {
					t.Errorf("stream %s survived feed end", key)
				}
			}
			live.mu.Unlock()
		})
	}
}

const edgeMeta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"t","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}`

func edgeStdio(t *testing.T, api http.Handler, wrap ...func(func(context.Context, string) error) func(context.Context, string) error) (*liveToken, io.Writer, <-chan string, <-chan any) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	server, live := newStdioServer(ctx, NewInProcessClient(api, "lanes_x"), nil, cancel)
	for sub := range live.subscribers {
		for _, fn := range wrap {
			sub.notify = fn(sub.notify)
		}
	}
	live.gateListens()
	finished := make(chan any, 100)
	server.AddReceivingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			if method == listenMethod {
				defer func() { finished <- req.GetID().Raw() }()
			}
			return next(ctx, method, req)
		}
	})
	bounded := &boundedWriter{out: outW, onFailure: live.fail, onAcknowledged: live.listenAcknowledged}
	done := make(chan struct{})
	go func() {
		_ = server.Run(ctx, &sdk.IOTransport{Reader: inR, Writer: nopCloserWriter{bounded}})
		outW.Close()
		close(done)
	}()
	lines := make(chan string, 100)
	go func() {
		scanner := bufio.NewScanner(outR)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()
	t.Cleanup(func() {
		cancel()
		inW.Close()
		outR.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("stdio did not stop")
		}
	})
	return live, inW, lines, finished
}

func edgeListen(t *testing.T, in io.Writer, id any, uris ...string) {
	t.Helper()
	rawID, _ := json.Marshal(id)
	rawURIs, _ := json.Marshal(uris)
	_, err := fmt.Fprintf(in, `{"jsonrpc":"2.0","id":%s,"method":"subscriptions/listen","params":{"notifications":{"resourceSubscriptions":%s},%s}}`+"\n", rawID, rawURIs, edgeMeta)
	if err != nil {
		t.Fatal(err)
	}
}

func edgeWaitLine(t *testing.T, lines <-chan string, match func(string) bool) string {
	t.Helper()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatal("output ended")
			}
			if match(line) {
				return line
			}
		case <-timer.C:
			t.Fatal("output timed out")
		}
	}
}

func edgeAck(line string) bool { return strings.Contains(line, string(acknowledgedMarker)) }

func TestAnEscapedStringIDReleasesItsHold(t *testing.T) {
	live, in, lines, _ := edgeStdio(t, &fakeAPI{})
	edgeListen(t, in, "a\"b", notificationsURI)
	edgeWaitLine(t, lines, edgeAck)
	// The pipe reader can observe bytes before boundedWriter has processed them.
	time.Sleep(100 * time.Millisecond)
	live.mu.Lock()
	defer live.mu.Unlock()
	for sub := range live.subscribers {
		if len(sub.held) != 0 {
			t.Errorf("an acknowledged listen still holds %v", sub.held)
		}
	}
}

func TestAFailedStdioListenRestoresTheNotificationsOfAnother(t *testing.T) {
	api := &fakeAPI{}
	live, in, lines, finished := edgeStdio(t, api)
	edgeListen(t, in, 1, notificationsURI)
	edgeWaitLine(t, lines, edgeAck)
	api.refuseStreamsFrom.Store(1)
	api.refuseStatus.Store(500)
	edgeListen(t, in, 2, cardURIPrefix+uuid(1))
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("failing listen did not finish")
	}
	api.refuseStreamsFrom.Store(0)
	time.Sleep(500 * time.Millisecond)
	live.mu.Lock()
	defer live.mu.Unlock()
	if _, ok := live.streams[userStreamKey]; !ok {
		t.Error("failed listen 2 stranded listen 1's notification subscription without a stream")
	}
}

func TestListenIDsOfAnotherTypeAreAnotherListen(t *testing.T) {
	api := &fakeAPI{}
	entered := make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/cards/") {
			close(entered)
			<-r.Context().Done()
			return
		}
		api.ServeHTTP(w, r)
	})
	live, in, lines, finished := edgeStdio(t, handler)
	edgeListen(t, in, 7, boardsURI)
	edgeWaitLine(t, lines, edgeAck)
	edgeListen(t, in, "7", notificationsURI, cardURIPrefix+uuid(1))
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("second listen did not reach its second URI")
	}
	if _, err := fmt.Fprintf(in, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":7,%s}}`+"\n", edgeMeta); err != nil {
		t.Fatal(err)
	}
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("cancellation did not finish")
	}
	time.Sleep(20 * time.Millisecond)
	live.mu.Lock()
	defer live.mu.Unlock()
	for sub := range live.subscribers {
		if sub.held[notificationsURI] != 1 {
			t.Errorf("ending numeric ID 7 released string ID \"7\" before acknowledgement: held=%v", sub.held)
		}
	}
}

func TestAListenKeepsAURIThatAnotherListenSharedAndEnded(t *testing.T) {
	live, in, lines, finished := edgeStdio(t, &fakeAPI{})
	edgeListen(t, in, 1, notificationsURI)
	edgeWaitLine(t, lines, edgeAck)
	edgeListen(t, in, 2, notificationsURI)
	edgeWaitLine(t, lines, edgeAck)
	if _, err := fmt.Fprintf(in, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":1,%s}}`+"\n", edgeMeta); err != nil {
		t.Fatal(err)
	}
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("cancellation did not finish")
	}
	live.mu.Lock()
	defer live.mu.Unlock()
	for sub := range live.subscribers {
		if _, ok := sub.pins[notificationsURI]; !ok {
			t.Error("ending listen 1 removed listen 2's still-active URI")
		}
	}
}

func TestAnUpdateAlreadyBeingSentRespectsAHoldThatComesLater(t *testing.T) {
	api := &fakeAPI{}
	pinEntered := make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/cards/") {
			close(pinEntered)
			<-r.Context().Done()
			return
		}
		api.ServeHTTP(w, r)
	})
	var block atomic.Bool
	flushEntered, resumeFlush := make(chan struct{}), make(chan struct{})
	live, in, lines, _ := edgeStdio(t, handler, func(next func(context.Context, string) error) func(context.Context, string) error {
		return func(ctx context.Context, uri string) error {
			if uri == boardsURI && block.CompareAndSwap(true, false) {
				close(flushEntered)
				select {
				case <-resumeFlush:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return next(ctx, uri)
		}
	})
	edgeListen(t, in, 1, boardsURI, notificationsURI)
	edgeWaitLine(t, lines, edgeAck)
	for range 2 {
		edgeWaitLine(t, lines, func(line string) bool { return strings.Contains(line, `"notifications/resources/updated"`) })
	}
	block.Store(true)
	live.wakeKind(liveBoards)
	live.wakeKind(liveNotifications)
	select {
	case <-flushEntered:
	case <-time.After(time.Second):
		t.Fatal("flush did not block")
	}
	// The new listen holds its URIs, which waits for the update that is being sent, and then
	// subscribes them: the card read hangs, so its acknowledgement is not written.
	edgeListen(t, in, 2, notificationsURI, cardURIPrefix+uuid(1))
	time.Sleep(100 * time.Millisecond)
	close(resumeFlush)
	select {
	case <-pinEntered:
	case <-time.After(time.Second):
		t.Fatal("new listen did not reach second URI")
	}
	quiet := time.After(700 * time.Millisecond)
	for {
		select {
		case line := <-lines:
			var parsed struct {
				Params struct {
					Meta map[string]any `json:"_meta"`
				} `json:"params"`
			}
			_ = json.Unmarshal([]byte(line), &parsed)
			if parsed.Params.Meta["io.modelcontextprotocol/subscriptionId"] == float64(2) {
				t.Fatalf("a message reached listen 2 before its acknowledgement: %s", line)
			}
		case <-quiet:
			return
		}
	}
}

func TestTheHoldTimeoutDoesNotRunDuringSlowSetup(t *testing.T) {
	old := liveAckTimeout
	liveAckTimeout = 350 * time.Millisecond
	t.Cleanup(func() { liveAckTimeout = old })
	api := &fakeAPI{}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/cards/") {
			select {
			case <-time.After(200 * time.Millisecond):
			case <-r.Context().Done():
				return
			}
		}
		api.ServeHTTP(w, r)
	})
	_, in, lines, _ := edgeStdio(t, handler)
	edgeListen(t, in, 1, cardURIPrefix+uuid(1), cardURIPrefix+uuid(2), cardURIPrefix+uuid(3))
	line := edgeWaitLine(t, lines, func(string) bool { return true })
	if !edgeAck(line) {
		t.Errorf("fallback raced a valid multi-URI setup: first output is %s", line)
	}
}

func TestARepeatedURIDoesNotStartTheHoldTimeoutDuringSetup(t *testing.T) {
	old := liveAckTimeout
	liveAckTimeout = 100 * time.Millisecond
	t.Cleanup(func() { liveAckTimeout = old })
	api := &fakeAPI{}
	var reads atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/cards/") && reads.Add(1) > 1 {
			select {
			case <-time.After(500 * time.Millisecond):
			case <-r.Context().Done():
				return
			}
		}
		api.ServeHTTP(w, r)
	})
	_, in, lines, _ := edgeStdio(t, handler)
	uri := cardURIPrefix + uuid(1)
	edgeListen(t, in, 1, uri, uri)
	first := edgeWaitLine(t, lines, func(string) bool { return true })
	if !edgeAck(first) {
		t.Errorf("update before acknowledgement during repeated URI setup: %s", first)
	}
}

func TestAStreamIsNotOpenedForASubscriptionThatWentWhileAnotherOpened(t *testing.T) {
	// Repeat to cover both map orders: board 2 must be examined after opening
	// board 3, not skipped before that opening starts.
	for attempt := 0; attempt < 32; attempt++ {
		ctx, cancel := context.WithCancel(t.Context())
		var moved atomic.Bool
		api := &fakeAPI{boardOf: func(card string) string {
			if card == uuid(1) && moved.Load() {
				return uuid(3)
			}
			return card
		}}
		entered, proceed := make(chan struct{}), make(chan struct{})
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == eventsPath && r.URL.Query().Get("board") == uuid(3) {
				close(entered)
				select {
				case <-proceed:
				case <-r.Context().Done():
					return
				}
			}
			api.ServeHTTP(w, r)
		})
		live := newLiveToken(ctx, NewInProcessClient(handler, "lanes_x"))
		sub := live.newSubscriber()
		sub.notify = func(context.Context, string) error { return nil }
		for _, uri := range []string{cardURIPrefix + uuid(1), cardURIPrefix + uuid(2)} {
			if err := live.subscribe(ctx, sub, uri); err != nil {
				cancel()
				t.Fatal(err)
			}
		}
		moved.Store(true)
		done := make(chan struct{})
		go func() {
			live.recheckCard(sub, cardURIPrefix+uuid(1))
			close(done)
		}()
		select {
		case <-entered:
		case <-time.After(time.Second):
			cancel()
			t.Fatal("moved card stream did not start opening")
		}
		live.unsubscribe(ctx, sub, cardURIPrefix+uuid(2))
		close(proceed)
		select {
		case <-done:
		case <-time.After(time.Second):
			cancel()
			t.Fatal("reconciliation did not finish")
		}
		live.mu.Lock()
		var leaked string
		for key, stream := range live.streams {
			if key == boardStreamKey(uuid(2)) && stream.ctx.Err() == nil {
				leaked = key
			}
		}
		live.mu.Unlock()
		cancel()
		if leaked != "" {
			t.Fatalf("ended subscription left unwanted stream %s alive", leaked)
		}
	}
}
