package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A resource is a read-only view of what a tool returns, built by the same function and called
// with the same Client, so it takes the same API path and the same permission checks.

const (
	resourceMIMEType = "application/json"
	// maxResourceBytes caps the JSON of a resource. A client that reads a resource cannot page
	// it, so past the cap the handler cuts the content instead of failing.
	maxResourceBytes = 256 << 10
	// truncationNoteBytes leaves room for the truncated flag and the note of a cut.
	truncationNoteBytes = 512

	boardsURI        = "lanes://boards"
	inboxURI         = "lanes://inbox"
	notificationsURI = "lanes://notifications"
	boardURIPrefix   = "lanes://board/"
	cardURIPrefix    = "lanes://card/"
	boardURITemplate = boardURIPrefix + "{board}"
	cardURITemplate  = cardURIPrefix + "{card}"
)

// truncation is set on a resource whose content was cut; the tools' output does not have it.
type truncation struct {
	Truncated bool   `json:"truncated,omitempty"`
	Note      string `json:"note,omitempty"`
}

type boardsResource struct {
	listBoardsOut
	truncation
}

type inboxResource struct {
	listInboxOut
	truncation
}

type notificationsResource struct {
	listNotificationsOut
	truncation
}

type boardResource struct {
	getBoardOut
	truncation
}

type cardResource struct {
	getCardOut
	truncation
}

func registerResources(server *mcp.Server, clients ClientSource) {
	server.AddResource(&mcp.Resource{
		URI: boardsURI, Name: "boards", MIMEType: resourceMIMEType,
		Description: "The boards you can see: id, slug, title, visibility, team, whether it is a template. The same as list_boards. Read this to find boards.",
	}, resourceHandler(clients, readBoards))
	server.AddResource(&mcp.Resource{
		URI: inboxURI, Name: "inbox", MIMEType: resourceMIMEType,
		Description: "Your personal inbox, a private list of cards that only you see, newest first. The same as list_inbox. A bot has no inbox.",
	}, resourceHandler(clients, readInbox))
	server.AddResource(&mcp.Resource{
		URI: notificationsURI, Name: "notifications", MIMEType: resourceMIMEType,
		Description: "Your unread notifications, newest first: mentions, cards you were added to, due dates, changes to what you watch. The same as list_notifications.",
	}, resourceHandler(clients, readNotifications))
	server.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: boardURITemplate, Name: "board", MIMEType: resourceMIMEType,
		Description: "One board: its lists with their cards, labels and members. The same as get_board. {board} is the board's id or slug (LT), not its title.",
	}, resourceHandler(clients, readBoard))
	server.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: cardURITemplate, Name: "card", MIMEType: resourceMIMEType,
		Description: "One card in full: description, checklists, latest comments, links, attachment metadata. The same as get_card. {card} is the card's id or reference (LT-42).",
	}, resourceHandler(clients, readCard))
}

// resourceHandler adapts a function that builds the document of a resource, so that every
// resource gets its client, its deadline and its not-found answer the same way.
func resourceHandler(clients ClientSource, read func(ctx context.Context, c *Client, uri string) ([]byte, error)) mcp.ResourceHandler {
	return func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		uri := req.Params.URI
		ctx, cancel := context.WithTimeout(ctx, toolTimeout)
		defer cancel()
		c, err := clients(req.GetExtra())
		if err != nil {
			return nil, err
		}
		document, err := read(ctx, c.readOnly(), uri)
		if err != nil {
			return nil, resourceError(uri, err)
		}
		return &mcp.ReadResourceResult{
			// The document is the reader's own view, which a shared cache must not keep.
			Cacheable: mcp.Cacheable{CacheScope: "private"},
			Contents:  []*mcp.ResourceContents{{URI: uri, MIMEType: resourceMIMEType, Text: string(document)}},
		}, nil
	}
}

// errNoSuchResource is what a URI that names nothing the reader may know leads to.
var errNoSuchResource = errors.New("no such resource")

// resourceVariable returns the decoded value of the template variable after prefix. Anything
// that is not exactly one path segment (more segments, a query, a fragment) names nothing.
func resourceVariable(uri, prefix string) (string, error) {
	rest, ok := strings.CutPrefix(uri, prefix)
	if !ok || strings.ContainsAny(rest, "/?#") {
		return "", errNoSuchResource
	}
	value, err := url.PathUnescape(rest)
	if err != nil {
		return "", errNoSuchResource
	}
	return value, nil
}

func readBoards(ctx context.Context, c *Client, _ string) ([]byte, error) {
	out, err := listBoards(ctx, c, listBoardsIn{Limit: maxBoardsPage})
	if err != nil {
		return nil, err
	}
	resource := &boardsResource{listBoardsOut: out}
	if out.More {
		resource.Truncated, resource.Note = true, fmt.Sprintf("only the first %d boards are listed; list_boards pages through the rest", maxBoardsPage)
	}
	return marshalWithinCap(ctx, resource, "list_boards", resource.dropBoards)
}

// dropBoards halves the boards, from the end, and says whether there was a board to drop.
func (b *boardsResource) dropBoards(int) bool {
	if len(b.Boards) == 0 {
		return false
	}
	b.Boards = b.Boards[:len(b.Boards)/2]
	b.More = true
	b.Truncated, b.Note = true, "boards were left out to fit the size limit; list_boards pages through them"
	return true
}

func readInbox(ctx context.Context, c *Client, _ string) ([]byte, error) {
	resource, err := fetchInbox(ctx, c)
	if err != nil {
		return nil, err
	}
	return marshalWithinCap(ctx, resource, "list_inbox", resource.dropCards)
}

// fetchInbox reads the newest maxInboxPage cards of the inbox.
func fetchInbox(ctx context.Context, c *Client) (*inboxResource, error) {
	out, err := listInbox(ctx, c, listInboxIn{Limit: maxInboxPage})
	if err != nil {
		return nil, err
	}
	resource := &inboxResource{listInboxOut: out}
	if out.Total > len(out.Cards) {
		resource.Truncated, resource.Note = true, fmt.Sprintf("only the newest %d cards are listed; list_inbox with an offset reads the rest", maxInboxPage)
	}
	return resource, nil
}

// dropCards halves the cards, from the end, and says whether there was a card to drop.
func (i *inboxResource) dropCards(int) bool {
	if len(i.Cards) == 0 {
		return false
	}
	i.Cards = i.Cards[:len(i.Cards)/2]
	i.Truncated, i.Note = true, "cards were left out to fit the size limit; list_inbox reads the inbox in pages"
	return true
}

func readNotifications(ctx context.Context, c *Client, _ string) ([]byte, error) {
	out, err := listNotifications(ctx, c, listNotificationsIn{Limit: maxNotificationsPage})
	if err != nil {
		return nil, err
	}
	resource := &notificationsResource{listNotificationsOut: out}
	if out.NextBefore != "" {
		resource.Truncated, resource.Note = true, fmt.Sprintf("only the newest %d unread notifications are listed; list_notifications with before reads the rest", maxNotificationsPage)
	}
	return marshalWithinCap(ctx, resource, "list_notifications", resource.dropNotifications)
}

// dropNotifications halves the notifications, from the end, and says whether there was one to drop.
func (n *notificationsResource) dropNotifications(int) bool {
	if len(n.Notifications) == 0 {
		return false
	}
	n.Notifications = n.Notifications[:len(n.Notifications)/2]
	n.Truncated, n.Note = true, "notifications were left out to fit the size limit; list_notifications reads them in pages"
	return true
}

// resolveBoardURI returns the id of the board a board resource names.
func resolveBoardURI(ctx context.Context, c *Client, uri string) (string, error) {
	ref, err := resourceVariable(uri, boardURIPrefix)
	if err != nil {
		return "", err
	}
	// A slug goes through the slug lookup only, never resolveBoard, which would also take a
	// title and answer with different errors.
	boardID := ref
	if !isID(ref) {
		if boardID, err = c.resolveBoardSlug(ctx, ref); err != nil {
			return "", err
		}
	}
	if boardID == "" {
		return "", errNoSuchResource
	}
	return boardID, nil
}

func readBoard(ctx context.Context, c *Client, uri string) ([]byte, error) {
	boardID, err := resolveBoardURI(ctx, c, uri)
	if err != nil {
		return nil, err
	}
	out, err := getBoard(ctx, c, getBoardIn{Board: boardID})
	if err != nil {
		return nil, err
	}
	return marshalBoard(ctx, &boardResource{getBoardOut: out})
}

// marshalBoard marshals a board within the cap. The cards are budgeted first, by what each one
// weighs alone, so that a board of thousands of cards is not serialized whole just to be cut.
func marshalBoard(ctx context.Context, board *boardResource) ([]byte, error) {
	if err := board.fitBudget(ctx); err != nil {
		return nil, err
	}
	return marshalWithinCap(ctx, board, "get_board", board.dropCards)
}

// fitBudget drops cards from the end of the lists, one list after the other, until the sizes of
// the cards and of the rest of the board fit the cap. A board whose budgeting was cancelled is
// half-emptied and must be discarded.
func (b *boardResource) fitBudget(ctx context.Context) error {
	cardSizes := make([][]int, len(b.Lists))
	cardsTotal := 0
	allCards := make([][]boardCardOut, len(b.Lists))
	for i := range b.Lists {
		allCards[i] = b.Lists[i].Cards
		for _, card := range b.Lists[i].Cards {
			if err := ctx.Err(); err != nil {
				return err
			}
			data, err := json.Marshal(card)
			if err != nil {
				return err
			}
			cardSizes[i] = append(cardSizes[i], len(data)+1)
			cardsTotal += len(data) + 1
		}
		b.Lists[i].Cards = []boardCardOut{}
	}
	rest, err := json.Marshal(b)
	for i := range b.Lists {
		b.Lists[i].Cards = allCards[i]
	}
	if err != nil {
		return err
	}
	// The note of a cut is not in rest yet.
	budget := maxResourceBytes - len(rest) - truncationNoteBytes
	for cardsTotal > budget {
		if err := ctx.Err(); err != nil {
			return err
		}
		dropped := false
		for i := range b.Lists {
			if n := len(b.Lists[i].Cards); n > 0 && cardsTotal > budget {
				b.Lists[i].Cards = b.Lists[i].Cards[:n-1]
				cardsTotal -= cardSizes[i][n-1]
				dropped = true
			}
		}
		if !dropped {
			break
		}
		b.markCardsDropped()
	}
	return nil
}

// dropCards halves the cards of every list, from the end, and says whether there was a card to
// drop. card_count still says how many cards a list has.
func (b *boardResource) dropCards(int) bool {
	dropped := false
	for i := range b.Lists {
		cards := b.Lists[i].Cards
		if len(cards) > 0 {
			b.Lists[i].Cards = cards[:len(cards)/2]
			dropped = true
		}
	}
	if dropped {
		b.markCardsDropped()
	}
	return dropped
}

func (b *boardResource) markCardsDropped() {
	b.Truncated, b.Note = true, "cards were left out of the lists to fit the size limit; get_board with a list reads one list in full"
}

// resolveCardURI returns the id of the card a card resource names.
func resolveCardURI(ctx context.Context, c *Client, uri string) (string, error) {
	ref, err := resourceVariable(uri, cardURIPrefix)
	if err != nil {
		return "", err
	}
	if isID(ref) {
		return ref, nil
	}
	if !cardRefPattern.MatchString(ref) {
		return "", errNoSuchResource
	}
	cardID, isFound, err := c.findCardByRef(ctx, ref)
	if err != nil {
		return "", err
	}
	if !isFound {
		return "", errNoSuchResource
	}
	return cardID, nil
}

func readCard(ctx context.Context, c *Client, uri string) ([]byte, error) {
	cardID, err := resolveCardURI(ctx, c, uri)
	if err != nil {
		return nil, err
	}
	out, err := getCard(ctx, c, getCardIn{CardID: cardID})
	if err != nil {
		return nil, err
	}
	resource := &cardResource{getCardOut: out}
	return marshalWithinCap(ctx, resource, "get_card", resource.cut)
}

// cut takes out the oldest comment, or when there is none left, about excessBytes of the end of
// the description, and says whether it cut anything.
func (c *cardResource) cut(excessBytes int) bool {
	switch {
	case len(c.Comments) > 0:
		c.Comments = c.Comments[1:]
	case c.Description != "":
		c.Description = cutTail(c.Description, excessBytes)
	default:
		return false
	}
	c.Truncated, c.Note = true, "comments and the end of the description were left out to fit the size limit; get_card has the latest comments"
	return true
}

// cutTail takes about excessBytes off the end of text, on a character boundary.
func cutTail(text string, excessBytes int) string {
	keep := max(len(text)-excessBytes, 0)
	for keep > 0 && !utf8.RuneStart(text[keep]) {
		keep--
	}
	return text[:keep]
}

// marshalPassed is called for every pass of marshalWithinCap over the whole document; a test
// counts them.
var marshalPassed = func() {}

// marshalWithinCap marshals document, and while it is over maxResourceBytes asks cut to take
// something out of it (told by how many bytes the document is too big) until it fits. When
// nothing is left to cut, the error names the tool that returns the document in pages.
func marshalWithinCap(ctx context.Context, document any, tool string, cut func(excessBytes int) bool) ([]byte, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		marshalPassed()
		data, err := json.Marshal(document)
		if err != nil || len(data) <= maxResourceBytes {
			return data, err
		}
		if !cut(len(data) - maxResourceBytes) {
			return nil, fmt.Errorf("this is larger than %d KiB even after cutting; the %s tool reads it", maxResourceBytes>>10, tool)
		}
	}
}
