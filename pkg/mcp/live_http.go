package mcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// /mcp/live serves the tools like /mcp and, for clients that speak MCP 2026-07-28 or later, live
// updates: a subscriptions/listen is a POST whose answer stays open and carries the updates (see
// live.go). It is stateless like /mcp: a listen is a temporary session of its own, and nothing is
// kept for a client between requests. Older protocols would need sessions, which this endpoint
// does not create, so they are refused here and served by /mcp (polling) and `lanes mcp` (live
// updates).

const (
	// minLiveProtocolVersion is the first protocol with subscriptions/listen. The versions are
	// dates, which sort as strings.
	minLiveProtocolVersion = "2026-07-28"
	listenMethod           = "subscriptions/listen"

	// The caps on what is held for the clients of /mcp/live, counted when a listen is admitted.
	maxLiveListensPerToken = 30
	maxLiveListensPerUser  = 60
	maxLiveListens         = 400
	// maxLiveFeeds is how many tokens hold something at once: at most 1,200 of the hub's 5,000 streams.
	maxLiveFeeds = 200
)

var (
	errTooManyTokenListens  = errors.New("too many open live updates for this token: at most 30")
	errTooManyUserListens   = errors.New("too many open live updates for this user: at most 60 over all tokens")
	errTooManyServerListens = errors.New("this server holds too many live updates, try again later")
	errStreamBroken         = errors.New("the client did not take the live updates")
)

// liveRegistry holds what /mcp/live keeps: one liveFeed for each token that has a listen open, and
// the counts the caps are checked against.
type liveRegistry struct {
	api http.Handler

	// mu guards everything below and the listens of every feed.
	mu          sync.Mutex
	feeds       map[[sha256.Size]byte]*liveFeed
	userListens map[string]int
	listens     int
}

// liveFeed is the live state of one token: its listens, and the liveToken that follows what they
// subscribed to. It lasts as long as the token has a listen, and ends with everything of the token.
type liveFeed struct {
	key    [sha256.Size]byte
	userID string
	token  *liveToken
	// cancel ends the feed's context, and with it its streams and its check of the token.
	cancel  context.CancelFunc
	listens map[*liveListen]struct{}
}

// liveListen is one held subscriptions/listen request.
type liveListen struct {
	feed *liveFeed
	sub  *liveSubscriber
	// cancel ends the request, which ends the listen.
	cancel context.CancelFunc
	// hold keeps the updates back until the acknowledgement; set before the SDK runs.
	hold *liveHold
	// hasNotifier makes the subscriber find its way to the client once, with the first subscription.
	hasNotifier sync.Once
}

func newLiveRegistry(api http.Handler) *liveRegistry {
	return &liveRegistry{api: api, feeds: map[[sha256.Size]byte]*liveFeed{}, userListens: map[string]int{}}
}

// admit counts a new listen of the token against the caps and returns it, or why it is refused.
// A refusal changes nothing.
func (reg *liveRegistry) admit(token, userID, clientAddress string, cancel context.CancelFunc) (*liveListen, error) {
	key := sha256.Sum256([]byte(token))
	reg.mu.Lock()
	defer reg.mu.Unlock()
	feed := reg.feeds[key]
	switch {
	case feed != nil && len(feed.listens) >= maxLiveListensPerToken:
		return nil, errTooManyTokenListens
	case reg.userListens[userID] >= maxLiveListensPerUser:
		return nil, errTooManyUserListens
	case reg.listens >= maxLiveListens, feed == nil && len(reg.feeds) >= maxLiveFeeds:
		return nil, errTooManyServerListens
	}
	if feed == nil {
		// The feed outlives the request that made it, so its context has the address of that
		// caller and nothing else of the request.
		ctx, cancelFeed := context.WithCancel(context.WithValue(context.Background(), clientAddressKey{}, clientAddress))
		feed = &liveFeed{
			key: key, userID: userID, cancel: cancelFeed, listens: map[*liveListen]struct{}{},
			token: newLiveToken(ctx, NewInProcessClient(reg.api, token)),
		}
		feed.token.onFatal = func() { reg.fail(feed) }
		feed.token.endsWithStreams = true
		reg.feeds[key] = feed
	}
	l := &liveListen{feed: feed, sub: feed.token.newSubscriber(), cancel: cancel}
	l.sub.onEmpty = cancel
	feed.listens[l] = struct{}{}
	reg.userListens[userID]++
	reg.listens++
	return l, nil
}

// release gives back the slot of a listen whose request has ended, and ends the feed with its last
// listen.
func (reg *liveRegistry) release(l *liveListen) {
	feed := l.feed
	feed.token.drop(l.sub)
	reg.mu.Lock()
	delete(feed.listens, l)
	reg.listens--
	if reg.userListens[feed.userID]--; reg.userListens[feed.userID] == 0 {
		delete(reg.userListens, feed.userID)
	}
	isLast := len(feed.listens) == 0
	if isLast && reg.feeds[feed.key] == feed {
		delete(reg.feeds, feed.key)
	}
	reg.mu.Unlock()
	if isLast {
		feed.cancel()
	}
}

// fail ends everything of the token: its token is no longer valid, or Lanes could not say. The
// listens end now, and a new one starts a feed of its own, which the token check lets in or not.
func (reg *liveRegistry) fail(feed *liveFeed) {
	reg.mu.Lock()
	if reg.feeds[feed.key] == feed {
		delete(reg.feeds, feed.key)
	}
	listens := slices.Collect(maps.Keys(feed.listens))
	reg.mu.Unlock()
	feed.cancel()
	for _, l := range listens {
		l.cancel()
	}
}

type liveListenKey struct{}

// liveHandler is the handler of /mcp/live.
type liveHandler struct {
	api           http.Handler
	timeout       time.Duration
	clientAddress func(*http.Request) string
	registry      *liveRegistry
	// mcpHandler serves the listens, requests serves every other request like /mcp does.
	mcpHandler http.Handler
	requests   http.Handler
}

// NewLiveHTTPHandler serves the tools of /mcp, and live updates to the clients that speak MCP
// 2026-07-28 or later, for /mcp/live. It is NewHTTPHandler with a second server (the one with
// subscriptions) and the admission of listens; the token check, the body cap and the address
// of the caller are the same. It hides the type of newLiveHandler, which the tests look into.
func NewLiveHTTPHandler(api http.Handler, timeout time.Duration, clientAddress func(*http.Request) string) http.Handler {
	return newLiveHandler(api, timeout, clientAddress)
}

func newLiveHandler(api http.Handler, timeout time.Duration, clientAddress func(*http.Request) string) *liveHandler {
	h := &liveHandler{api: api, timeout: timeout, clientAddress: clientAddress, registry: newLiveRegistry(api)}
	server := newServer(bearerClient(api), liveOptions(subscribeInListen, unsubscribeInListen))
	h.mcpHandler = newStatelessHandler(server)
	h.requests = newRequestHandler(api, timeout, clientAddress, h.mcpHandler)
	return h
}

// ServeHTTP lets in only what the SDK can serve statelessly and safely: POST with the protocol
// the live updates exist in. For that protocol the SDK requires Mcp-Method and checks it against
// the body, so a listen is recognised by its header.
func (h *liveHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method != http.MethodPost:
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
	case r.Header.Get("Mcp-Protocol-Version") < minLiveProtocolVersion:
		http.Error(w, "this endpoint needs MCP "+minLiveProtocolVersion+" or later; use /mcp, or `lanes mcp` for live updates", http.StatusBadRequest)
	case r.Header.Get("Mcp-Method") == listenMethod:
		h.serveListen(w, r)
	default:
		h.requests.ServeHTTP(w, r)
	}
}

// serveListen holds a subscriptions/listen until the client leaves, its last subscription is gone,
// the token ends or a write to the client fails. Unlike other requests it has no timeout: the
// body is read under one, and the response is bounded by a deadline on every write.
func (h *liveHandler) serveListen(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
	address := h.clientAddress(r)
	r = r.WithContext(context.WithValue(r.Context(), clientAddressKey{}, address))

	checkCtx, cancelCheck := context.WithTimeout(r.Context(), h.timeout)
	var me struct {
		ID string `json:"id"`
	}
	token, ok := authenticate(w, r.WithContext(checkCtx), h.api, &me)
	cancelCheck()
	if !ok {
		return
	}

	// The body is read here, under a deadline, because the deadline must be gone for the long answer.
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(h.timeout))
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			http.Error(w, "request body is too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "the request body could not be read", http.StatusBadRequest)
		}
		return
	}
	_ = controller.SetReadDeadline(time.Time{})
	r.Body = io.NopCloser(bytes.NewReader(body))

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	listen, err := h.registry.admit(token, me.ID, address, cancel)
	if err != nil {
		http.Error(w, err.Error(), http.StatusTooManyRequests)
		return
	}
	defer h.registry.release(listen)

	ctx = context.WithValue(ctx, liveListenKey{}, listen)
	// The updates of the URIs wait for the acknowledgement, which the SDK sends after subscribing
	// the last of them.
	var asked struct {
		Params struct {
			Notifications struct {
				ResourceSubscriptions []string `json:"resourceSubscriptions"`
			} `json:"notifications"`
		} `json:"params"`
	}
	_ = json.Unmarshal(body, &asked) // a body the SDK refuses holds nothing
	listen.hold = listen.feed.token.hold(listen.sub, asked.Params.Notifications.ResourceSubscriptions)
	defer listen.hold.release()
	out := &deadlineWriter{ResponseWriter: w, controller: controller, onFailure: cancel, onAcknowledged: listen.hold.release}
	h.mcpHandler.ServeHTTP(out, r.WithContext(ctx))
}

func listenOf(ctx context.Context) (*liveListen, error) {
	listen, ok := ctx.Value(liveListenKey{}).(*liveListen)
	if !ok {
		return nil, errors.New("resources can be subscribed only with subscriptions/listen")
	}
	return listen, nil
}

// subscribeInListen is the SubscribeHandler of the live server. The SDK hands it only the
// listen's context, which carries the listen the dispatcher admitted.
func subscribeInListen(ctx context.Context, req *mcp.SubscribeRequest) error {
	listen, err := listenOf(ctx)
	if err != nil {
		return err
	}
	listen.hasNotifier.Do(func() {
		listen.sub.notify = func(ctx context.Context, uri string) error {
			err := req.Session.NotifyResourceUpdated(ctx, &mcp.ResourceUpdatedNotificationParams{URI: uri})
			if err != nil {
				listen.cancel()
			}
			return err
		}
	})
	if err := listen.feed.token.subscribe(ctx, listen.sub, req.Params.URI); err != nil {
		return err
	}
	listen.hold.subscribed(req.Params.URI)
	return nil
}

func unsubscribeInListen(ctx context.Context, req *mcp.UnsubscribeRequest) error {
	listen, err := listenOf(ctx)
	if err != nil {
		return err
	}
	listen.feed.token.unsubscribe(ctx, listen.sub, req.Params.URI)
	return nil
}

// deadlineWriter gives every write and flush to the client liveWriteTimeout. The SDK writes
// without a deadline, so a client that stopped reading would hold the listen, and the shutdown that
// waits for it, until TCP gives up. A write that fails or does not finish may have left half a
// message, so it is the end of the stream: every later write fails and onFailure ends the listen.
type deadlineWriter struct {
	http.ResponseWriter
	controller *http.ResponseController
	onFailure  func()
	// onAcknowledged is called once the acknowledgement of the listen was written, and so is in
	// front of every update; nil when the writer does not carry a listen.
	onAcknowledged func()
	isAcknowledged atomic.Bool
	isBroken       atomic.Bool
}

func (d *deadlineWriter) Write(data []byte) (int, error) {
	if d.isBroken.Load() {
		return 0, errStreamBroken
	}
	_ = d.controller.SetWriteDeadline(time.Now().Add(liveWriteTimeout))
	n, err := d.ResponseWriter.Write(data)
	_ = d.controller.SetWriteDeadline(time.Time{})
	if err != nil || n < len(data) {
		d.fail()
		if err == nil {
			err = io.ErrShortWrite
		}
		return n, err
	}
	if d.onAcknowledged != nil && !d.isAcknowledged.Load() && bytes.Contains(data, acknowledgedMarker) {
		if d.isAcknowledged.CompareAndSwap(false, true) {
			d.onAcknowledged()
		}
	}
	return n, nil
}

func (d *deadlineWriter) Flush() {
	if d.isBroken.Load() {
		return
	}
	_ = d.controller.SetWriteDeadline(time.Now().Add(liveWriteTimeout))
	err := d.controller.Flush()
	_ = d.controller.SetWriteDeadline(time.Time{})
	if err != nil && !errors.Is(err, http.ErrNotSupported) {
		d.fail()
	}
}

func (d *deadlineWriter) fail() {
	if d.isBroken.CompareAndSwap(false, true) {
		d.onFailure()
	}
}

func (d *deadlineWriter) Unwrap() http.ResponseWriter { return d.ResponseWriter }
