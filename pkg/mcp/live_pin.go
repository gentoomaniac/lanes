package mcp

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// liveKind says which resource a subscription is for.
type liveKind int

const (
	liveBoards liveKind = iota
	liveNotifications
	liveBoard
	liveCard
	liveInbox
)

// livePin is what a subscribed URI was resolved to when it was subscribed. It is fixed to ids:
// a slug that later names another board keeps following the board it named then.
type livePin struct {
	kind liveKind
	// boardID is the board whose stream carries the changes; empty for the boards and the
	// notifications, which the user's own stream carries.
	boardID string
	// cardID is the card of a card resource.
	cardID string
}

// boardEvent is the payload of a `board` or `access` frame: ids only.
type boardEvent struct {
	BoardID string `json:"board_id"`
	Type    string `json:"type"`
	CardID  string `json:"card_id"`
}

// isWokenBy says whether the event of a board means that the pinned resource changed. A card
// resource follows the events of its card and the card events that name no card ("any card":
// checklist items, comment edits).
func (p livePin) isWokenBy(e boardEvent) bool {
	if p.boardID == "" || e.BoardID != p.boardID {
		return false
	}
	if p.kind != liveCard {
		return true
	}
	switch {
	case !strings.HasPrefix(e.Type, "card."):
		return false
	case e.CardID == p.cardID:
		return true
	default:
		return e.Type == "card.detail" && e.CardID == ""
	}
}

// pinResource reads the URI the way resources/read does, with the caller's client, and returns
// the ids it names. What the caller may not read is not found, as for a read; the answer of the
// API (a 429, a 5xx) is its own.
func pinResource(ctx context.Context, c *Client, uri string) (livePin, error) {
	var pin livePin
	var err error
	switch {
	case uri == boardsURI:
		pin.kind = liveBoards
		_, err = listBoards(ctx, c, listBoardsIn{Limit: 1})
	case uri == notificationsURI:
		pin.kind = liveNotifications
		_, err = listNotifications(ctx, c, listNotificationsIn{Limit: 1})
	case uri == inboxURI:
		pin, err = pinInbox(ctx, c)
	case strings.HasPrefix(uri, boardURIPrefix):
		pin, err = pinBoard(ctx, c, uri)
	case strings.HasPrefix(uri, cardURIPrefix):
		pin, err = pinCard(ctx, c, uri)
	default:
		err = errNoSuchResource
	}
	return pin, resourceError(uri, err)
}

func pinInbox(ctx context.Context, c *Client) (livePin, error) {
	var inbox struct {
		BoardID *string `json:"board_id"`
	}
	if err := c.get(ctx, "/api/inbox", nil, &inbox); err != nil {
		return livePin{}, err
	}
	if inbox.BoardID == nil {
		return livePin{}, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "your inbox does not exist yet: add a card to it first (add_to_inbox)"}
	}
	return livePin{kind: liveInbox, boardID: *inbox.BoardID}, nil
}

func pinBoard(ctx context.Context, c *Client, uri string) (livePin, error) {
	boardID, err := resolveBoardURI(ctx, c, uri)
	if err != nil {
		return livePin{}, err
	}
	// The board view is the first call of get_board and answers for the board's rights. Its id
	// is the canonical one the events carry, whatever the case of the id in the URI.
	view, err := c.board(ctx, boardID)
	if err != nil {
		return livePin{}, err
	}
	return livePin{kind: liveBoard, boardID: view.Board.ID}, nil
}

func pinCard(ctx context.Context, c *Client, uri string) (livePin, error) {
	cardID, err := resolveCardURI(ctx, c, uri)
	if err != nil {
		return livePin{}, err
	}
	card, err := c.card(ctx, cardID)
	if err != nil {
		return livePin{}, err
	}
	return livePin{kind: liveCard, boardID: card.BoardID, cardID: card.ID}, nil
}

// resourceError is the answer of a resource to an error of reading it: what the reader may not
// see is not found, the same answer as for a URI that names nothing, so that a resource cannot
// tell the two apart.
func resourceError(uri string, err error) error {
	var apiErr *APIError
	if errors.Is(err, errNoSuchResource) || (errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound) {
		return mcp.ResourceNotFoundError(uri)
	}
	return err
}
