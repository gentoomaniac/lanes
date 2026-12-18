package mcp

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	defaultNotifications = 20
	maxNotificationsPage = 50 // the API's own page cap
)

func registerChecklistTools(server *mcp.Server, clients ClientSource) {
	addTool(server, clients, "add_checklist",
		"Add a checklist to a card, optionally with its first items.", false, addChecklist)
	addTool(server, clients, "set_checklist_item",
		"Check or uncheck an item of a card's checklist, or add a new item. Find checklist and item ids with get_card.",
		false, setChecklistItem)
}

func registerLinkTools(server *mcp.Server, clients ClientSource) {
	addTool(server, clients, "list_link_types",
		"List the ways cards can be linked (for example 'blocks' / 'is blocked by'), global ones and those of a board.",
		true, listLinkTypes)
	addTool(server, clients, "link_cards",
		"Link card_id to other_card_id. link_type is one of the names from list_link_types, read from card_id's side: "+
			"'blocks' means card_id blocks other_card_id, 'is blocked by' the reverse.",
		false, linkCards)
}

func registerTalkTools(server *mcp.Server, clients ClientSource) {
	addTool(server, clients, "post_chat_message",
		"Post a message to a board's chat channel (Markdown), or reply to a message of it.", false, postChatMessage)
	addTool(server, clients, "list_notifications",
		"List your unread notifications (mentions, cards you were added to, due dates, changes to what you watch, chat messages if you turned them on), newest first.", true, listNotifications)
}

type addChecklistIn struct {
	CardID string   `json:"card_id"`
	Title  string   `json:"title"`
	Items  []string `json:"items,omitempty" jsonschema:"texts of the first items"`
}

type addChecklistOut struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Items int    `json:"items"`
}

func addChecklist(ctx context.Context, c *Client, in addChecklistIn) (addChecklistOut, error) {
	cardID, err := c.resolveCardID(ctx, in.CardID)
	if err != nil {
		return addChecklistOut{}, err
	}
	if err := requireID("card_id", cardID); err != nil {
		return addChecklistOut{}, err
	}
	var list apiChecklist
	if err := c.post(ctx, "/api/cards/"+cardID+"/checklists", map[string]string{"title": in.Title}, &list); err != nil {
		return addChecklistOut{}, err
	}
	out := addChecklistOut{ID: list.ID, Title: list.Title}
	for _, text := range in.Items {
		if err := c.post(ctx, "/api/checklists/"+list.ID+"/items", map[string]string{"text": text}, nil); err != nil {
			return out, fmt.Errorf("checklist %s was created with %d items, then: %w", list.ID, out.Items, err)
		}
		out.Items++
	}
	return out, nil
}

type setChecklistItemIn struct {
	CardID    string `json:"card_id"`
	Checklist string `json:"checklist,omitempty" jsonschema:"checklist id or title; may be left out when the card has one checklist"`
	Action    string `json:"action" jsonschema:"check, uncheck or add"`
	Item      string `json:"item" jsonschema:"item id or text for check and uncheck; the text of the new item for add"`
}

type checklistItemResultOut struct {
	Checklist string `json:"checklist"`
	ItemID    string `json:"item_id"`
	Text      string `json:"text"`
	Done      bool   `json:"done"`
}

func setChecklistItem(ctx context.Context, c *Client, in setChecklistItemIn) (checklistItemResultOut, error) {
	if in.Action != "check" && in.Action != "uncheck" && in.Action != "add" {
		return checklistItemResultOut{}, fmt.Errorf(`action must be "check", "uncheck" or "add", got %q`, in.Action)
	}
	card, err := c.card(ctx, in.CardID)
	if err != nil {
		return checklistItemResultOut{}, err
	}
	checklist, err := pickChecklist(card.Checklists, in.Checklist)
	if err != nil {
		return checklistItemResultOut{}, err
	}
	var item checklistItemOut
	if in.Action == "add" {
		err = c.post(ctx, "/api/checklists/"+checklist.ID+"/items", map[string]string{"text": in.Item}, &item)
	} else {
		var itemID string
		if itemID, err = pickItem(checklist, in.Item); err == nil {
			err = c.patch(ctx, "/api/checklist-items/"+itemID, map[string]bool{"done": in.Action == "check"}, &item)
		}
	}
	if err != nil {
		return checklistItemResultOut{}, err
	}
	return checklistItemResultOut{Checklist: checklist.Title, ItemID: item.ID, Text: item.Text, Done: item.Done}, nil
}

func pickChecklist(checklists []apiChecklist, ref string) (apiChecklist, error) {
	if ref == "" && len(checklists) == 1 {
		return checklists[0], nil
	}
	for _, cl := range checklists {
		if cl.ID == ref || (ref != "" && strings.EqualFold(cl.Title, ref)) {
			return cl, nil
		}
	}
	return apiChecklist{}, fmt.Errorf("no checklist %q on this card (it has %d; see get_card)", ref, len(checklists))
}

func pickItem(checklist apiChecklist, ref string) (string, error) {
	for _, item := range checklist.Items {
		if item.ID == ref || strings.EqualFold(item.Text, ref) {
			return item.ID, nil
		}
	}
	return "", fmt.Errorf("no item %q in checklist %q", ref, checklist.Title)
}

type apiLinkType struct {
	ID           string `json:"id"`
	OutwardName  string `json:"outward_name"`
	InwardName   string `json:"inward_name"`
	Symmetric    bool   `json:"symmetric"`
	BlocksTarget bool   `json:"blocks_target"`
}

type listLinkTypesIn struct {
	Board string `json:"board,omitempty" jsonschema:"also include the link types of this board (id or title)"`
}

type linkTypeOut struct {
	Name        string `json:"name" jsonschema:"use as link_type in link_cards"`
	ReverseName string `json:"reverse_name" jsonschema:"how the other card sees the link; also accepted as link_type"`
	Blocks      bool   `json:"blocks,omitempty" jsonschema:"the target card counts as blocked"`
}

type listLinkTypesOut struct {
	LinkTypes []linkTypeOut `json:"link_types"`
}

func fetchLinkTypes(ctx context.Context, c *Client, boardID string) ([]apiLinkType, error) {
	var types []apiLinkType
	err := c.get(ctx, "/api/link-types", queryOf("board_id", boardID), &types)
	return types, err
}

func listLinkTypes(ctx context.Context, c *Client, in listLinkTypesIn) (listLinkTypesOut, error) {
	boardID := ""
	if in.Board != "" {
		var err error
		if boardID, err = c.resolveBoard(ctx, in.Board); err != nil {
			return listLinkTypesOut{}, err
		}
	}
	types, err := fetchLinkTypes(ctx, c, boardID)
	if err != nil {
		return listLinkTypesOut{}, err
	}
	out := listLinkTypesOut{LinkTypes: []linkTypeOut{}}
	for _, t := range types {
		out.LinkTypes = append(out.LinkTypes, linkTypeOut{Name: t.OutwardName, ReverseName: t.InwardName, Blocks: t.BlocksTarget})
	}
	return out, nil
}

type linkCardsIn struct {
	CardID      string `json:"card_id"`
	OtherCardID string `json:"other_card_id"`
	LinkType    string `json:"link_type" jsonschema:"link type name, for example 'blocks'"`
}

type linkCardsOut struct {
	ID       string `json:"id"`
	Relation string `json:"relation"`
}

func linkCards(ctx context.Context, c *Client, in linkCardsIn) (linkCardsOut, error) {
	card, err := c.card(ctx, in.CardID)
	if err != nil {
		return linkCardsOut{}, err
	}
	otherCardID, err := c.resolveCardID(ctx, in.OtherCardID)
	if err != nil {
		return linkCardsOut{}, err
	}
	if err := requireID("other_card_id", otherCardID); err != nil {
		return linkCardsOut{}, err
	}
	types, err := fetchLinkTypes(ctx, c, card.BoardID)
	if err != nil {
		return linkCardsOut{}, err
	}
	var linkTypeID, direction string
	var names []string
	for _, t := range types {
		names = append(names, t.OutwardName)
		switch {
		case strings.EqualFold(t.OutwardName, in.LinkType):
			linkTypeID, direction = t.ID, "outward"
		case strings.EqualFold(t.InwardName, in.LinkType):
			linkTypeID, direction = t.ID, "inward"
		default:
			continue
		}
		break
	}
	if linkTypeID == "" {
		return linkCardsOut{}, fmt.Errorf("no link type %q (types: %s)", in.LinkType, strings.Join(names, ", "))
	}
	var link struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	body := map[string]string{"link_type_id": linkTypeID, "other_card_id": otherCardID, "direction": direction}
	if err := c.post(ctx, "/api/cards/"+card.ID+"/links", body, &link); err != nil {
		return linkCardsOut{}, err
	}
	return linkCardsOut{ID: link.ID, Relation: link.Name}, nil
}

type postChatMessageIn struct {
	Board   string `json:"board" jsonschema:"board id or title"`
	Body    string `json:"body" jsonschema:"Markdown message"`
	ReplyTo string `json:"reply_to,omitempty" jsonschema:"id of a message to reply to"`
}

func postChatMessage(ctx context.Context, c *Client, in postChatMessageIn) (idOut, error) {
	boardID, err := c.resolveBoard(ctx, in.Board)
	if err != nil {
		return idOut{}, err
	}
	var channels []struct {
		ID      string  `json:"id"`
		Kind    string  `json:"kind"`
		BoardID *string `json:"board_id"`
	}
	if err := c.get(ctx, "/api/chat/channels", nil, &channels); err != nil {
		return idOut{}, err
	}
	for _, channel := range channels {
		if channel.Kind != "board" || channel.BoardID == nil || *channel.BoardID != boardID {
			continue
		}
		text, err := c.tokenizeRefs(ctx, in.Body)
		if err != nil {
			return idOut{}, err
		}
		body := map[string]any{"body": text}
		if in.ReplyTo != "" {
			if err := requireID("reply_to", in.ReplyTo); err != nil {
				return idOut{}, err
			}
			body["parent_id"] = in.ReplyTo
		}
		var message idOut
		err = c.post(ctx, "/api/chat/channels/"+channel.ID+"/messages", body, &message)
		return message, err
	}
	return idOut{}, fmt.Errorf("you have no chat channel for this board")
}

type listNotificationsIn struct {
	Limit  int    `json:"limit,omitempty" jsonschema:"how many to return (default 20)"`
	Before string `json:"before,omitempty" jsonschema:"next_before of the previous page, to get older ones"`
}

type notificationOut struct {
	ID     int64  `json:"id"`
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
	At     string `json:"at"`
	Actor  string `json:"actor,omitempty"`
	CardID string `json:"card_id,omitempty"`
	Card   string `json:"card,omitempty"`
	Board  string `json:"board,omitempty"`
	Team   string `json:"team,omitempty"`
	// Excerpt is the start of the chat message of a chat notification.
	Excerpt string `json:"excerpt,omitempty"`
}

type listNotificationsOut struct {
	Notifications []notificationOut `json:"notifications"`
	NextBefore    string            `json:"next_before,omitempty" jsonschema:"pass as before to get the next page"`
}

func listNotifications(ctx context.Context, c *Client, in listNotificationsIn) (listNotificationsOut, error) {
	limit := in.Limit
	if limit <= 0 {
		limit = defaultNotifications
	}
	query := queryOf("unread", "1", "limit", strconv.Itoa(limit))
	if in.Before != "" {
		query.Set("before", in.Before)
	}
	var page struct {
		Notifications []struct {
			ID        int64  `json:"id"`
			Kind      string `json:"kind"`
			Reason    string `json:"reason"`
			CreatedAt string `json:"created_at"`
			Actor     *struct {
				Name string `json:"name"`
			} `json:"actor"`
			Card  *struct{ ID, Title string } `json:"card"`
			Board *struct{ Title string }     `json:"board"`
			Team  *struct{ Title string }     `json:"team"`
			Data  struct{ Excerpt string }    `json:"data"`
		} `json:"notifications"`
		HasMore bool `json:"has_more"`
	}
	if err := c.get(ctx, "/api/notifications", query, &page); err != nil {
		return listNotificationsOut{}, err
	}
	out := listNotificationsOut{Notifications: []notificationOut{}}
	for _, n := range page.Notifications {
		entry := notificationOut{ID: n.ID, Kind: n.Kind, Reason: n.Reason, At: n.CreatedAt}
		if n.Actor != nil {
			entry.Actor = n.Actor.Name
		}
		if n.Card != nil {
			entry.CardID, entry.Card = n.Card.ID, n.Card.Title
		}
		if n.Board != nil {
			entry.Board = n.Board.Title
		}
		if n.Team != nil {
			entry.Team = n.Team.Title
		}
		entry.Excerpt = n.Data.Excerpt
		out.Notifications = append(out.Notifications, entry)
	}
	if page.HasMore && len(out.Notifications) > 0 {
		out.NextBefore = strconv.FormatInt(out.Notifications[len(out.Notifications)-1].ID, 10)
	}
	return out, nil
}
