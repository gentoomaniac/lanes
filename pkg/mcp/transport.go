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
	// requestTimeout bounds reading a request and answering it.
	requestTimeout = 60 * time.Second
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
func NewHTTPHandler(api http.Handler) http.Handler {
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
	bounded := http.TimeoutHandler(mcpHandler, requestTimeout, "the request took too long")

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The server has no global read timeout (event streams are long), so set one here.
		// Not every ResponseWriter supports deadlines, hence the ignored error.
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(requestTimeout))
		r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)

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
			bounded.ServeHTTP(w, r)
		case errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized:
			refuse(w, http.StatusUnauthorized, "the Lanes API token is not valid: "+apiErr.Message)
		case errors.As(err, &apiErr) && apiErr.Status == http.StatusTooManyRequests:
			w.Header().Set("Retry-After", apiErr.RetryAfter)
			refuse(w, http.StatusTooManyRequests, apiErr.Message)
		default:
			refuse(w, http.StatusBadGateway, "the Lanes API failed to check the token")
		}
	})
}

func refuse(w http.ResponseWriter, status int, message string) {
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer realm="lanes"`)
	}
	http.Error(w, message, status)
}
