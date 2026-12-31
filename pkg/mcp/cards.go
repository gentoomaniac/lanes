package mcp

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/gentoomaniac/lanes/pkg/emoji"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	defaultComments = 10
	defaultSearch   = 20
)

func registerCardTools(server *mcp.Server, clients ClientSource) {
	addTool(server, clients, "search_cards",
		"Find cards by words in their title or description, on boards you belong to. Optionally only on one board.",
		true, searchCards)
	addTool(server, clients, "list_due_cards",
		"List the open cards that are due in a date range, across all boards you belong to (earliest first, at most 500). "+
			"Optionally only the cards assigned to you.",
		true, listDueCards)
	addTool(server, clients, "get_card",
		"Read one card in full: description (Markdown), labels, members, due date, checklists with item ids, the latest comments, "+
			"links to other cards and attachment metadata.",
		true, getCard)
	addTool(server, clients, "create_card",
		"Add a card at the bottom of a list. The list is given by id or title; labels and members by name. "+
			"With `template_card` (the id of a template card of the board) the card copies its description, labels and checklists; "+
			"a description you pass replaces the template's, labels and members you pass are added, and a due date is set.",
		false, createCard)
	addTool(server, clients, "update_card",
		"Change a card. Only the fields you pass change. Use add_labels/remove_labels and add_members/remove_members to change "+
			"labels and members; archived=true takes the card off the board; is_template marks it as a template for new cards; marker sets or clears the card's emoji.",
		false, updateCard)
	addTool(server, clients, "move_card",
		"Move a card to another list of its board (list by id or title), to the bottom unless you say otherwise. "+
			"With `board` (id, slug or title) it moves to a list of that board, where you must be an editor too: the card gets "+
			"that board's next number (LT-149 becomes SL-123), the old reference keeps working for people who can read the card, "+
			"labels are matched by name and members who cannot read the new board leave the card; the answer names the new `ref` and `board`. "+
			"A list with has_automation (get_board) may move or change the card "+
			"on arrival: the answer names the list the card is in now, and automation_ran says that a rule ran.",
		false, moveCard)
	addTool(server, clients, "add_comment",
		"Comment on a card (Markdown). Use it to report progress so that people see it in the card's history.",
		false, addComment)
	addTool(server, clients, "watch_card",
		"Watch a card to get notifications about it, or stop watching it. Members of the board, viewers included.",
		false, watchCard)
	addTool(server, clients, "react",
		"Add or remove your emoji reaction on a card, a comment of a card or a chat message (ids from get_card, post_chat_message). "+
			"Use it as a light acknowledgement instead of a comment. Nobody is notified.",
		false, react)
}

type searchCardsIn struct {
	Query string `json:"query" jsonschema:"words to look for in titles and descriptions"`
	Board string `json:"board,omitempty" jsonschema:"only cards of this board (id or title)"`
	Limit int    `json:"limit,omitempty" jsonschema:"at most this many cards (default 20)"`
}

type foundCardOut struct {
	ID      string   `json:"id"`
	Ref     string   `json:"ref,omitempty"`
	Title   string   `json:"title"`
	Board   string   `json:"board"`
	BoardID string   `json:"board_id"`
	List    string   `json:"list"`
	Labels  []string `json:"labels,omitempty"`
	Marker  string   `json:"marker,omitempty"`
}

type searchCardsOut struct {
	Cards []foundCardOut `json:"cards"`
}

func searchCards(ctx context.Context, c *Client, in searchCardsIn) (searchCardsOut, error) {
	query := url.Values{"q": {in.Query}}
	if in.Board != "" {
		boardID, err := c.resolveBoard(ctx, in.Board)
		if err != nil {
			return searchCardsOut{}, err
		}
		query.Set("board_id", boardID)
	}
	var found []struct {
		ID         string     `json:"id"`
		Ref        string     `json:"ref"`
		Title      string     `json:"title"`
		BoardID    string     `json:"board_id"`
		BoardTitle string     `json:"board_title"`
		ListTitle  string     `json:"list_title"`
		Labels     []apiLabel `json:"labels"`
		Marker     *string    `json:"marker"`
	}
	if err := c.get(ctx, "/api/search", query, &found); err != nil {
		return searchCardsOut{}, err
	}
	limit := in.Limit
	if limit <= 0 {
		limit = defaultSearch
	}
	out := searchCardsOut{Cards: []foundCardOut{}}
	for _, card := range found {
		if len(out.Cards) == limit {
			break
		}
		entry := foundCardOut{ID: card.ID, Ref: card.Ref, Title: card.Title, Board: card.BoardTitle, BoardID: card.BoardID, List: card.ListTitle}
		if card.Marker != nil {
			entry.Marker = *card.Marker
		}
		for _, l := range card.Labels {
			entry.Labels = append(entry.Labels, labelText(l))
		}
		out.Cards = append(out.Cards, entry)
	}
	return out, nil
}

type listDueCardsIn struct {
	From       string `json:"from" jsonschema:"start of the range, inclusive: RFC 3339 time or YYYY-MM-DD (midnight UTC)"`
	To         string `json:"to" jsonschema:"end of the range, exclusive: RFC 3339 time or YYYY-MM-DD (midnight UTC)"`
	AssignedTo string `json:"assigned_to,omitempty" jsonschema:"set to \"me\" to list only cards you are a member of"`
}

type dueCardOut struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Board       string `json:"board"`
	BoardID     string `json:"board_id"`
	List        string `json:"list"`
	Due         string `json:"due"`
	DueComplete bool   `json:"due_complete,omitempty"`
}

type listDueCardsOut struct {
	Cards []dueCardOut `json:"cards"`
	// Truncated: more cards are due in the range than are listed; narrow the range.
	Truncated bool `json:"truncated,omitempty"`
}

// parseRangeTime is parseDue for the ends of a range: a plain date is midnight UTC, not noon.
func parseRangeTime(name, s string) (string, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.Format(time.RFC3339), nil
	}
	if t, err := time.Parse(time.DateOnly, s); err == nil {
		return t.Format(time.RFC3339), nil
	}
	return "", fmt.Errorf("%s %q is neither RFC 3339 (2026-12-31T17:00:00Z) nor a date (2026-12-31)", name, s)
}

func listDueCards(ctx context.Context, c *Client, in listDueCardsIn) (listDueCardsOut, error) {
	from, err := parseRangeTime("from", in.From)
	if err != nil {
		return listDueCardsOut{}, err
	}
	to, err := parseRangeTime("to", in.To)
	if err != nil {
		return listDueCardsOut{}, err
	}
	query := queryOf("due_from", from, "due_to", to)
	if in.AssignedTo == "me" {
		query.Set("assigned", "true")
	} else if in.AssignedTo != "" {
		return listDueCardsOut{}, fmt.Errorf(`assigned_to %q is not "me"`, in.AssignedTo)
	}
	var page struct {
		Cards []struct {
			ID          string  `json:"id"`
			Title       string  `json:"title"`
			BoardID     string  `json:"board_id"`
			BoardTitle  string  `json:"board_title"`
			ListTitle   string  `json:"list_title"`
			DueAt       *string `json:"due_at"`
			DueComplete bool    `json:"due_complete"`
		} `json:"cards"`
		Truncated bool `json:"truncated"`
	}
	if err := c.get(ctx, "/api/me/cards", query, &page); err != nil {
		return listDueCardsOut{}, err
	}
	out := listDueCardsOut{Cards: []dueCardOut{}, Truncated: page.Truncated}
	for _, card := range page.Cards {
		// Without a range the workspace list also holds cards that are not due at all.
		if card.DueAt == nil {
			continue
		}
		out.Cards = append(out.Cards, dueCardOut{
			ID: card.ID, Title: card.Title, Board: card.BoardTitle, BoardID: card.BoardID, List: card.ListTitle,
			Due: *card.DueAt, DueComplete: card.DueComplete,
		})
	}
	return out, nil
}

type getCardIn struct {
	CardID      string `json:"card_id" jsonschema:"card id"`
	MaxComments int    `json:"max_comments,omitempty" jsonschema:"how many of the newest comments to include (default 10, at most 50)"`
}

type getCardOut struct {
	ID            string          `json:"id"`
	Ref           string          `json:"ref,omitempty"`
	Title         string          `json:"title"`
	Board         string          `json:"board"`
	BoardID       string          `json:"board_id"`
	List          string          `json:"list"`
	ListID        string          `json:"list_id"`
	Archived      bool            `json:"archived,omitempty"`
	Marker        string          `json:"marker,omitempty" jsonschema:"the card's emoji marker"`
	Description   string          `json:"description,omitempty"`
	Labels        []string        `json:"labels,omitempty"`
	Members       []string        `json:"members,omitempty"`
	Due           string          `json:"due,omitempty"`
	DueComplete   bool            `json:"due_complete,omitempty"`
	Checklists    []checklistOut  `json:"checklists,omitempty"`
	Reactions     []string        `json:"reactions,omitempty" jsonschema:"emoji with the people who reacted, for example '👍 2 (Ada, Bob)'"`
	Comments      []commentOut    `json:"comments,omitempty"`
	CommentsTotal int             `json:"comments_total"`
	Links         []cardLinkOut   `json:"links,omitempty"`
	Attachments   []attachmentOut `json:"attachments,omitempty"`
}

type checklistOut struct {
	ID    string             `json:"id"`
	Title string             `json:"title"`
	Items []checklistItemOut `json:"items"`
}

type checklistItemOut struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Done bool   `json:"done"`
}

type commentOut struct {
	ID     string `json:"id"`
	Author string `json:"author"`
	At     string `json:"at"`
	Body   string `json:"body"`
	// Attachments are files added with the comment, as people see them under it.
	Attachments []attachmentOut `json:"attachments,omitempty"`
	// Reactions are shown like those of the card.
	Reactions []string `json:"reactions,omitempty"`
}

type cardLinkOut struct {
	Relation string `json:"relation" jsonschema:"how this card relates to the other one, for example 'blocks'"`
	CardID   string `json:"card_id,omitempty"`
	Title    string `json:"title,omitempty"`
	Board    string `json:"board,omitempty"`
	List     string `json:"list,omitempty"`
	Hidden   bool   `json:"hidden,omitempty" jsonschema:"the other card is on a board you cannot see"`
}

type attachmentOut struct {
	ID          string `json:"id"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
}

func getCard(ctx context.Context, c *Client, in getCardIn) (getCardOut, error) {
	card, err := c.card(ctx, in.CardID)
	if err != nil {
		return getCardOut{}, err
	}
	out := getCardOut{
		ID: card.ID, Ref: card.Ref, Title: card.Title, BoardID: card.BoardID, ListID: card.ListID, Archived: card.Archived,
		Description: card.Description, DueComplete: card.DueComplete, CommentsTotal: card.CommentCount,
	}
	// An inbox card has no board to read and its links are closed: the board view and the links
	// are left out. It is told by the board kind of the card, not by what it lacks.
	type cardLink struct {
		Name  string `json:"name"`
		Other struct {
			Hidden     bool   `json:"hidden"`
			ID         string `json:"id"`
			Title      string `json:"title"`
			BoardTitle string `json:"board_title"`
			ListTitle  string `json:"list_title"`
		} `json:"other"`
	}
	var links []cardLink
	if card.BoardKind == boardKindInbox {
		out.Board = "Inbox"
	} else {
		view, err := c.board(ctx, card.BoardID)
		if err != nil {
			return getCardOut{}, err
		}
		if err := c.get(ctx, "/api/cards/"+card.ID+"/links", nil, &links); err != nil {
			return getCardOut{}, err
		}
		out.Board, out.List = view.Board.Title, view.listTitle(card.ListID)
	}
	if card.DueAt != nil {
		out.Due = *card.DueAt
	}
	if card.Marker != nil {
		out.Marker = *card.Marker
	}
	for _, l := range card.Labels {
		out.Labels = append(out.Labels, labelText(l))
	}
	for _, m := range card.Members {
		out.Members = append(out.Members, m.Name)
	}
	for _, cl := range card.Checklists {
		list := checklistOut{ID: cl.ID, Title: cl.Title, Items: []checklistItemOut{}}
		for _, item := range cl.Items {
			list.Items = append(list.Items, checklistItemOut{ID: item.ID, Text: item.Text, Done: item.Done})
		}
		out.Checklists = append(out.Checklists, list)
	}
	maxComments := in.MaxComments
	if maxComments <= 0 {
		maxComments = defaultComments
	}
	out.Reactions = describeReactions(card.Reactions)
	comments := card.Comments[max(0, len(card.Comments)-maxComments):]
	for _, cm := range comments {
		out.Comments = append(out.Comments, commentOut{ID: cm.ID, Author: cm.UserName, At: cm.CreatedAt, Body: cm.Body, Attachments: cm.Attachments, Reactions: describeReactions(cm.Reactions)})
	}
	for _, l := range links {
		out.Links = append(out.Links, cardLinkOut{
			Relation: l.Name, CardID: l.Other.ID, Title: l.Other.Title,
			Board: l.Other.BoardTitle, List: l.Other.ListTitle, Hidden: l.Other.Hidden,
		})
	}
	for _, a := range card.Attachments {
		out.Attachments = append(out.Attachments, attachmentOut{ID: a.ID, Filename: a.Filename, ContentType: a.ContentType, SizeBytes: a.SizeBytes})
	}
	return out, nil
}

type createCardIn struct {
	Board        string   `json:"board" jsonschema:"board id or title"`
	List         string   `json:"list" jsonschema:"list id or title on that board"`
	Title        string   `json:"title,omitempty" jsonschema:"card title; required unless a template card is given"`
	TemplateCard string   `json:"template_card,omitempty" jsonschema:"id of a template card of the board to copy; what you pass besides is added on top"`
	Description  string   `json:"description,omitempty" jsonschema:"Markdown"`
	Labels       []string `json:"labels,omitempty" jsonschema:"label names or ids of the board"`
	Due          string   `json:"due,omitempty" jsonschema:"RFC 3339 time or YYYY-MM-DD"`
	Members      []string `json:"members,omitempty" jsonschema:"board members, by name, email or user id, or \"me\" for yourself"`
}

type createCardOut struct {
	ID    string `json:"id"`
	Ref   string `json:"ref,omitempty"`
	Title string `json:"title"`
	List  string `json:"list"`
}

func createCard(ctx context.Context, c *Client, in createCardIn) (createCardOut, error) {
	boardID, err := c.resolveBoard(ctx, in.Board)
	if err != nil {
		return createCardOut{}, err
	}
	view, err := c.board(ctx, boardID)
	if err != nil {
		return createCardOut{}, err
	}
	// Resolve everything before the first write, so that a typo does not leave a half-made card.
	list, err := view.findList(in.List)
	if err != nil {
		return createCardOut{}, err
	}
	labelIDs, err := view.labelIDs(in.Labels)
	if err != nil {
		return createCardOut{}, err
	}
	memberIDs, err := c.memberIDs(ctx, view, in.Members)
	if err != nil {
		return createCardOut{}, err
	}
	patch := map[string]any{}
	if in.Description != "" {
		if patch["description"], err = c.tokenizeRefs(ctx, in.Description); err != nil {
			return createCardOut{}, err
		}
	}
	if in.Due != "" {
		due, err := parseDue(in.Due)
		if err != nil {
			return createCardOut{}, err
		}
		patch["due_at"] = due
	}

	body := map[string]string{"title": in.Title}
	if in.TemplateCard != "" {
		if body["template_id"], err = c.resolveCardID(ctx, in.TemplateCard); err != nil {
			return createCardOut{}, err
		}
	}
	var card apiCardDetail
	if err := c.post(ctx, "/api/lists/"+list.ID+"/cards", body, &card); err != nil {
		return createCardOut{}, err
	}
	// An automation of the list may have moved the card on.
	out := createCardOut{ID: card.ID, Ref: card.Ref, Title: card.Title, List: view.listTitle(card.ListID)}
	if err := applyCardChanges(ctx, c, card.ID, patch, labelIDs, nil, memberIDs, nil); err != nil {
		return out, fmt.Errorf("card %s was created, but not completely: %w", card.ID, err)
	}
	return out, nil
}

// applyCardChanges patches the card's fields and adds and removes labels and members.
func applyCardChanges(ctx context.Context, c *Client, cardID string, patch map[string]any,
	addLabels, removeLabels, addMembers, removeMembers []string,
) error {
	path := "/api/cards/" + cardID
	if len(patch) > 0 {
		if err := c.patch(ctx, path, patch, nil); err != nil {
			return err
		}
	}
	for _, id := range addLabels {
		if err := c.put(ctx, path+"/labels/"+id); err != nil {
			return err
		}
	}
	for _, id := range removeLabels {
		if err := c.delete(ctx, path+"/labels/"+id); err != nil {
			return err
		}
	}
	for _, id := range addMembers {
		if err := c.put(ctx, path+"/members/"+id); err != nil {
			return err
		}
	}
	for _, id := range removeMembers {
		if err := c.delete(ctx, path+"/members/"+id); err != nil {
			return err
		}
	}
	return nil
}

// memberIDs resolves board members like view.memberIDs, and "me" to the caller's own account.
// The API says who that is, so that it is the bot for a bot token.
func (c *Client) memberIDs(ctx context.Context, view *apiBoardView, refs []string) ([]string, error) {
	if !slices.Contains(refs, "me") {
		return view.memberIDs(refs)
	}
	var me struct {
		ID string `json:"id"`
	}
	if err := c.get(ctx, "/api/me", nil, &me); err != nil {
		return nil, err
	}
	resolved := slices.Clone(refs)
	for i, ref := range resolved {
		if ref == "me" {
			resolved[i] = me.ID
		}
	}
	return view.memberIDs(resolved)
}

type updateCardIn struct {
	CardID        string   `json:"card_id"`
	Title         *string  `json:"title,omitempty"`
	Description   *string  `json:"description,omitempty" jsonschema:"new Markdown description; replaces the old one"`
	Due           *string  `json:"due,omitempty" jsonschema:"RFC 3339 time or YYYY-MM-DD; an empty string clears the due date"`
	DueComplete   *bool    `json:"due_complete,omitempty" jsonschema:"mark the due date as done"`
	Archived      *bool    `json:"archived,omitempty" jsonschema:"true archives the card, false restores it"`
	IsTemplate    *bool    `json:"is_template,omitempty" jsonschema:"true marks the card as a template for new cards of the board, false unmarks it"`
	Marker        *string  `json:"marker,omitempty" jsonschema:"one emoji that shows in front of the card's title, for example ✅; an empty string clears it"`
	AddLabels     []string `json:"add_labels,omitempty" jsonschema:"label names or ids of the board"`
	RemoveLabels  []string `json:"remove_labels,omitempty"`
	AddMembers    []string `json:"add_members,omitempty" jsonschema:"board members, by name, email or user id, or \"me\" for yourself"`
	RemoveMembers []string `json:"remove_members,omitempty" jsonschema:"board members, by name, email or user id, or \"me\" for yourself"`
}

type updateCardOut struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

func updateCard(ctx context.Context, c *Client, in updateCardIn) (updateCardOut, error) {
	card, err := c.card(ctx, in.CardID)
	if err != nil {
		return updateCardOut{}, err
	}
	patch := map[string]any{}
	if in.Title != nil {
		patch["title"] = *in.Title
	}
	if in.Description != nil {
		if patch["description"], err = c.tokenizeRefs(ctx, *in.Description); err != nil {
			return updateCardOut{}, err
		}
	}
	if in.DueComplete != nil {
		patch["due_complete"] = *in.DueComplete
	}
	if in.Archived != nil {
		patch["archived"] = *in.Archived
	}
	if in.IsTemplate != nil {
		patch["is_template"] = *in.IsTemplate
	}
	if in.Marker != nil {
		if *in.Marker == "" {
			patch["marker"] = nil
		} else {
			patch["marker"] = *in.Marker
		}
	}
	if in.Due != nil {
		if *in.Due == "" {
			patch["due_at"] = nil
		} else if patch["due_at"], err = parseDue(*in.Due); err != nil {
			return updateCardOut{}, err
		}
	}

	var addLabels, removeLabels, addMembers, removeMembers []string
	if len(in.AddLabels)+len(in.RemoveLabels)+len(in.AddMembers)+len(in.RemoveMembers) > 0 {
		if card.BoardKind == boardKindInbox {
			return updateCardOut{}, errInboxCard
		}
		view, err := c.board(ctx, card.BoardID)
		if err != nil {
			return updateCardOut{}, err
		}
		for _, step := range []struct {
			into *[]string
			refs []string
			ids  func([]string) ([]string, error)
		}{
			{&addLabels, in.AddLabels, view.labelIDs},
			{&removeLabels, in.RemoveLabels, view.labelIDs},
			{&addMembers, in.AddMembers, func(refs []string) ([]string, error) { return c.memberIDs(ctx, view, refs) }},
			{&removeMembers, in.RemoveMembers, func(refs []string) ([]string, error) { return c.memberIDs(ctx, view, refs) }},
		} {
			if *step.into, err = step.ids(step.refs); err != nil {
				return updateCardOut{}, err
			}
		}
	}
	if err := applyCardChanges(ctx, c, card.ID, patch, addLabels, removeLabels, addMembers, removeMembers); err != nil {
		return updateCardOut{}, err
	}
	title := card.Title
	if in.Title != nil {
		title = *in.Title
	}
	return updateCardOut{ID: card.ID, Title: title}, nil
}

type moveCardIn struct {
	CardID   string `json:"card_id"`
	List     string `json:"list" jsonschema:"target list, id or title"`
	Board    string `json:"board,omitempty" jsonschema:"move to a list of this board (id, slug or title) instead of one of the card's own; the card gets that board's next number"`
	Position string `json:"position,omitempty" jsonschema:"top or bottom (default bottom)"`
	Index    *int   `json:"index,omitempty" jsonschema:"0-based place in the list, within the card's own board only; wins over position"`
}

type moveCardOut struct {
	ID   string `json:"id"`
	List string `json:"list" jsonschema:"the list the card is in now, which is not the one asked for when an automation of that list moved it on"`
	// AutomationRan is set when the list has an automation that ran: it may have changed the card, so read it again.
	AutomationRan bool `json:"automation_ran,omitempty"`
	// Ref and Board are set by a move to another board: the card's new reference and its board.
	Ref   string `json:"ref,omitempty" jsonschema:"the card's reference on its new board"`
	Board string `json:"board,omitempty" jsonschema:"the slug of the board the card is on now"`
	Note  string `json:"note,omitempty"`
}

func moveCard(ctx context.Context, c *Client, in moveCardIn) (moveCardOut, error) {
	card, err := c.card(ctx, in.CardID)
	if err != nil {
		return moveCardOut{}, err
	}
	if card.BoardKind == boardKindInbox {
		return moveCardOut{}, errInboxCard
	}
	if in.Board != "" {
		targetBoardID, err := c.resolveBoard(ctx, in.Board)
		if err != nil {
			return moveCardOut{}, err
		}
		if targetBoardID != card.BoardID {
			return moveCardToBoard(ctx, c, card, targetBoardID, in)
		}
	}
	view, err := c.board(ctx, card.BoardID)
	if err != nil {
		return moveCardOut{}, err
	}
	list, err := view.findList(in.List)
	if err != nil {
		return moveCardOut{}, err
	}
	index := math.MaxInt32
	switch {
	case in.Index != nil:
		index = *in.Index
	case in.Position == "top":
		index = 0
	case in.Position != "" && in.Position != "bottom":
		return moveCardOut{}, fmt.Errorf(`position must be "top" or "bottom", got %q`, in.Position)
	}
	body := map[string]any{"list_id": list.ID, "index": index}
	var moved struct {
		ListID        string `json:"list_id"`
		AutomationRan bool   `json:"automation_ran"`
	}
	if err := c.post(ctx, "/api/cards/"+card.ID+"/move", body, &moved); err != nil {
		return moveCardOut{}, err
	}
	return moveCardOut{ID: card.ID, List: view.listTitle(moved.ListID), AutomationRan: moved.AutomationRan}, nil
}

// moveCardToBoard is move_card for a list of another board: no index, since the card goes to an end
// of the list, and the answer names the card's new reference.
func moveCardToBoard(ctx context.Context, c *Client, card *apiCardDetail, targetBoardID string, in moveCardIn) (moveCardOut, error) {
	if in.Index != nil {
		return moveCardOut{}, errors.New("index only places a card within its own board; use position top or bottom for another board")
	}
	if in.Position != "" && in.Position != "top" && in.Position != "bottom" {
		return moveCardOut{}, fmt.Errorf(`position must be "top" or "bottom", got %q`, in.Position)
	}
	view, err := c.board(ctx, targetBoardID)
	if err != nil {
		return moveCardOut{}, err
	}
	list, err := view.findList(in.List)
	if err != nil {
		return moveCardOut{}, err
	}
	body := map[string]any{"list_id": list.ID}
	if in.Position != "" {
		body["placement"] = in.Position
	}
	var moved apiCardDetail
	if err := c.post(ctx, "/api/cards/"+card.ID+"/move-board", body, &moved); err != nil {
		return moveCardOut{}, err
	}
	return moveCardOut{
		ID: card.ID, List: view.listTitle(moved.ListID), Ref: moved.Ref, Board: view.Board.Slug,
		Note: fmt.Sprintf("%s is now %s; the old reference still opens the card for people who can read it on %s.", card.Ref, moved.Ref, view.Board.Title),
	}, nil
}

type addCommentIn struct {
	CardID string `json:"card_id"`
	Body   string `json:"body" jsonschema:"Markdown text"`
}

type idOut struct {
	ID string `json:"id"`
}

func addComment(ctx context.Context, c *Client, in addCommentIn) (idOut, error) {
	cardID, err := c.resolveCardID(ctx, in.CardID)
	if err != nil {
		return idOut{}, err
	}
	if err := requireID("card_id", cardID); err != nil {
		return idOut{}, err
	}
	body, err := c.tokenizeRefs(ctx, in.Body)
	if err != nil {
		return idOut{}, err
	}
	var comment idOut
	err = c.post(ctx, "/api/cards/"+cardID+"/comments", map[string]string{"body": body}, &comment)
	return comment, err
}

type watchCardIn struct {
	CardID   string `json:"card_id"`
	Watching bool   `json:"watching" jsonschema:"true watches the card, false stops watching it"`
}

func watchCard(ctx context.Context, c *Client, in watchCardIn) (watchOut, error) {
	cardID, err := c.resolveCardID(ctx, in.CardID)
	if err != nil {
		return watchOut{}, err
	}
	if err := requireID("card_id", cardID); err != nil {
		return watchOut{}, err
	}
	return setWatch(ctx, c, "/api/cards/"+cardID+"/watch", cardID, in.Watching)
}

type reactIn struct {
	Kind   string `json:"kind" jsonschema:"card, comment or chat_message"`
	ID     string `json:"id" jsonschema:"id of the card, comment or chat message"`
	Emoji  string `json:"emoji" jsonschema:"one emoji, for example 👍"`
	Remove bool   `json:"remove,omitempty" jsonschema:"take your reaction back instead of adding it"`
}

type reactOut struct {
	Reactions []string `json:"reactions" jsonschema:"all reactions of the item after the change"`
}

// reactPaths are the API paths of the items that take reactions, by the kind the tool names.
var reactPaths = map[string]string{"card": "cards", "comment": "comments", "chat_message": "chat/messages"}

func react(ctx context.Context, c *Client, in reactIn) (reactOut, error) {
	collection, ok := reactPaths[in.Kind]
	if !ok {
		return reactOut{}, fmt.Errorf("kind %q is not card, comment or chat_message", in.Kind)
	}
	if err := requireID("id", in.ID); err != nil {
		return reactOut{}, err
	}
	method := http.MethodPut
	if in.Remove {
		method = http.MethodDelete
	}
	emojiName, ok := emoji.Canonical(in.Emoji)
	if !ok {
		return reactOut{}, fmt.Errorf("emoji %q is not one emoji of the list", in.Emoji)
	}
	var groups []apiReaction
	err := c.call(ctx, method, "/api/"+collection+"/"+in.ID+"/reactions/"+url.PathEscape(emojiName), nil, nil, &groups)
	return reactOut{Reactions: describeReactions(groups)}, err
}

// describeReactions lists the groups as "👍 2 (Ada, Bob)".
func describeReactions(groups []apiReaction) []string {
	var lines []string
	for _, group := range groups {
		names := make([]string, len(group.Users))
		for i, who := range group.Users {
			names[i] = who.Name
		}
		lines = append(lines, fmt.Sprintf("%s %d (%s)", group.Emoji, group.Count, strings.Join(names, ", ")))
	}
	return lines
}
