package mcp

import (
	"context"
	"errors"
	"net/http"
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
// call the Lanes instance at baseURL with the token.
func RunStdio(ctx context.Context, baseURL, token string) error {
	server := NewServer(FixedClient(NewClient(baseURL, token)))
	return server.Run(ctx, &mcp.StdioTransport{})
}

// NewHTTPHandler serves the tools over streamable HTTP, for /mcp. Every request carries its own
// bearer token, and the tools call api with it, so they have the rights of the token's user and
// nothing else. A request whose token api does not accept is refused before any MCP processing.
// The whole request, the token check included, ends after timeout. clientAddress says who the
// caller is (the API's validated client address, never a header taken as is); the calls the tools
// make to api carry it as their remote address, so the API's logs and limits see the caller.
func NewHTTPHandler(api http.Handler, timeout time.Duration, clientAddress func(*http.Request) string) http.Handler {
	server := NewServer(bearerClient(api))
	// Stateless: no session to remember, so each request stands on its own token.
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{
			Stateless: true, JSONResponse: true,
			// Behind the reverse proxy a request comes from localhost with the public Host
			// header, which the default DNS rebinding check refuses. It protects servers that
			// trust the network; this one trusts only a bearer token.
			DisableLocalhostProtection: true,
		})

	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
		r = r.WithContext(context.WithValue(r.Context(), clientAddressKey{}, clientAddress(r)))

		token, ok := bearerToken(r.Header)
		if !ok {
			refuse(w, http.StatusUnauthorized, "a Lanes API token is required: Authorization: Bearer lanes_...")
			return
		}
		// One cheap call per request, so that a bad token is a 401 here instead of a tool error
		// on every call, and the token is checked again for each request, not once per session.
		err := NewInProcessClient(api, token).get(r.Context(), "/api/me", nil, nil)
		var apiErr *APIError
		switch {
		case err == nil:
			mcpHandler.ServeHTTP(w, r)
		case errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized:
			refuse(w, http.StatusUnauthorized, "the Lanes API token is not valid: "+apiErr.Message)
		case errors.As(err, &apiErr) && apiErr.Status == http.StatusTooManyRequests:
			w.Header().Set("Retry-After", apiErr.RetryAfter)
			refuse(w, http.StatusTooManyRequests, apiErr.Message)
		default:
			refuse(w, http.StatusBadGateway, "the Lanes API failed to check the token")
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

func refuse(w http.ResponseWriter, status int, message string) {
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer realm="lanes"`)
	}
	http.Error(w, message, status)
}
