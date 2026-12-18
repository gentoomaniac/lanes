package mcp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	// maxRequestBytes bounds an MCP request; tool arguments are small.
	maxRequestBytes = 1 << 20
	// RequestTimeout bounds one /mcp request: reading it, checking the token and answering it.
	RequestTimeout = 60 * time.Second
)

// RunStdio serves the tools on stdin and stdout until the client hangs up or ctx ends. The tools
// call the Lanes instance at baseURL with the token. A client that subscribes to a resource is
// told when it changes (see live.go). It returns an error, so that the client sees the server end
// and can start it again, when the token is no longer valid, Lanes cannot say whether it is, or
// the client stopped reading its output.
func RunStdio(ctx context.Context, baseURL, token string) error {
	return serveStdio(ctx, NewClient(baseURL, token), os.Stdin, os.Stdout, nil)
}

// serveStdio is RunStdio on any input and output; supportedVersions narrows the protocol
// versions, which only the tests do.
func serveStdio(ctx context.Context, client *Client, in io.ReadCloser, out io.Writer, supportedVersions []string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	server, live := newStdioServer(ctx, client, supportedVersions, cancel)
	live.gateListens()
	bounded := &boundedWriter{out: out, onFailure: live.fail, onAcknowledged: live.listenAcknowledged}
	ran := make(chan error, 1)
	go func() { ran <- server.Run(ctx, &mcp.IOTransport{Reader: in, Writer: nopCloserWriter{bounded}}) }()

	select {
	case err := <-ran:
		if failure := live.failed(); failure != nil {
			return failure
		}
		return err
	case <-live.hasFailed:
		// The SDK ends its session gracefully, which waits for every request in flight and does
		// not see a listen that starts meanwhile. Closing the input ends the session for good;
		// what is still stuck after the grace time ends with the process.
		in.Close()
		select {
		case <-ran:
		case <-time.After(liveShutdownGrace):
		}
		return live.failed()
	}
}

var errClientStalled = errors.New("the client stopped reading the output of lanes mcp")

// boundedWriter gives each write liveWriteTimeout. The SDK's writes have no deadline and a pipe
// whose reader stopped blocks them for ever. A write that takes longer, fails or is short is the
// end of the output: it leaves a message unfinished, so every later write fails and onFailure
// ends the server. The stuck write itself ends with the process.
type boundedWriter struct {
	out       io.Writer
	onFailure func(reason error)
	// onAcknowledged, when set, is told every listen whose acknowledgement was written.
	onAcknowledged func(listen listenKey)

	mu       sync.Mutex
	isBroken bool
}

type written struct {
	n   int
	err error
}

func (b *boundedWriter) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.isBroken {
		return 0, errClientStalled
	}
	data = slices.Clone(data) // the caller may reuse its buffer while a stuck write still holds it
	done := make(chan written, 1)
	go func() {
		n, err := b.out.Write(data)
		done <- written{n, err}
	}()
	timer := time.NewTimer(liveWriteTimeout)
	defer timer.Stop()
	var result written
	select {
	case result = <-done:
		if result.err == nil && result.n < len(data) {
			result.err = io.ErrShortWrite
		}
		if result.err == nil {
			if id, isAcknowledgement := acknowledgedListen(data); isAcknowledgement && b.onAcknowledged != nil {
				b.onAcknowledged(id)
			}
			return result.n, nil
		}
		result.err = fmt.Errorf("writing to the client: %w", result.err)
	case <-timer.C:
		result.err = errClientStalled
	}
	b.isBroken = true
	go b.onFailure(result.err)
	return result.n, result.err
}

type nopCloserWriter struct{ io.Writer }

func (nopCloserWriter) Close() error { return nil }

// NewHTTPHandler serves the tools over streamable HTTP, for /mcp. Every request carries its own
// bearer token, and the tools call api with it, so they have the rights of the token's user and
// nothing else. A request whose token api does not accept is refused before any MCP processing.
// The whole request, the token check included, ends after timeout. clientAddress says who the
// caller is (the API's validated client address, never a header taken as is); the calls the tools
// make to api carry it as their remote address, so the API's logs and limits see the caller.
func NewHTTPHandler(api http.Handler, timeout time.Duration, clientAddress func(*http.Request) string) http.Handler {
	server := NewServer(bearerClient(api))
	return newRequestHandler(api, timeout, clientAddress, newStatelessHandler(server))
}

// newStatelessHandler serves server over streamable HTTP with no session to remember, so each
// request stands on its own token.
func newStatelessHandler(server *mcp.Server) http.Handler {
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{
			Stateless: true, JSONResponse: true,
			// Behind the reverse proxy a request comes from localhost with the public Host
			// header, which the default DNS rebinding check refuses. It protects servers that
			// trust the network; this one trusts only a bearer token.
			DisableLocalhostProtection: true,
		})
}

// newRequestHandler wraps mcpHandler: the body is capped, the token is checked and the request
// ends after timeout.
func newRequestHandler(api http.Handler, timeout time.Duration, clientAddress func(*http.Request) string, mcpHandler http.Handler) http.Handler {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
		r = r.WithContext(context.WithValue(r.Context(), clientAddressKey{}, clientAddress(r)))
		if _, ok := authenticate(w, r, api, nil); ok {
			mcpHandler.ServeHTTP(w, r)
		}
	})
	// TimeoutHandler gives the request a context with the deadline, which the token check and
	// the tools inherit, and answers 503 when it passes.
	withTimeout := http.TimeoutHandler(inner, timeout, "the request took too long")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The server has no global read timeout (event streams are long), so set one here. It
		// is set on the server's own writer: TimeoutHandler's has no Unwrap, so inside it the
		// call would fail silently and a trickled body would never be cut off. Not every
		// ResponseWriter supports deadlines, hence the ignored error.
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(timeout))
		withTimeout.ServeHTTP(w, r)
	})
}

// authenticate checks the bearer token of the request with one cheap call, so that a bad token is
// a 401 here instead of a tool error on every call, and the token is checked again for each
// request, not once per session. The answer of the API is decoded into me when it is not nil.
// When the token is not accepted the refusal is written and ok is false.
func authenticate(w http.ResponseWriter, r *http.Request, api http.Handler, me any) (token string, ok bool) {
	token, hasToken := bearerToken(r.Header)
	if !hasToken {
		refuse(w, http.StatusUnauthorized, "a Lanes API token is required: Authorization: Bearer lanes_...")
		return "", false
	}
	err := NewInProcessClient(api, token).get(r.Context(), "/api/me", nil, me)
	var apiErr *APIError
	switch {
	case err == nil:
		return token, true
	case errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized:
		refuse(w, http.StatusUnauthorized, "the Lanes API token is not valid: "+apiErr.Message)
	case errors.As(err, &apiErr) && apiErr.Status == http.StatusTooManyRequests:
		w.Header().Set("Retry-After", apiErr.RetryAfter)
		refuse(w, http.StatusTooManyRequests, apiErr.Message)
	default:
		refuse(w, http.StatusBadGateway, "the Lanes API failed to check the token")
	}
	return "", false
}

func refuse(w http.ResponseWriter, status int, message string) {
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer realm="lanes"`)
	}
	http.Error(w, message, status)
}
