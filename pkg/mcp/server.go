package mcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ClientSource gives the API client for one request of a tool, resource or prompt: the same one
// every time for `lanes mcp`, the caller's own token for /mcp. extra is nil when the request did
// not come over HTTP.
type ClientSource func(extra *mcp.RequestExtra) (*Client, error)

// FixedClient is the ClientSource of a server that acts for a single token.
func FixedClient(c *Client) ClientSource {
	return func(*mcp.RequestExtra) (*Client, error) { return c, nil }
}

// bearerClient is the ClientSource of /mcp: it calls the API with the token the HTTP request
// carried.
func bearerClient(api http.Handler) ClientSource {
	return func(extra *mcp.RequestExtra) (*Client, error) {
		if extra == nil {
			return nil, errors.New("no bearer token")
		}
		token, ok := bearerToken(extra.Header)
		if !ok {
			return nil, errors.New("no bearer token")
		}
		return NewInProcessClient(api, token), nil
	}
}

func bearerToken(header http.Header) (string, bool) {
	token, ok := strings.CutPrefix(header.Get("Authorization"), "Bearer ")
	return token, ok && token != ""
}

// toolTimeout bounds one tool call, with all the API calls it makes.
const toolTimeout = 30 * time.Second

const instructions = `Lanes is a Trello-like board tool. Boards hold lists, lists hold cards.
Start with list_boards, then get_board to see lists and cards. Boards and lists can be named by
title instead of id, boards also by slug (like LT). Cards are addressed by id or by reference like LT-42 (from
get_board or search_cards). Write #LT-42 in a description, comment or chat message to link a card.
Descriptions and comments are Markdown. Dates are RFC 3339 (2026-12-31T17:00:00Z) or YYYY-MM-DD.
Your personal inbox (add_to_inbox, list_inbox, move_from_inbox) is a private list of cards that is no board: its cards
are not in get_board or search_cards, and have no labels, members or links.
The same boards and cards can be read as resources: lanes://boards lists the boards you can see,
lanes://board/{id or slug} and lanes://card/{id or reference} read one, lanes://inbox is your inbox.`

// NewServer returns the MCP server with all Lanes tools, resources and prompts.
func NewServer(clients ClientSource) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "lanes"}, &mcp.ServerOptions{Instructions: instructions})
	registerBoardTools(server, clients)
	registerCardTools(server, clients)
	registerInboxTools(server, clients)
	registerListTools(server, clients)
	registerChecklistTools(server, clients)
	registerLinkTools(server, clients)
	registerTalkTools(server, clients)
	registerResources(server, clients)
	registerPrompts(server, clients)
	return server
}

// addTool registers a tool whose handler gets the API client of the call. A returned error
// becomes a tool error that carries the API's message. The client of a read-only tool can only
// GET, so a mistaken write fails in the tests instead of at a user with a read token.
func addTool[In, Out any](server *mcp.Server, clients ClientSource, name, description string, readOnly bool,
	run func(ctx context.Context, c *Client, in In) (Out, error),
) {
	tool := &mcp.Tool{Name: name, Description: description, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: readOnly}}
	mcp.AddTool(server, tool, func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		var out Out
		ctx, cancel := context.WithTimeout(ctx, toolTimeout)
		defer cancel()
		c, err := clients(req.GetExtra())
		if err != nil {
			return nil, out, err
		}
		if readOnly {
			c = c.readOnly()
		}
		out, err = run(ctx, c, in)
		return nil, out, err
	})
}

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func isID(ref string) bool { return uuidPattern.MatchString(ref) }

// requireID makes sure a value that goes into an API path is an id, so that it cannot change the path.
func requireID(name, value string) error {
	if !isID(value) {
		return fmt.Errorf("%s %q is not an id", name, value)
	}
	return nil
}
