package mcp

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestAReadOnlyClientSendsNothingButGET(t *testing.T) {
	var methods []string
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)
		_, _ = w.Write([]byte(`{}`))
	})
	c := NewInProcessClient(api, "lanes_x").readOnly()
	ctx := context.Background()

	if err := c.get(ctx, "/api/me", nil, nil); err != nil {
		t.Fatalf("GET: %v", err)
	}
	failures := []error{
		c.post(ctx, "/api/boards", map[string]string{"title": "x"}, nil),
		c.patch(ctx, "/api/boards/1", map[string]string{"title": "x"}, nil),
		c.put(ctx, "/api/cards/1/labels/2"),
		c.delete(ctx, "/api/cards/1/labels/2"),
	}
	for i, err := range failures {
		if err == nil || !strings.Contains(err.Error(), "read-only client") {
			t.Errorf("write %d: %v", i, err)
		}
	}
	if len(methods) != 1 || methods[0] != http.MethodGet {
		t.Errorf("the API saw %v, want a single GET", methods)
	}
}

// A handler that gives up when its context ends answers nothing; over the network the caller
// would see the timeout, and in process it must too, not the empty 200 the handler left.
func TestAnInProcessCallWhoseContextEndsIsAnError(t *testing.T) {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	err := NewInProcessClient(api, "lanes_x").get(ctx, "/api/me", nil, nil)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v, want the deadline", err)
	}
}

// A read-only tool that writes is a bug in the tool; it must show up as a failing call.
func TestAReadOnlyToolGetsAGETOnlyClient(t *testing.T) {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{}`)) })
	server := mcp.NewServer(&mcp.Implementation{Name: "test"}, nil)
	type none struct{}
	write := func(ctx context.Context, c *Client, _ none) (none, error) {
		return none{}, c.post(ctx, "/api/boards", nil, nil)
	}
	clients := FixedClient(NewInProcessClient(api, "lanes_x"))
	addTool(server, clients, "writing_read_tool", "x", true, write)
	addTool(server, clients, "writing_write_tool", "x", false, write)

	serverSide, clientSide := mcp.NewInMemoryTransports()
	if _, err := server.Connect(t.Context(), serverSide, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })

	for name, wantError := range map[string]bool{"writing_read_tool": true, "writing_write_tool": false} {
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: map[string]any{}})
		if err != nil {
			t.Fatal(err)
		}
		if result.IsError != wantError {
			t.Errorf("%s: IsError is %v, want %v", name, result.IsError, wantError)
		}
	}
}

func TestBearerClientNeedsTheTokenOfTheHTTPRequest(t *testing.T) {
	clients := bearerClient(http.NotFoundHandler())

	if _, err := clients(nil); err == nil {
		t.Error("a request without HTTP extra gets a client")
	}
	if _, err := clients(&mcp.RequestExtra{Header: http.Header{}}); err == nil {
		t.Error("a request without a token gets a client")
	}
	header := http.Header{"Authorization": {"Bearer lanes_x"}}
	if c, err := clients(&mcp.RequestExtra{Header: header}); err != nil || c.token != "lanes_x" {
		t.Errorf("the client of a request with a token: %v, %v", c, err)
	}
}
