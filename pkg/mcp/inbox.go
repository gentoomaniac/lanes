package mcp

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	defaultInboxPage = 20
	maxInboxPage     = 100
)

func registerInboxTools(server *mcp.Server, clients ClientSource) {
	addTool(server, clients, "add_to_inbox",
		"Add a card to your personal inbox, a private list that only you see, for things to sort out later. "+
			"The title is stored as it is (a pasted address too). Returns the card id: read and change the card with "+
			"get_card, update_card and add_comment. An inbox card has no labels, members, links or reactions. A bot has no inbox.",
		false, addToInbox)
	addTool(server, clients, "list_inbox",
		"List the cards of your personal inbox, newest first: id, title, due date and the first characters of the description. "+
			"Paged with limit and offset. A bot has no inbox.",
		true, listInbox)
	addTool(server, clients, "move_from_inbox",
		"Move a card out of your personal inbox into a list of a board where you are an editor (board and list by id or title), "+
			"to the bottom unless you say otherwise. The card keeps its description, checklists, comments, files and history, "+
			"which everybody who can read the board then sees, and gets the next number of the board.",
		false, moveFromInbox)
}

// errInboxCard is the answer to the changes that an inbox card has no board for.
var errInboxCard = errors.New("this card is in your inbox, which has no labels, members, lists or links; move_from_inbox moves it to a board")

type addToInboxIn struct {
	Title       string `json:"title" jsonschema:"card title, or a pasted address"`
	Description string `json:"description,omitempty" jsonschema:"Markdown"`
}

type addToInboxOut struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

func addToInbox(ctx context.Context, c *Client, in addToInboxIn) (addToInboxOut, error) {
	body := map[string]string{"title": in.Title}
	if in.Description != "" {
		var err error
		if body["description"], err = c.tokenizeRefs(ctx, in.Description); err != nil {
			return addToInboxOut{}, err
		}
	}
	var card apiCardDetail
	if err := c.post(ctx, "/api/inbox/cards", body, &card); err != nil {
		return addToInboxOut{}, err
	}
	return addToInboxOut{ID: card.ID, Title: card.Title}, nil
}

type listInboxIn struct {
	Limit  int `json:"limit,omitempty" jsonschema:"at most this many cards (default 20, at most 100)"`
	Offset int `json:"offset,omitempty" jsonschema:"skip this many cards, to read the next page"`
}

type inboxCardOut struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Due         string `json:"due,omitempty"`
	DueComplete bool   `json:"due_complete,omitempty"`
	// Description is the beginning of the description; get_card has all of it.
	Description string `json:"description,omitempty"`
}

type listInboxOut struct {
	Cards []inboxCardOut `json:"cards"`
	// Total is how many open cards the inbox holds; more are left when offset + len(cards) is less.
	Total int `json:"total"`
}

func listInbox(ctx context.Context, c *Client, in listInboxIn) (listInboxOut, error) {
	var inbox struct {
		Cards []struct {
			apiCardSummary
			DescriptionExcerpt string `json:"description_excerpt"`
		} `json:"cards"`
	}
	if err := c.get(ctx, "/api/inbox", nil, &inbox); err != nil {
		return listInboxOut{}, err
	}
	limit := min(max(in.Limit, 0), maxInboxPage)
	if limit == 0 {
		limit = defaultInboxPage
	}
	out := listInboxOut{Cards: []inboxCardOut{}, Total: len(inbox.Cards)}
	for i := max(in.Offset, 0); i < len(inbox.Cards) && len(out.Cards) < limit; i++ {
		card := inbox.Cards[i]
		entry := inboxCardOut{ID: card.ID, Title: card.Title, DueComplete: card.DueComplete, Description: card.DescriptionExcerpt}
		if card.DueAt != nil {
			entry.Due = *card.DueAt
		}
		out.Cards = append(out.Cards, entry)
	}
	return out, nil
}

type moveFromInboxIn struct {
	CardID   string `json:"card_id" jsonschema:"id of a card in your inbox"`
	Board    string `json:"board" jsonschema:"board id, slug or title, where you are an editor"`
	List     string `json:"list" jsonschema:"list id or title on that board"`
	Position string `json:"position,omitempty" jsonschema:"top or bottom (default bottom)"`
}

type moveFromInboxOut struct {
	ID    string `json:"id"`
	Ref   string `json:"ref,omitempty" jsonschema:"the card's reference on the board, like LT-42"`
	Board string `json:"board"`
	List  string `json:"list" jsonschema:"the list the card is in now, which is not the one asked for when an automation of that list moved it on"`
}

func moveFromInbox(ctx context.Context, c *Client, in moveFromInboxIn) (moveFromInboxOut, error) {
	card, err := c.card(ctx, in.CardID)
	if err != nil {
		return moveFromInboxOut{}, err
	}
	if card.BoardKind != boardKindInbox {
		return moveFromInboxOut{}, errors.New("this card is not in your inbox; move_card moves a card to another list of its board")
	}
	boardID, err := c.resolveBoard(ctx, in.Board)
	if err != nil {
		return moveFromInboxOut{}, err
	}
	view, err := c.board(ctx, boardID)
	if err != nil {
		return moveFromInboxOut{}, err
	}
	list, err := view.findList(in.List)
	if err != nil {
		return moveFromInboxOut{}, err
	}
	if in.Position != "" && in.Position != "top" && in.Position != "bottom" {
		return moveFromInboxOut{}, fmt.Errorf(`position must be "top" or "bottom", got %q`, in.Position)
	}
	var moved apiCardDetail
	err = c.post(ctx, "/api/inbox/cards/"+card.ID+"/move", map[string]string{"list_id": list.ID, "placement": in.Position}, &moved)
	if err != nil {
		return moveFromInboxOut{}, err
	}
	return moveFromInboxOut{ID: moved.ID, Ref: moved.Ref, Board: view.Board.Title, List: view.listTitle(moved.ListID)}, nil
}
