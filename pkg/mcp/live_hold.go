package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The protocol wants the acknowledgement of a subscriptions/listen before any update. The SDK
// subscribes the listen's URIs one after the other and acknowledges after the last, so an update
// that is ready sooner has to wait: while a listen is not acknowledged, its URIs are held, and
// the updates of a held URI stay in the subscriber's dirty set until the hold is released.

// listenKey tells listens apart: the id of the request that opened it, typed as in JSON-RPC, where
// the number 7 and the string "7" are two ids. The zero key is the owner of a subscription that
// has no listen of its own (a subscriber of one listen, or resources/subscribe).
type listenKey struct {
	isString bool
	text     string
}

// listenKeyOfID is the key of a request id as the SDK holds it (an int64 or a string).
func listenKeyOfID(id any) listenKey {
	if text, isString := id.(string); isString {
		return listenKey{isString: true, text: text}
	}
	number, _ := id.(int64)
	return listenKey{text: strconv.FormatInt(number, 10)}
}

// listenCtx is what the stdio server puts into the context of a listen's requests: who the
// listen is, and its hold when the output is watched.
type listenCtx struct {
	key  listenKey
	hold *liveHold
}

type listenCtxKey struct{}

func ownerOf(ctx context.Context) listenKey {
	if l, ok := ctx.Value(listenCtxKey{}).(*listenCtx); ok {
		return l.key
	}
	return listenKey{}
}

func holdOf(ctx context.Context) *liveHold {
	if l, ok := ctx.Value(listenCtxKey{}).(*listenCtx); ok {
		return l.hold
	}
	return nil
}

// liveHold is the hold of one listen on the updates of its URIs.
type liveHold struct {
	token *liveToken
	sub   *liveSubscriber
	uris  []string

	mu sync.Mutex
	// unsubscribed counts, for each URI, the entries of the listen's list that the SDK has not
	// subscribed yet: it subscribes every entry, a repeated URI twice.
	unsubscribed map[string]int
	// timer is the net under the hold, started with the subscription of the last URI.
	timer      *time.Timer
	isReleased bool
}

// hold keeps the updates of the URIs of a listen back until the hold is released: when the
// listen's acknowledgement was written, when the listen ended, or liveAckTimeout after its last
// URI was subscribed. Call it before the first URI is subscribed.
func (t *liveToken) hold(sub *liveSubscriber, uris []string) *liveHold {
	h := &liveHold{token: t, sub: sub, unsubscribed: map[string]int{}}
	for _, uri := range uris {
		if h.unsubscribed[uri]++; h.unsubscribed[uri] == 1 {
			h.uris = append(h.uris, uri)
		}
	}
	// Waiting for an update that is being delivered makes sure the hold is seen by every later one.
	// The wait is one delivery: a listen's own subscriber has none yet, and the stdio subscriber's
	// writes end at liveWriteTimeout or the output is broken for good and ends the process.
	sub.deliverMu.Lock()
	defer sub.deliverMu.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, uri := range h.uris {
		sub.held[uri]++
	}
	return h
}

// subscribed notes that the SDK has subscribed an entry of the list. With the last one the
// acknowledgement is about to be written, and the hold gets its time limit.
func (h *liveHold) subscribed(uri string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.unsubscribed[uri]--; h.unsubscribed[uri] <= 0 {
		delete(h.unsubscribed, uri)
	}
	if len(h.unsubscribed) == 0 && h.timer == nil && !h.isReleased {
		h.timer = time.AfterFunc(liveAckTimeout, h.release)
	}
}

// release lets the updates of the listen's URIs through, and tells what changed meanwhile. It may
// be called any number of times.
func (h *liveHold) release() {
	h.mu.Lock()
	if h.isReleased {
		h.mu.Unlock()
		return
	}
	h.isReleased = true
	if h.timer != nil {
		h.timer.Stop()
	}
	h.mu.Unlock()

	t, sub := h.token, h.sub
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, uri := range h.uris {
		if sub.held[uri]--; sub.held[uri] <= 0 {
			delete(sub.held, uri)
		}
	}
	if sub.hasSendableLocked() {
		sub.arm()
	}
}

// tagListens is the receiving middleware of the stdio server. It tells the handlers of a
// subscriptions/listen which listen they work for, so that a subscription lives as long as any
// listen that asked for it; and, once gateListens was called, it holds the listen's URIs back.
func (t *liveToken) tagListens(sub *liveSubscriber) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			params, isListen := req.GetParams().(*mcp.SubscriptionsListenParams)
			if method != listenMethod || !isListen || params.Notifications == nil {
				return next(ctx, method, req)
			}
			listen := &listenCtx{key: listenKeyOfID(req.GetID().Raw())}
			t.mu.Lock()
			isGating := t.isGatingListens
			t.mu.Unlock()
			if isGating {
				listen.hold = t.hold(sub, params.Notifications.ResourceSubscriptions)
				t.mu.Lock()
				t.unacknowledged[listen.key] = listen.hold
				t.mu.Unlock()
				defer t.listenAcknowledged(listen.key)
			}
			return next(context.WithValue(ctx, listenCtxKey{}, listen), method, req)
		}
	}
}

// gateListens makes the stdio server hold the updates of a listen's URIs back until the listen's
// acknowledgement was written to the client, which the output reports with listenAcknowledged. It
// is for a server whose output is watched, which serveStdio's is.
func (t *liveToken) gateListens() {
	t.mu.Lock()
	t.isGatingListens = true
	t.mu.Unlock()
}

// listenAcknowledged releases the hold of the listen.
func (t *liveToken) listenAcknowledged(key listenKey) {
	t.mu.Lock()
	hold := t.unacknowledged[key]
	delete(t.unacknowledged, key)
	t.mu.Unlock()
	if hold != nil {
		hold.release()
	}
}

// acknowledgedMarker is in the message that opens every listen's answer, before any update. The
// SDK writes a message in one write, which the places that look for the marker rely on; a test
// pins it, and liveAckTimeout is the net if it ever changes.
var acknowledgedMarker = []byte(`"notifications/subscriptions/acknowledged"`)

// acknowledgedListen returns the listen that a written message acknowledges.
func acknowledgedListen(message []byte) (key listenKey, isAcknowledgement bool) {
	if !bytes.Contains(message, acknowledgedMarker) {
		return listenKey{}, false
	}
	var parsed struct {
		Params struct {
			Meta map[string]json.RawMessage `json:"_meta"`
		} `json:"params"`
	}
	start := bytes.IndexByte(message, '{')
	if start < 0 || json.Unmarshal(message[start:], &parsed) != nil {
		return listenKey{}, false
	}
	raw := parsed.Params.Meta["io.modelcontextprotocol/subscriptionId"]
	if len(raw) == 0 {
		return listenKey{}, false
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return listenKey{isString: true, text: text}, true
	}
	return listenKey{text: string(raw)}, true
}
