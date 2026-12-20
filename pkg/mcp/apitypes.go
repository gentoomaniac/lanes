package mcp

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

// The API's answers, reduced to the fields the tools use.

type apiBoard struct {
	ID         string  `json:"id"`
	Title      string  `json:"title"`
	Slug       string  `json:"slug"`
	TeamID     *string `json:"owner_team_id"`
	Visibility string  `json:"visibility"`
	Archived   bool    `json:"archived"`
	Starred    bool    `json:"starred"`
	IsTemplate bool    `json:"is_template"`
}

type apiBoardListing struct {
	Personal []apiBoard `json:"personal"`
	Teams    []struct {
		Team struct {
			Name string `json:"name"`
		} `json:"team"`
		Boards []apiBoard `json:"boards"`
	} `json:"teams"`
	Shared    []apiBoard `json:"shared"`
	Templates []apiBoard `json:"templates"`
}

type apiLabel struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

type apiBoardMember struct {
	UserID string `json:"user_id"`
	Name   string `json:"name"`
	Email  string `json:"email"`
	Role   string `json:"role"`
}

type apiList struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Archived bool   `json:"archived"`
	IsDone   bool   `json:"is_done"`
	// HasAutomation: a card added to the list triggers a stored rule, see "List automation" in docs/design.md.
	HasAutomation bool `json:"has_automation"`
	// CleanupDays: cards that have been in the list for more than this many days are archived; nil: no clean-up.
	CleanupDays *int `json:"cleanup_days"`
}

type apiCardSummary struct {
	ID             string   `json:"id"`
	Ref            string   `json:"ref"`
	ListID         string   `json:"list_id"`
	Title          string   `json:"title"`
	Position       float64  `json:"position"`
	HasDescription bool     `json:"has_description"`
	DueAt          *string  `json:"due_at"`
	DueComplete    bool     `json:"due_complete"`
	Archived       bool     `json:"archived"`
	Marker         *string  `json:"marker"`
	LabelIDs       []string `json:"label_ids"`
	MemberIDs      []string `json:"member_ids"`
	ChecklistTotal int      `json:"checklist_total"`
	ChecklistDone  int      `json:"checklist_done"`
	CommentCount   int      `json:"comment_count"`
	Blocked        bool     `json:"blocked"`
}

type apiBoardView struct {
	Board   apiBoard         `json:"board"`
	MyRole  string           `json:"my_role"`
	Members []apiBoardMember `json:"members"`
	Labels  []apiLabel       `json:"labels"`
	Lists   []apiList        `json:"lists"`
	Cards   []apiCardSummary `json:"cards"`
}

type apiChecklist struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Items []struct {
		ID   string `json:"id"`
		Text string `json:"text"`
		Done bool   `json:"done"`
	} `json:"items"`
}

type apiReaction struct {
	Emoji string `json:"emoji"`
	Count int    `json:"count"`
	Users []struct {
		Name string `json:"name"`
	} `json:"users"`
}

type apiCardDetail struct {
	apiCardSummary
	Reactions []apiReaction `json:"reactions"`
	BoardID   string        `json:"board_id"`
	// BoardKind is "inbox" for a card of the caller's personal inbox, which has no board view
	// and no links to read.
	BoardKind   string     `json:"board_kind"`
	Description string     `json:"description"`
	Labels      []apiLabel `json:"labels"`
	Members     []struct {
		UserID string `json:"user_id"`
		Name   string `json:"name"`
	} `json:"members"`
	Checklists []apiChecklist `json:"checklists"`
	Comments   []struct {
		ID        string `json:"id"`
		UserName  string `json:"user_name"`
		Body      string `json:"body"`
		CreatedAt string `json:"created_at"`
		// Attachments are the files added through the comment box.
		Attachments []attachmentOut `json:"attachments"`
		Reactions   []apiReaction   `json:"reactions"`
	} `json:"comments"`
	Attachments []struct {
		ID          string `json:"id"`
		Filename    string `json:"filename"`
		ContentType string `json:"content_type"`
		SizeBytes   int64  `json:"size_bytes"`
	} `json:"attachments"`
}

// boardKindInbox is the board_kind of a card of the caller's personal inbox.
const boardKindInbox = "inbox"

func (c *Client) board(ctx context.Context, id string) (*apiBoardView, error) {
	var view apiBoardView
	if err := c.get(ctx, "/api/boards/"+id, nil, &view); err != nil {
		return nil, err
	}
	slices.SortFunc(view.Cards, func(a, b apiCardSummary) int { return cmp.Compare(a.Position, b.Position) })
	return &view, nil
}

func (c *Client) card(ctx context.Context, id string) (*apiCardDetail, error) {
	id, err := c.resolveCardID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !isID(id) {
		return nil, fmt.Errorf("card_id %q is not a card id or a reference like LT-42; find cards with get_board or search_cards", id)
	}
	var card apiCardDetail
	if err := c.get(ctx, "/api/cards/"+id, nil, &card); err != nil {
		return nil, err
	}
	return &card, nil
}

// boards lists every board the user can see, each with the name of its team ("" if none).
func (c *Client) boards(ctx context.Context) ([]boardWithTeam, error) {
	var listing apiBoardListing
	if err := c.get(ctx, "/api/boards", nil, &listing); err != nil {
		return nil, err
	}
	var all []boardWithTeam
	for _, b := range listing.Personal {
		all = append(all, boardWithTeam{b, ""})
	}
	for _, group := range listing.Teams {
		for _, b := range group.Boards {
			all = append(all, boardWithTeam{b, group.Team.Name})
		}
	}
	for _, b := range listing.Shared {
		all = append(all, boardWithTeam{b, ""})
	}
	for _, b := range listing.Templates {
		all = append(all, boardWithTeam{b, ""})
	}
	return all, nil
}

type boardWithTeam struct {
	apiBoard
	Team string
}

// resolveBoard turns a board id, slug or title into an id. A word that is the slug of one board
// and the title of another is ambiguous: the tool says so and asks for the id.
func (c *Client) resolveBoard(ctx context.Context, ref string) (string, error) {
	if isID(ref) {
		return ref, nil
	}
	if ref == "" {
		return "", fmt.Errorf("board is required (an id, a slug or a title)")
	}
	slugBoardID, err := c.resolveBoardSlug(ctx, ref)
	if err != nil {
		return "", err
	}
	all, err := c.boards(ctx)
	if err != nil {
		return "", err
	}
	var matches []boardWithTeam
	for _, b := range all {
		if strings.EqualFold(b.Title, ref) {
			matches = append(matches, b)
		}
	}
	if slugBoardID != "" && (len(matches) == 0 || (len(matches) == 1 && matches[0].ID == slugBoardID)) {
		return slugBoardID, nil
	}
	if slugBoardID != "" {
		matches = append(matches, boardWithTeam{apiBoard: apiBoard{ID: slugBoardID}})
	}
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("no board titled %q (and none with that slug); see list_boards", ref)
	case 1:
		return matches[0].ID, nil
	}
	ids := make([]string, len(matches))
	for i, b := range matches {
		ids[i] = b.ID
	}
	return "", fmt.Errorf("%d boards are named %q by slug or title, use an id: %s", len(matches), ref, strings.Join(ids, ", "))
}

// findList turns a list id or title into the list. A title needs the board; an id does not.
func (c *Client) findList(ctx context.Context, boardRef, ref string) (apiList, error) {
	if isID(ref) {
		return apiList{ID: ref}, nil
	}
	boardID, err := c.resolveBoard(ctx, boardRef)
	if err != nil {
		return apiList{}, fmt.Errorf("a list given by title needs its board: %w", err)
	}
	view, err := c.board(ctx, boardID)
	if err != nil {
		return apiList{}, err
	}
	return view.findList(ref)
}

// findList matches a list of the board by id or title (ignoring case, skipping archived lists).
func (v *apiBoardView) findList(ref string) (apiList, error) {
	var matches []apiList
	var titles []string
	for _, l := range v.Lists {
		if l.Archived {
			continue
		}
		titles = append(titles, l.Title)
		if l.ID == ref || strings.EqualFold(l.Title, ref) {
			matches = append(matches, l)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return apiList{}, fmt.Errorf("no list %q on this board (lists: %s)", ref, strings.Join(titles, ", "))
	}
	return apiList{}, fmt.Errorf("%d lists are titled %q on this board, use the id", len(matches), ref)
}

func (v *apiBoardView) listTitle(id string) string {
	for _, l := range v.Lists {
		if l.ID == id {
			return l.Title
		}
	}
	return ""
}

// labelIDs maps label ids or names to ids.
func (v *apiBoardView) labelIDs(refs []string) ([]string, error) {
	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		i := slices.IndexFunc(v.Labels, func(l apiLabel) bool {
			return l.ID == ref || strings.EqualFold(l.Name, ref) || (l.Name == "" && strings.EqualFold(l.Color, ref))
		})
		if i < 0 {
			names := make([]string, len(v.Labels))
			for j, l := range v.Labels {
				names[j] = labelText(l)
			}
			return nil, fmt.Errorf("no label %q on this board (labels: %s)", ref, strings.Join(names, ", "))
		}
		ids = append(ids, v.Labels[i].ID)
	}
	return ids, nil
}

// memberIDs maps user ids, emails or names of board members to user ids. An id wins; a name or
// email that fits several members is refused, so that no tool acts on the wrong person.
func (v *apiBoardView) memberIDs(refs []string) ([]string, error) {
	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		if i := slices.IndexFunc(v.Members, func(m apiBoardMember) bool { return m.UserID == ref }); i >= 0 {
			ids = append(ids, v.Members[i].UserID)
			continue
		}
		var matches []string
		for _, m := range v.Members {
			if strings.EqualFold(m.Email, ref) || strings.EqualFold(m.Name, ref) {
				matches = append(matches, m.UserID)
			}
		}
		switch len(matches) {
		case 1:
			ids = append(ids, matches[0])
		case 0:
			names := make([]string, len(v.Members))
			for j, m := range v.Members {
				names[j] = m.Name
			}
			return nil, fmt.Errorf("%q is not a member of this board (members: %s)", ref, strings.Join(names, ", "))
		default:
			return nil, fmt.Errorf("%q matches %d members (ids %s); use the user id or email", ref, len(matches), strings.Join(matches, ", "))
		}
	}
	return ids, nil
}

// parseDue accepts RFC 3339 or a plain date (taken as noon UTC, so that it stays on that day in
// most time zones) and returns RFC 3339.
func parseDue(s string) (string, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.Format(time.RFC3339), nil
	}
	if t, err := time.Parse(time.DateOnly, s); err == nil {
		return t.Add(12 * time.Hour).Format(time.RFC3339), nil
	}
	return "", fmt.Errorf("due %q is neither RFC 3339 (2026-12-31T17:00:00Z) nor a date (2026-12-31)", s)
}

func queryOf(pairs ...string) url.Values {
	q := url.Values{}
	for i := 0; i+1 < len(pairs); i += 2 {
		q.Set(pairs[i], pairs[i+1])
	}
	return q
}
