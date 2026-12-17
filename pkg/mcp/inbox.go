package mcp

import (
	"context"
	"errors"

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
}

// errInboxCard is the answer to the changes that an inbox card has no board for.
var errInboxCard = errors.New("this card is in your inbox, which has no labels, members, lists or links")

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
