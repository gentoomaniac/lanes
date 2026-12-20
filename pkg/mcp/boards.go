package mcp

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	defaultBoardsPage = 50
	maxBoardsPage     = 200
	// defaultCardsPerList keeps get_board small on big boards; the rest is counted.
	defaultCardsPerList = 50
)

func registerBoardTools(server *mcp.Server, clients ClientSource) {
	addTool(server, clients, "list_boards",
		"List the boards you can see, with id, title, visibility and team. Use the id or the title as `board` in other tools. Paged with limit and offset.",
		true, listBoards)
	addTool(server, clients, "get_board",
		"Read one board: its lists in order, each with its cards (id, title, labels, due date, members), plus the board's labels and members. "+
			"Use it to find card ids and to see what is where. Long lists are cut at max_cards_per_list; pass `list` to read only one list in full.",
		true, getBoard)
	addTool(server, clients, "update_board",
		"Rename a board, mark it as a template (or not), or set who can read it with `visibility` (owners only): members (default), "+
			"instance (every logged-in account) or world (anyone with the link, without login). world publishes the board and its cards, "+
			"so set it only when the person you work for asks. (Boards have no description field; record a project's purpose on a card instead.)",
		false, updateBoard)
	addTool(server, clients, "star_board",
		"Star a board for yourself (list_boards shows `starred`), or remove the star. Members of the board only.",
		false, starBoard)
	addTool(server, clients, "watch_board",
		"Watch a board to get notifications about its changes, or stop watching it. Members of the board, viewers included. Give the board by id, slug or title.",
		false, watchBoard)
	addTool(server, clients, "create_label",
		"Add a label to a board. Colours: "+labelColors+". Labels without a name show as their colour.",
		false, createLabel)
	addTool(server, clients, "update_label",
		"Rename or recolour a board's label. Give the label by id, name or colour, with its board.",
		false, updateLabel)
	addTool(server, clients, "create_board",
		"Create a board. Without team_id it is a personal board; visibility is optional and defaults to members. "+
			"With `template` (a board marked as a template, see list_boards) the new board copies its labels, lists and cards; the title then defaults to the template's.",
		false, createBoard)
}

type listBoardsIn struct {
	Limit  int `json:"limit,omitempty" jsonschema:"how many boards to return (default 50, at most 200)"`
	Offset int `json:"offset,omitempty" jsonschema:"how many boards to skip"`
}

type boardOut struct {
	ID         string `json:"id"`
	Slug       string `json:"slug,omitempty" jsonschema:"short name of the board, also accepted as board; its cards are LT-42"`
	Title      string `json:"title"`
	Visibility string `json:"visibility"`
	Team       string `json:"team,omitempty"`
	TeamID     string `json:"team_id,omitempty"`
	Starred    bool   `json:"starred,omitempty"`
	Template   bool   `json:"template,omitempty" jsonschema:"the board is a template: create_board can copy it"`
}

type listBoardsOut struct {
	Boards []boardOut `json:"boards"`
	Total  int        `json:"total"`
	More   bool       `json:"more" jsonschema:"true when there are more boards after this page"`
}

func listBoards(ctx context.Context, c *Client, in listBoardsIn) (listBoardsOut, error) {
	all, err := c.boards(ctx)
	if err != nil {
		return listBoardsOut{}, err
	}
	limit := in.Limit
	if limit <= 0 {
		limit = defaultBoardsPage
	}
	limit = min(limit, maxBoardsPage)
	start := min(max(in.Offset, 0), len(all))
	end := min(start+limit, len(all))
	out := listBoardsOut{Boards: []boardOut{}, Total: len(all), More: end < len(all)}
	for _, b := range all[start:end] {
		entry := boardOut{ID: b.ID, Slug: b.Slug, Title: b.Title, Visibility: b.Visibility, Team: b.Team, Starred: b.Starred, Template: b.IsTemplate}
		if b.TeamID != nil {
			entry.TeamID = *b.TeamID
		}
		out.Boards = append(out.Boards, entry)
	}
	return out, nil
}

type getBoardIn struct {
	Board           string `json:"board" jsonschema:"board id or title"`
	List            string `json:"list,omitempty" jsonschema:"only this list (id or title), with all its cards"`
	MaxCardsPerList int    `json:"max_cards_per_list,omitempty" jsonschema:"cards shown per list (default 50)"`
}

type boardCardOut struct {
	ID             string   `json:"id"`
	Ref            string   `json:"ref,omitempty" jsonschema:"the card's reference like LT-42, also accepted as card_id"`
	Title          string   `json:"title"`
	Marker         string   `json:"marker,omitempty"`
	Labels         []string `json:"labels,omitempty"`
	Due            string   `json:"due,omitempty"`
	DueComplete    bool     `json:"due_complete,omitempty"`
	Members        []string `json:"members,omitempty"`
	HasDescription bool     `json:"has_description,omitempty"`
	Checklist      string   `json:"checklist,omitempty" jsonschema:"done/total checklist items"`
	Comments       int      `json:"comments,omitempty"`
	Blocked        bool     `json:"blocked,omitempty"`
}

type boardListOut struct {
	ID               string         `json:"id"`
	Title            string         `json:"title"`
	Done             bool           `json:"done,omitempty" jsonschema:"cards in this list count as finished"`
	Automated        bool           `json:"has_automation,omitempty" jsonschema:"a card added to this list (created or moved into it) triggers a rule of the board that may move, copy or change it; look at the card again after moving one here"`
	CleanupAfterDays *int           `json:"cleanup_after_days,omitempty" jsonschema:"cards that have been in this list for more than this many days are archived by the server (they can be restored); a card you leave here will go"`
	CardCount        int            `json:"card_count"`
	Cards            []boardCardOut `json:"cards"`
}

type getBoardOut struct {
	ID         string           `json:"id"`
	Slug       string           `json:"slug,omitempty"`
	Title      string           `json:"title"`
	Visibility string           `json:"visibility"`
	MyRole     string           `json:"my_role"`
	Labels     []labelOut       `json:"labels"`
	Members    []boardMemberOut `json:"members"`
	Lists      []boardListOut   `json:"lists"`
}

type labelOut struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

type boardMemberOut struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Role string `json:"role"`
}

func getBoard(ctx context.Context, c *Client, in getBoardIn) (getBoardOut, error) {
	boardID, err := c.resolveBoard(ctx, in.Board)
	if err != nil {
		return getBoardOut{}, err
	}
	view, err := c.board(ctx, boardID)
	if err != nil {
		return getBoardOut{}, err
	}
	perList := in.MaxCardsPerList
	if perList <= 0 {
		perList = defaultCardsPerList
	}

	labelNames := map[string]string{}
	out := getBoardOut{
		ID: view.Board.ID, Slug: view.Board.Slug, Title: view.Board.Title, Visibility: view.Board.Visibility, MyRole: view.MyRole,
		Labels: []labelOut{}, Members: []boardMemberOut{}, Lists: []boardListOut{},
	}
	for _, l := range view.Labels {
		labelNames[l.ID] = labelText(l)
		out.Labels = append(out.Labels, labelOut{ID: l.ID, Name: l.Name, Color: l.Color})
	}
	memberNames := map[string]string{}
	for _, m := range view.Members {
		memberNames[m.UserID] = m.Name
		out.Members = append(out.Members, boardMemberOut{ID: m.UserID, Name: m.Name, Role: m.Role})
	}

	only := ""
	if in.List != "" {
		list, err := view.findList(in.List)
		if err != nil {
			return getBoardOut{}, err
		}
		only = list.ID
		perList = math.MaxInt
	}
	for _, list := range view.Lists {
		if list.Archived || (only != "" && list.ID != only) {
			continue
		}
		listOut := boardListOut{ID: list.ID, Title: list.Title, Done: list.IsDone, Automated: list.HasAutomation, CleanupAfterDays: list.CleanupDays, Cards: []boardCardOut{}}
		for _, card := range view.Cards {
			if card.ListID != list.ID || card.Archived {
				continue
			}
			listOut.CardCount++
			if len(listOut.Cards) < perList {
				listOut.Cards = append(listOut.Cards, boardCard(card, labelNames, memberNames))
			}
		}
		out.Lists = append(out.Lists, listOut)
	}
	return out, nil
}

func boardCard(card apiCardSummary, labelNames, memberNames map[string]string) boardCardOut {
	out := boardCardOut{
		Ref: card.Ref,
		ID:  card.ID, Title: card.Title, DueComplete: card.DueComplete, HasDescription: card.HasDescription,
		Comments: card.CommentCount, Blocked: card.Blocked,
	}
	if card.DueAt != nil {
		out.Due = *card.DueAt
	}
	if card.Marker != nil {
		out.Marker = *card.Marker
	}
	for _, id := range card.LabelIDs {
		out.Labels = append(out.Labels, labelNames[id])
	}
	for _, id := range card.MemberIDs {
		out.Members = append(out.Members, memberNames[id])
	}
	if card.ChecklistTotal > 0 {
		out.Checklist = strconv.Itoa(card.ChecklistDone) + "/" + strconv.Itoa(card.ChecklistTotal)
	}
	return out
}

// labelText names a label for display; labels without a name are known by their color.
func labelText(l apiLabel) string {
	if strings.TrimSpace(l.Name) == "" {
		return l.Color
	}
	return l.Name
}

type createBoardIn struct {
	Title        string `json:"title,omitempty" jsonschema:"board title; required unless a template is given"`
	Template     string `json:"template,omitempty" jsonschema:"copy this template board (id or title)"`
	KeepDueDates bool   `json:"keep_due_dates,omitempty" jsonschema:"with a template: keep the due dates of the copied cards (dropped by default)"`
	TeamID       string `json:"team_id,omitempty" jsonschema:"id of the team that owns the board; omit for a personal board"`
	Visibility   string `json:"visibility,omitempty" jsonschema:"who can see the board, as the server names it (members, instance or world)"`
}

type createBoardOut struct {
	ID         string `json:"id"`
	Slug       string `json:"slug,omitempty"`
	Title      string `json:"title"`
	Visibility string `json:"visibility"`
}

func createBoard(ctx context.Context, c *Client, in createBoardIn) (createBoardOut, error) {
	body := map[string]any{"title": in.Title}
	if in.Template != "" {
		templateID, err := c.resolveBoard(ctx, in.Template)
		if err != nil {
			return createBoardOut{}, err
		}
		body["template_id"] = templateID
		body["keep_due_dates"] = in.KeepDueDates
	}
	if in.TeamID != "" {
		body["owner_team_id"] = in.TeamID
	}
	if in.Visibility != "" {
		body["visibility"] = in.Visibility
	}
	var board apiBoard
	if err := c.post(ctx, "/api/boards", body, &board); err != nil {
		return createBoardOut{}, err
	}
	return createBoardOut{ID: board.ID, Slug: board.Slug, Title: board.Title, Visibility: board.Visibility}, nil
}

type updateBoardIn struct {
	Board      string  `json:"board" jsonschema:"board id or title"`
	Title      *string `json:"title,omitempty" jsonschema:"the new title"`
	IsTemplate *bool   `json:"is_template,omitempty" jsonschema:"true marks the board as a template for new boards, false unmarks it; only owners can"`
	Visibility *string `json:"visibility,omitempty" jsonschema:"members, instance or world; only owners can. world makes the board public"`
}

func updateBoard(ctx context.Context, c *Client, in updateBoardIn) (createBoardOut, error) {
	boardID, err := c.resolveBoard(ctx, in.Board)
	if err != nil {
		return createBoardOut{}, err
	}
	patch := map[string]any{}
	if in.Title != nil {
		patch["title"] = *in.Title
	}
	if in.IsTemplate != nil {
		patch["is_template"] = *in.IsTemplate
	}
	if in.Visibility != nil {
		patch["visibility"] = *in.Visibility
	}
	var board apiBoard
	if err := c.patch(ctx, "/api/boards/"+boardID, patch, &board); err != nil {
		return createBoardOut{}, err
	}
	return createBoardOut{ID: board.ID, Slug: board.Slug, Title: board.Title, Visibility: board.Visibility}, nil
}

type starBoardIn struct {
	Board   string `json:"board" jsonschema:"board id, slug or title"`
	Starred bool   `json:"starred" jsonschema:"true stars the board, false removes the star"`
}

type starBoardOut struct {
	ID      string `json:"id"`
	Starred bool   `json:"starred"`
}

func starBoard(ctx context.Context, c *Client, in starBoardIn) (starBoardOut, error) {
	boardID, err := c.resolveBoard(ctx, in.Board)
	if err != nil {
		return starBoardOut{}, err
	}
	path := "/api/boards/" + boardID + "/star"
	if in.Starred {
		err = c.put(ctx, path)
	} else {
		err = c.delete(ctx, path)
	}
	if err != nil {
		return starBoardOut{}, err
	}
	return starBoardOut{ID: boardID, Starred: in.Starred}, nil
}

type watchBoardIn struct {
	Board    string `json:"board" jsonschema:"board id, slug or title"`
	Watching bool   `json:"watching" jsonschema:"true watches the board, false stops watching it"`
}

// watchOut says what a watch tool did; the API answers with nothing.
type watchOut struct {
	ID       string `json:"id"`
	Watching bool   `json:"watching"`
}

func watchBoard(ctx context.Context, c *Client, in watchBoardIn) (watchOut, error) {
	boardID, err := c.resolveBoard(ctx, in.Board)
	if err != nil {
		return watchOut{}, err
	}
	return setWatch(ctx, c, "/api/boards/"+boardID+"/watch", boardID, in.Watching)
}

// setWatch watches or unwatches the board, list or card whose watch route it is given.
func setWatch(ctx context.Context, c *Client, path, id string, isWatching bool) (watchOut, error) {
	var err error
	if isWatching {
		err = c.put(ctx, path)
	} else {
		err = c.delete(ctx, path)
	}
	if err != nil {
		return watchOut{}, err
	}
	return watchOut{ID: id, Watching: isWatching}, nil
}

// labelPalette are the colours the web app offers for labels; the API accepts any text.
var labelPalette = []string{"green", "yellow", "orange", "red", "purple", "blue", "sky", "lime", "pink", "gray"}

var labelColors = strings.Join(labelPalette, ", ")

func checkLabelColor(color string) error {
	if !slices.Contains(labelPalette, color) {
		return fmt.Errorf("color %q is not one of: %s", color, labelColors)
	}
	return nil
}

type createLabelIn struct {
	Board string `json:"board" jsonschema:"board id or title"`
	Name  string `json:"name,omitempty" jsonschema:"label name; may be empty"`
	Color string `json:"color" jsonschema:"one of green, yellow, orange, red, purple, blue, sky, lime, pink, gray"`
}

func createLabel(ctx context.Context, c *Client, in createLabelIn) (labelOut, error) {
	if err := checkLabelColor(in.Color); err != nil {
		return labelOut{}, err
	}
	boardID, err := c.resolveBoard(ctx, in.Board)
	if err != nil {
		return labelOut{}, err
	}
	var label apiLabel
	if err := c.post(ctx, "/api/boards/"+boardID+"/labels", map[string]string{"name": in.Name, "color": in.Color}, &label); err != nil {
		return labelOut{}, err
	}
	return labelOut(label), nil
}

type updateLabelIn struct {
	Board string  `json:"board" jsonschema:"board id or title"`
	Label string  `json:"label" jsonschema:"label id, name or (for unnamed labels) colour"`
	Name  *string `json:"name,omitempty" jsonschema:"new name"`
	Color *string `json:"color,omitempty" jsonschema:"new colour: green, yellow, orange, red, purple, blue, sky, lime, pink or gray"`
}

func updateLabel(ctx context.Context, c *Client, in updateLabelIn) (labelOut, error) {
	patch := map[string]string{}
	if in.Name != nil {
		patch["name"] = *in.Name
	}
	if in.Color != nil {
		if err := checkLabelColor(*in.Color); err != nil {
			return labelOut{}, err
		}
		patch["color"] = *in.Color
	}
	boardID, err := c.resolveBoard(ctx, in.Board)
	if err != nil {
		return labelOut{}, err
	}
	view, err := c.board(ctx, boardID)
	if err != nil {
		return labelOut{}, err
	}
	ids, err := view.labelIDs([]string{in.Label})
	if err != nil {
		return labelOut{}, err
	}
	var label apiLabel
	if err := c.patch(ctx, "/api/labels/"+ids[0], patch, &label); err != nil {
		return labelOut{}, err
	}
	return labelOut(label), nil
}
