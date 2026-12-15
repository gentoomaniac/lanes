package mcp

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// RunStdio serves the tools on stdin and stdout until the client hangs up or ctx ends. The tools
// call the Lanes instance at baseURL with the token.
func RunStdio(ctx context.Context, baseURL, token string) error {
	server := NewServer(FixedClient(NewClient(baseURL, token)))
	return server.Run(ctx, &mcp.StdioTransport{})
}

// NewHTTPHandler serves the tools over streamable HTTP, for /mcp. Every request carries its own
// bearer token, and the tools call api with it, so they have the rights of the token's user and
// nothing else. A request without a token that api accepts gets a 401 before any MCP processing.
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

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := bearerToken(r.Header)
		if ok && NewInProcessClient(api, token).get(r.Context(), "/api/me", nil, nil) == nil {
			mcpHandler.ServeHTTP(w, r)
			return
		}
		w.Header().Set("WWW-Authenticate", `Bearer realm="lanes"`)
		http.Error(w, "a valid Lanes API token is required: Authorization: Bearer lanes_...", http.StatusUnauthorized)
	})
}
