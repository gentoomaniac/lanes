package mcp

import (
	"context"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// What the external tests need of the live code.

type (
	EventStream  = eventStream
	EventFrame   = eventFrame
	LiveToken    = liveToken
	LiveRegistry = liveRegistry
)

func OpenEvents(ctx context.Context, c *Client, query url.Values) (*EventStream, error) {
	return c.openEvents(ctx, query)
}

func NewStdioServer(ctx context.Context, c *Client, supportedVersions []string, onFatal func()) (*mcp.Server, *LiveToken) {
	return newStdioServer(ctx, c, supportedVersions, onFatal)
}

// ServeStdio is RunStdio on the given streams.
func ServeStdio(ctx context.Context, c *Client, in io.ReadCloser, out io.Writer) error {
	return serveStdio(ctx, c, in, out, nil)
}

var (
	ErrTokenInvalid   = errTokenInvalid
	ErrTokenUnchecked = errTokenUnchecked
	ErrClientStalled  = errClientStalled
)

// NewLiveHandlerWithRegistry is NewLiveHTTPHandler that also gives what the handler holds.
func NewLiveHandlerWithRegistry(api http.Handler, timeout time.Duration, clientAddress func(*http.Request) string) (http.Handler, *LiveRegistry) {
	handler := newLiveHandler(api, timeout, clientAddress)
	return handler, handler.registry
}

// Held is how many listens the registry counts and how many tokens have a feed.
func (reg *liveRegistry) Held() (listens, feeds int) { return reg.counts() }

// FailFeeds ends every feed as the end of its token does: the listens end and the feeds go.
func (reg *liveRegistry) FailFeeds() {
	reg.mu.Lock()
	feeds := slices.Collect(maps.Values(reg.feeds))
	reg.mu.Unlock()
	for _, feed := range feeds {
		reg.fail(feed)
	}
}

// HoldFlushes makes every flush of the token wait for release, which is returned.
func (t *liveToken) HoldFlushes() (release func()) {
	gate := make(chan struct{})
	hold := func() { <-gate }
	t.beforeFlush.Store(&hold)
	return func() { close(gate) }
}

// Failed is why the live updates of the token ended, nil while they did not.
func (t *liveToken) Failed() error { return t.failed() }

// Dispatched is how many frames the streams of the token delivered.
func (t *liveToken) Dispatched() int64 { return t.dispatched.Load() }

// Held is how many subscriptions and streams the token holds.
func (t *liveToken) Held() (subscriptions, streams int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for sub := range t.subscribers {
		subscriptions += len(sub.pins)
	}
	return subscriptions, len(t.streams)
}

// The live code runs on short clocks in every test of the package.
func init() {
	liveFlushWindow = 50 * time.Millisecond
	liveReconnectMin = 20 * time.Millisecond
	liveReconnectMax = 200 * time.Millisecond
	liveSuspendedInterval = 150 * time.Millisecond
	liveRevalidateInterval = 300 * time.Millisecond
	liveRevalidateRetry = 50 * time.Millisecond
	liveValidateTimeout = 2 * time.Second
	liveWriteTimeout = 300 * time.Millisecond
	liveShutdownGrace = time.Second
}

// WriteThrough writes the chunks through the bounded writer of lanes mcp and returns what each
// write returned and why the writer failed, if it did.
func WriteThrough(out io.Writer, chunks ...string) (counts []int, errs []error, failure error) {
	failed := make(chan error, 1)
	b := &boundedWriter{out: out, onFailure: func(reason error) { failed <- reason }}
	for _, chunk := range chunks {
		n, err := b.Write([]byte(chunk))
		counts, errs = append(counts, n), append(errs, err)
	}
	select {
	case failure = <-failed:
	case <-time.After(time.Second):
	}
	return counts, errs, failure
}
