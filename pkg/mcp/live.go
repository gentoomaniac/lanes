package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Live updates: a subscriber of the MCP server hears of a change to a resource it subscribed to
// as a notifications/resources/updated that carries the URI and nothing else; it means "read
// this again". The changes come from the API's own event stream (GET /api/me/events), opened with
// the subscriber's token, so the stream has the rules of every other stream of the API (who may
// follow a board, when access ends, revocation) and nothing of them is rebuilt here.

const (
	// maxLiveURIs is how many URIs one subscriber may have subscribed.
	maxLiveURIs = 20
	// maxLiveBoards is how many distinct boards a token follows, one stream each.
	maxLiveBoards = 5
)

// The times below are variables so that the tests can shorten them.
var (
	// liveFlushWindow is how long changes are collected before the updates go out: a URI is
	// told at most once per window, however many events.
	liveFlushWindow = time.Second
	// liveWriteTimeout bounds one write to the client of `lanes mcp`: a client that stopped
	// reading ends the process instead of holding the updates for ever.
	liveWriteTimeout = 10 * time.Second
	// liveShutdownGrace is how long `lanes mcp` waits for its session to end after the live
	// updates failed, before it returns anyway.
	liveShutdownGrace = 5 * time.Second
	// liveOpenTimeout bounds the opening of a stream.
	liveOpenTimeout = 30 * time.Second
	// liveReconnectMin and liveReconnectMax are the backoff of a stream that ended.
	liveReconnectMin = time.Second
	liveReconnectMax = 30 * time.Second
	// liveSuspendedInterval is how often lanes://boards is told to be read again when the
	// API follows too many boards to say what changed (the web page reloads every 60 s).
	liveSuspendedInterval = time.Minute
	// liveRevalidateInterval is how often a token that holds subscriptions is checked, in case
	// no event told of its end.
	liveRevalidateInterval = time.Minute
	// liveRevalidateRetry is the wait before a check that could not tell is repeated.
	liveRevalidateRetry = 5 * time.Second
	// liveValidateTimeout bounds one check; the API has no deadline of its own.
	liveValidateTimeout = 10 * time.Second
)

var (
	errTokenInvalid      = errors.New("the Lanes token is no longer valid (revoked, expired or its account was deactivated)")
	errTokenUnchecked    = errors.New("Lanes could not tell whether the token is still valid, twice in a row")
	errTooManyLiveURIs   = &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "too many subscriptions: at most 20 resources can be subscribed at once"}
	errTooManyLiveBoards = &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "too many boards: updates can follow at most 5 boards at once"}
)

// liveToken holds the live state of one API token: its subscribers, the event streams that
// follow what they subscribed to, and the check that the token is still valid. Everything of the
// token ends together, so that a token that is gone leaves nothing behind.
type liveToken struct {
	// ctx ends everything of the token for good, with the process.
	ctx    context.Context
	client *Client

	// streamMu serializes changes to the set of open streams. It is taken before mu.
	streamMu sync.Mutex

	// mu guards everything below and the state of the subscribers.
	mu          sync.Mutex
	subscribers map[*liveSubscriber]struct{}
	streams     map[string]*liveStream
	// stopWatch ends the periodic check of the token; nil while the token holds nothing.
	stopWatch context.CancelFunc

	// onFatal, when set before the token is used, is called once when the token's live updates
	// cannot go on and the owner of the server has to end it: the token is gone, Lanes cannot say,
	// or the client does not read. failure is the first reason.
	onFatal func()
	failure error
	// hasFailed is closed when failure is set.
	hasFailed chan struct{}

	// beforeFlush, when set, runs at the start of every flush, which a
	// test uses to hold the updates back while a burst of changes happens.
	beforeFlush atomic.Pointer[func()]

	// dispatched counts the frames the streams delivered and handled, for the tests.
	dispatched atomic.Int64
}

func newLiveToken(ctx context.Context, client *Client) *liveToken {
	return &liveToken{
		ctx: ctx, client: client.readOnly(),
		subscribers: map[*liveSubscriber]struct{}{}, streams: map[string]*liveStream{},
		hasFailed: make(chan struct{}),
	}
}

// liveSubscriber is whoever hears of the changes: the stdio process, or one listen. It keeps the
// URIs it subscribed to and the set of those that changed since it was last told.
type liveSubscriber struct {
	token *liveToken
	// notify tells the subscriber that a resource changed.
	notify func(ctx context.Context, uri string) error

	// The fields below are guarded by token.mu.
	pins map[string]livePin
	// dirty are the URIs that changed and wait for the timer, final updates of ended
	// subscriptions among them.
	dirty map[string]struct{}
	// recheck are the card URIs whose card was reported deleted: it may have moved to another board.
	recheck map[string]struct{}
	// timer is armed by the first change after a flush; nil while nothing waits.
	timer *time.Timer
	// isSending is true while a flush sends, which re-arms the timer only when it is done, so
	// that a client that stopped reading stalls only itself.
	isSending bool
	isClosed  bool
}

func (t *liveToken) newSubscriber() *liveSubscriber {
	sub := &liveSubscriber{token: t, pins: map[string]livePin{}, dirty: map[string]struct{}{}, recheck: map[string]struct{}{}}
	t.mu.Lock()
	t.subscribers[sub] = struct{}{}
	t.mu.Unlock()
	return sub
}

// markDirty records that the resource changed. Callers hold token.mu.
func (s *liveSubscriber) markDirty(uri string) {
	s.dirty[uri] = struct{}{}
	s.arm()
}

// arm starts the timer unless it runs or a flush is sending. Callers hold token.mu.
func (s *liveSubscriber) arm() {
	if s.timer == nil && !s.isSending && !s.isClosed {
		s.timer = time.AfterFunc(liveFlushWindow, s.flush)
	}
}

// flush sends one update for each changed URI, then reads again the cards that were reported
// deleted, and re-arms the timer if something changed meanwhile.
func (s *liveSubscriber) flush() {
	t := s.token
	if hold := t.beforeFlush.Load(); hold != nil {
		(*hold)()
	}
	t.mu.Lock()
	s.timer = nil
	if s.isClosed {
		t.mu.Unlock()
		return
	}
	uris := slices.Sorted(maps.Keys(s.dirty))
	clear(s.dirty)
	rechecks := s.recheck
	s.recheck = map[string]struct{}{}
	s.isSending = true
	t.mu.Unlock()

	for _, uri := range uris {
		// A subscriber that cannot be told is dropped: nothing is left to repair. (stdio cannot
		// fail here, the SDK swallows the error; its writes are bounded and fail the token.)
		if err := s.notify(t.ctx, uri); err != nil {
			t.drop(s)
			return
		}
	}
	for uri := range rechecks {
		t.recheckCard(s, uri)
	}

	t.mu.Lock()
	s.isSending = false
	if len(s.dirty) > 0 || len(s.recheck) > 0 {
		s.arm()
	}
	t.mu.Unlock()
}

// subscribe makes the subscriber follow the resource, which it must be allowed to read, and
// opens the streams that need. It also marks the resource changed: the update that follows
// after the window, never inline, tells the client what happened since its own read.
func (t *liveToken) subscribe(ctx context.Context, sub *liveSubscriber, uri string) error {
	ctx, cancel := context.WithTimeout(ctx, toolTimeout)
	defer cancel()
	pin, err := pinResource(ctx, t.client, uri)
	if err != nil {
		return err
	}

	t.streamMu.Lock()
	defer t.streamMu.Unlock()
	t.mu.Lock()
	// Nothing new is accepted once the token's updates ended: a late subscription would park in
	// a server that is shutting down.
	if sub.isClosed || t.failure != nil || t.ctx.Err() != nil {
		t.mu.Unlock()
		return errors.New("live updates have ended")
	}
	if err := t.setPinLocked(sub, uri, pin); err != nil {
		t.mu.Unlock()
		return err
	}
	t.syncWatchLocked()
	t.mu.Unlock()

	if err := t.reconcileLocked(true); err != nil {
		t.mu.Lock()
		t.removePinLocked(sub, uri)
		t.syncWatchLocked()
		t.mu.Unlock()
		_ = t.reconcileLocked(false)
		return err
	}
	// Only now, with the streams open: the window starts when the SDK is about to register the
	// subscription, which a notification sent before it would miss.
	t.mu.Lock()
	if _, isStillSubscribed := sub.pins[uri]; isStillSubscribed {
		sub.markDirty(uri)
	}
	t.mu.Unlock()
	return nil
}

// unsubscribe ends the subscription; one that does not exist is ended as well.
func (t *liveToken) unsubscribe(sub *liveSubscriber, uri string) {
	t.mu.Lock()
	t.removePinLocked(sub, uri)
	t.syncWatchLocked()
	t.mu.Unlock()
	t.reconcile()
}

// setPinLocked stores the pin of a URI unless that is over a cap. Callers hold token.mu.
func (t *liveToken) setPinLocked(sub *liveSubscriber, uri string, pin livePin) error {
	old, wasSubscribed := sub.pins[uri]
	if !wasSubscribed && len(sub.pins) >= maxLiveURIs {
		return errTooManyLiveURIs
	}
	sub.pins[uri] = pin
	if len(t.wantedStreamsLocked().boards) > maxLiveBoards {
		if wasSubscribed {
			sub.pins[uri] = old
		} else {
			delete(sub.pins, uri)
		}
		return errTooManyLiveBoards
	}
	return nil
}

// removePinLocked forgets the subscription without a last update. Callers hold token.mu.
func (t *liveToken) removePinLocked(sub *liveSubscriber, uri string) {
	delete(sub.pins, uri)
	delete(sub.dirty, uri)
	delete(sub.recheck, uri)
}

// endPins gives every subscription that matches a last update ("read it again, it is not what it
// was") and drops it: the subscriber learns of the end by that update and by what the read says.
func (t *liveToken) endPins(matches func(livePin) bool) {
	t.mu.Lock()
	for sub := range t.subscribers {
		for uri, pin := range sub.pins {
			if matches(pin) {
				delete(sub.pins, uri)
				delete(sub.recheck, uri)
				sub.markDirty(uri)
			}
		}
	}
	t.syncWatchLocked()
	t.mu.Unlock()
	t.reconcile()
}

// closeAll ends everything of the token because of reason: every subscription gets its last
// update and the streams stop. The owner of the server is told with onFatal, because a modern
// client's subscription outlives what the server drops and the client would never learn it ended.
func (t *liveToken) closeAll(reason error) {
	t.fail(reason) // first: from now on subscribe refuses, so nothing is added behind endPins
	t.endPins(func(livePin) bool { return true })
}

// fail records why the live updates of the token cannot go on, and calls onFatal, once.
func (t *liveToken) fail(reason error) {
	t.mu.Lock()
	isFirst := t.failure == nil
	if isFirst {
		t.failure = reason
		close(t.hasFailed)
	}
	t.mu.Unlock()
	if isFirst && t.onFatal != nil {
		t.onFatal()
	}
}

// failed is the first reason the live updates of the token ended, nil while they did not.
func (t *liveToken) failed() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.failure
}

// drop forgets everything of a subscriber that cannot be told anything any more.
func (t *liveToken) drop(sub *liveSubscriber) {
	t.mu.Lock()
	sub.isClosed = true
	if sub.timer != nil {
		sub.timer.Stop()
		sub.timer = nil
	}
	clear(sub.pins)
	clear(sub.dirty)
	clear(sub.recheck)
	delete(t.subscribers, sub)
	t.syncWatchLocked()
	t.mu.Unlock()
	t.reconcile()
}

// recheckCard reads a card again after it was reported deleted. Moving a card out of the inbox
// reports it deleted on the inbox board although it lives on, on the board it was moved to: the
// subscription follows it there. A card that is gone, or one that cannot be followed, ends its
// subscription; the update that came with the report was the last. A read that failed is tried
// again in the next window.
func (t *liveToken) recheckCard(sub *liveSubscriber, uri string) {
	t.mu.Lock()
	pin, isSubscribed := sub.pins[uri]
	t.mu.Unlock()
	if !isSubscribed || pin.kind != liveCard {
		return
	}
	ctx, cancel := context.WithTimeout(t.ctx, toolTimeout)
	card, err := t.client.card(ctx, pin.cardID)
	cancel()

	var apiErr *APIError
	t.streamMu.Lock()
	defer t.streamMu.Unlock()
	t.mu.Lock()
	switch {
	case t.ctx.Err() != nil || sub.pins[uri] != pin:
		// Stopping, or unsubscribed or changed while the card was read.
	case errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound:
		t.removePinLocked(sub, uri)
	case err != nil:
		sub.recheck[uri] = struct{}{}
	default:
		pin.boardID = card.BoardID
		if t.setPinLocked(sub, uri, pin) != nil {
			t.removePinLocked(sub, uri)
		} else {
			sub.markDirty(uri) // what happened on the way is not known
		}
	}
	t.syncWatchLocked()
	t.mu.Unlock()
	_ = t.reconcileLocked(false)
}

// liveStream is one event stream of the token and the loop that keeps it open.
type liveStream struct {
	// boardID is the board the stream follows; empty for the user's own stream.
	boardID string
	query   url.Values
	ctx     context.Context
	cancel  context.CancelFunc
}

// wantedStreams is the set of streams the subscriptions need.
type wantedStreams struct {
	boards map[string]struct{}
	// user is the query of the user's own stream, nil when no such stream is needed. It is
	// needed for lanes://boards (an overview stream) and, when no board stream exists to carry
	// them, for the notifications.
	user url.Values
}

func (t *liveToken) wantedStreamsLocked() wantedStreams {
	wanted := wantedStreams{boards: map[string]struct{}{}}
	hasBoards, hasNotifications := false, false
	for sub := range t.subscribers {
		for _, pin := range sub.pins {
			switch pin.kind {
			case liveBoards:
				hasBoards = true
			case liveNotifications:
				hasNotifications = true
			default:
				wanted.boards[pin.boardID] = struct{}{}
			}
		}
	}
	switch {
	case hasBoards:
		wanted.user = url.Values{"overview": {"boards"}}
	case hasNotifications && len(wanted.boards) == 0:
		wanted.user = url.Values{}
	}
	return wanted
}

const userStreamKey = "user"

func boardStreamKey(boardID string) string { return "board:" + boardID }

// reconcile opens the streams the subscriptions need and closes those they do not. A stream that
// cannot be opened is tried again by its own loop.
func (t *liveToken) reconcile() {
	t.streamMu.Lock()
	defer t.streamMu.Unlock()
	_ = t.reconcileLocked(false)
}

// reconcileLocked is reconcile for callers that hold streamMu. When isStrict, the first stream
// that cannot be opened is the error, and its loop is not started.
func (t *liveToken) reconcileLocked(isStrict bool) error {
	t.mu.Lock()
	wanted := t.wantedStreamsLocked()
	isWanted := map[string]url.Values{}
	if wanted.user != nil {
		isWanted[userStreamKey] = wanted.user
	}
	for boardID := range wanted.boards {
		isWanted[boardStreamKey(boardID)] = nil
	}
	for key, stream := range t.streams {
		// A user stream of the other kind (with or without the overview) is replaced.
		if query, ok := isWanted[key]; !ok || (key == userStreamKey && query.Encode() != stream.query.Encode()) {
			stream.cancel()
			delete(t.streams, key)
		}
	}
	t.mu.Unlock()
	if t.ctx.Err() != nil {
		return nil
	}

	for key, query := range isWanted {
		t.mu.Lock()
		_, isOpen := t.streams[key]
		t.mu.Unlock()
		if isOpen {
			continue
		}
		stream := &liveStream{query: query}
		if key != userStreamKey {
			stream.boardID = key[len("board:"):]
			stream.query = url.Values{"board": {stream.boardID}}
		}
		stream.ctx, stream.cancel = context.WithCancel(t.ctx)
		first, err := t.open(stream)
		if err != nil && isStrict {
			stream.cancel()
			return err
		}
		t.mu.Lock()
		t.streams[key] = stream
		t.mu.Unlock()
		go t.follow(stream, first)
	}
	return nil
}

// open opens the stream, within liveOpenTimeout.
func (t *liveToken) open(stream *liveStream) (*eventStream, error) {
	ctx, cancel := context.WithCancel(stream.ctx)
	watchdog := time.AfterFunc(liveOpenTimeout, cancel)
	events, err := t.client.openEvents(ctx, stream.query)
	watchdog.Stop()
	if err != nil {
		cancel()
		return nil, err
	}
	// Closing the stream releases this context too, so that reconnects leave nothing behind.
	closeEvents := events.cancel
	events.cancel = func() {
		closeEvents()
		cancel()
	}
	return events, nil
}

// follow reads the frames of the stream and, when it ends while it is still wanted, opens it
// again with backoff. A reopened stream missed what happened meanwhile, so every subscription
// gets an update. first is nil when the first opening failed.
func (t *liveToken) follow(stream *liveStream, first *eventStream) {
	events := first
	for {
		if events != nil {
			t.consume(stream, events)
			events.Close()
		}
		if stream.ctx.Err() != nil {
			return
		}
		if events = t.reopen(stream); events == nil {
			return
		}
		t.markAllDirty()
	}
}

// reopen opens the stream again, waiting longer after each failure. A refusal because the token
// is no longer valid ends everything of the token, one because the board is not readable any
// more ends what follows the board. It returns nil when the stream is not wanted any more.
func (t *liveToken) reopen(stream *liveStream) *eventStream {
	backoff := liveReconnectMin
	for {
		select {
		case <-stream.ctx.Done():
			return nil
		case <-time.After(backoff):
		}
		events, err := t.open(stream)
		var apiErr *APIError
		switch {
		case err == nil:
			return events
		case errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized:
			t.closeAll(errTokenInvalid)
			return nil
		case errors.As(err, &apiErr) && (apiErr.Status == http.StatusNotFound || apiErr.Status == http.StatusForbidden) && stream.boardID != "":
			// The board was lost while the stream was down, which no frame told.
			t.endPins(func(pin livePin) bool { return pin.boardID == stream.boardID })
			return nil
		}
		backoff = min(backoff*2, liveReconnectMax)
	}
}

func (t *liveToken) markAllDirty() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for sub := range t.subscribers {
		for uri := range sub.pins {
			sub.markDirty(uri)
		}
	}
}

// consume hands the frames of the stream to the subscribers until it ends.
func (t *liveToken) consume(stream *liveStream, events *eventStream) {
	// stopTicks ends the updates on a timer, which run while this stream says it is suspended.
	var stopTicks chan struct{}
	defer func() {
		if stopTicks != nil {
			close(stopTicks)
		}
	}()
	for frame := range events.Frames {
		switch frame.Name {
		case "board":
			var e boardEvent
			if json.Unmarshal(frame.Data, &e) == nil {
				t.wakeBoard(e)
			}
		case "access":
			// The stream knows which board it follows; the frame is only told that access ended.
			t.endPins(func(pin livePin) bool { return stream.boardID != "" && pin.boardID == stream.boardID })
		case "overview":
			var overview struct {
				IsSuspended bool `json:"suspended"`
			}
			if json.Unmarshal(frame.Data, &overview) != nil {
				break
			}
			t.wakeKind(liveBoards)
			switch {
			case overview.IsSuspended && stopTicks == nil:
				stopTicks = make(chan struct{})
				go t.tickBoards(stream.ctx, stopTicks)
			case !overview.IsSuspended && stopTicks != nil:
				close(stopTicks)
				stopTicks = nil
			}
		case "notification":
			t.wakeKind(liveNotifications)
		}
		// Counted once the frame has woken its subscribers, so a test that waits for the
		// count knows the changes are marked.
		t.dispatched.Add(1)
	}
}

func (t *liveToken) wakeBoard(e boardEvent) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for sub := range t.subscribers {
		for uri, pin := range sub.pins {
			if !pin.isWokenBy(e) {
				continue
			}
			sub.markDirty(uri)
			if pin.kind == liveCard && e.Type == "card.deleted" {
				sub.recheck[uri] = struct{}{}
			}
		}
	}
}

func (t *liveToken) wakeKind(kind liveKind) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for sub := range t.subscribers {
		for uri, pin := range sub.pins {
			if pin.kind == kind {
				sub.markDirty(uri)
			}
		}
	}
}

// tickBoards tells the subscribers of lanes://boards to read again every liveSuspendedInterval,
// for as long as the API cannot say what changed.
func (t *liveToken) tickBoards(ctx context.Context, stop <-chan struct{}) {
	ticker := time.NewTicker(liveSuspendedInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-stop:
			return
		case <-ticker.C:
			t.wakeKind(liveBoards)
		}
	}
}

// syncWatchLocked starts the periodic check of the token when it holds a subscription and stops
// it when it holds none. Callers hold token.mu.
func (t *liveToken) syncWatchLocked() {
	holdsSomething := false
	for sub := range t.subscribers {
		holdsSomething = holdsSomething || len(sub.pins) > 0
	}
	switch {
	case holdsSomething && t.stopWatch == nil && t.ctx.Err() == nil:
		var ctx context.Context
		ctx, t.stopWatch = context.WithCancel(t.ctx)
		go t.watch(ctx)
	case !holdsSomething && t.stopWatch != nil:
		t.stopWatch()
		t.stopWatch = nil
	}
}

// watch checks the token every liveRevalidateInterval, which is how the end of a token is noticed
// when no event told of it (a subscription that has no stream yet, a stream the API lost).
func (t *liveToken) watch(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(liveRevalidateInterval):
		}
		if reason := t.checkToken(ctx); reason != nil && ctx.Err() == nil {
			t.closeAll(reason)
			return
		}
	}
}

// checkToken asks the API whether the token is valid and returns why not, nil when it is. A
// check that could not tell (a refusal to answer, an error, a timeout) is repeated once; two in
// a row count as not valid, so that an API that cannot be reached ends the subscriptions
// instead of leaving them open.
func (t *liveToken) checkToken(ctx context.Context) error {
	for attempt := range 2 {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(liveRevalidateRetry):
			}
		}
		checkCtx, cancel := context.WithTimeout(ctx, liveValidateTimeout)
		err := t.client.get(checkCtx, "/api/me", nil, nil)
		cancel()
		var apiErr *APIError
		switch {
		case err == nil || ctx.Err() != nil:
			return nil
		case errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized:
			return errTokenInvalid
		}
	}
	return errTokenUnchecked
}

// liveInstructions are the instructions of the server that offers live updates: the stdio
// server and /mcp/live. /mcp keeps its own, which no client of it has seen change.
const liveInstructions = instructions + `
Live updates: you can subscribe to lanes://board/{id or slug}, lanes://card/{id or reference},
lanes://inbox, lanes://boards and lanes://notifications. A subscribed resource sends an update when it
changes, at most once a second and once right after you subscribe. An update carries only the URI and
means: read it again. So subscribe first, then read the resource when its update arrives.`

// newStdioServer returns the server of `lanes mcp`: the server of /mcp with live updates for the
// one client that talks to it. It serves every protocol version (supportedVersions, which only
// the tests set, narrows them), one session, so that Server.ResourceUpdated reaches only that
// client. onFatal is called when the live updates cannot go on (see liveToken.onFatal).
func newStdioServer(ctx context.Context, client *Client, supportedVersions []string, onFatal func()) (*mcp.Server, *liveToken) {
	live := newLiveToken(ctx, client)
	live.onFatal = onFatal
	sub := live.newSubscriber()
	options := liveOptions(
		func(ctx context.Context, req *mcp.SubscribeRequest) error {
			return live.subscribe(ctx, sub, req.Params.URI)
		},
		func(_ context.Context, req *mcp.UnsubscribeRequest) error {
			live.unsubscribe(sub, req.Params.URI)
			return nil
		})
	options.SupportedProtocolVersions = supportedVersions
	server := newServer(FixedClient(client), options)
	sub.notify = func(ctx context.Context, uri string) error {
		return server.ResourceUpdated(ctx, &mcp.ResourceUpdatedNotificationParams{URI: uri})
	}
	return server, live
}

// liveOptions are the options of a server that offers live updates. Its capabilities say that no
// list changes: nothing in the lists of tools, prompts and resources depends on data, and a
// client's listen for list changes would otherwise be held open for nothing.
func liveOptions(subscribe func(context.Context, *mcp.SubscribeRequest) error, unsubscribe func(context.Context, *mcp.UnsubscribeRequest) error) *mcp.ServerOptions {
	return &mcp.ServerOptions{
		Instructions:       liveInstructions,
		SubscribeHandler:   subscribe,
		UnsubscribeHandler: unsubscribe,
		Capabilities: &mcp.ServerCapabilities{
			Logging:   &mcp.LoggingCapabilities{},
			Tools:     &mcp.ToolCapabilities{},
			Prompts:   &mcp.PromptCapabilities{},
			Resources: &mcp.ResourceCapabilities{},
		},
	}
}
