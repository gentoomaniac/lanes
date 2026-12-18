package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gentoomaniac/lanes/pkg/budgets"
	"github.com/jackc/pgx/v5"
)

// maxWorkspaceCards bounds one answer of the workspace views; a person with more cards than this
// narrows them down by scope, assignment or date range. A variable so that a test can lower it.
var maxWorkspaceCards = 500

// workspaceQueryTimeout bounds the queries of the workspace views, which filter and sort over
// every card of the user's boards; a slow one answers "busy" instead of holding a connection.
// A variable so that a test can lower it.
var workspaceQueryTimeout = 5 * time.Second

// busyOnTimeout turns an expired workspaceQueryTimeout into the usual "busy, try again".
func busyOnTimeout(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return errBusy
	}
	return err
}

const (
	scopeAll        = "all"
	scopePersonal   = "personal"
	scopeTeamPrefix = "team:"
)

const (
	// maxWorkspaceTitleFilterRunes bounds the title filter (q) of the workspace cards.
	maxWorkspaceTitleFilterRunes = 200
	// maxWorkspaceLabelFilters bounds the label names (labels) of one workspace cards request.
	maxWorkspaceLabelFilters = 20
	// maxWorkspaceLabelNames bounds the label names offered to the label filter.
	maxWorkspaceLabelNames = 500
)

// workspaceCardOrders maps the sort parameter to an ORDER BY; the server sorts because the limit
// keeps the first cards of the order. Ties end in an id, so the order is stable.
var workspaceCardOrders = map[string]string{
	"":        "c.due_at IS NULL, c.due_at, c.updated_at DESC, c.id",
	"due":     "c.due_at IS NULL, c.due_at, c.updated_at DESC, c.id",
	"updated": "c.updated_at DESC, c.id",
	"title":   "lower(c.title), c.id",
	"board":   "lower(b.title), b.id, c.due_at IS NULL, c.due_at, c.id",
}

type workspaceLabel struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

type workspaceMember struct {
	UserID      string  `json:"user_id"`
	Name        string  `json:"name"`
	AvatarColor string  `json:"avatar_color"`
	AvatarURL   *string `json:"avatar_url"`
}

// workspaceCard is an open card of the workspace views (table and calendar over several boards).
type workspaceCard struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Number     int    `json:"number"`
	Ref        string `json:"ref"`
	BoardID    string `json:"board_id"`
	BoardTitle string `json:"board_title"`
	// BoardBackground is the board's background (colour, gradient or photo key) for its thumbnail.
	BoardBackground string `json:"board_background"`
	// BoardOwner is the name of the team that owns the board, else of its owner.
	BoardOwner  string     `json:"board_owner"`
	ListID      string     `json:"list_id"`
	ListTitle   string     `json:"list_title"`
	DueAt       *time.Time `json:"due_at"`
	DueComplete bool       `json:"due_complete"`
	// IsDone: the card counts as done (due date completed or in a done list, see cardIsDone).
	IsDone         bool              `json:"is_done"`
	UpdatedAt      time.Time         `json:"updated_at"`
	ChecklistTotal int               `json:"checklist_total"`
	ChecklistDone  int               `json:"checklist_done"`
	Labels         []workspaceLabel  `json:"labels"`
	Members        []workspaceMember `json:"members"`
	// CanEdit tells whether the user may change the card (editors and owners of its board).
	CanEdit bool `json:"can_edit"`
}

type workspaceCardPage struct {
	Cards []workspaceCard `json:"cards"`
	// Truncated: more cards matched than are listed (maxWorkspaceCards).
	Truncated bool `json:"truncated"`
}

// listWorkspaceCards returns the open cards of the boards the user is a member of, those due
// first. A board counts for as long as board_access_level makes the user a member (owner, editor
// or viewer, also through a team): leaving a board hides its cards, and boards that are only
// readable (instance and world visibility) are not "my boards". Archived boards, lists and cards
// are left out. Instance admins get no more than any other account.
func (s *Server) listWorkspaceCards(w http.ResponseWriter, r *http.Request, me *user) error {
	query := r.URL.Query()
	// Only the filters that are set go into the query, so that the planner sees plain conditions
	// (a range on due_at can use cards_due_range_idx) and not "$n IS NULL OR ..." patterns.
	args := []any{me.ID}
	where := ""
	addFilter := func(condition string, values ...any) {
		for _, value := range values {
			args = append(args, value)
			condition = strings.Replace(condition, "?", fmt.Sprintf("$%d", len(args)), 1)
		}
		where += " AND " + condition
	}
	switch scope := query.Get("scope"); {
	case scope == "" || scope == scopeAll:
	case scope == scopePersonal:
		where += " AND b.owner_user_id = $1"
	case strings.HasPrefix(scope, scopeTeamPrefix):
		teamID, err := parseID(strings.TrimPrefix(scope, scopeTeamPrefix))
		if err != nil {
			return badRequest("scope has no valid team id")
		}
		addFilter("b.owner_team_id = ?", teamID)
	default:
		return badRequest("scope is all, personal or team:<id>")
	}
	if query.Get("assigned") == "true" {
		where += " AND EXISTS (SELECT 1 FROM card_members mine WHERE mine.card_id = c.id AND mine.user_id = $1)"
	}
	switch done := query.Get("done"); done {
	case "", "show":
	case "hide":
		where += " AND NOT " + cardIsDone("c", "l")
	default:
		return badRequest("done is show or hide")
	}
	if title := strings.TrimSpace(query.Get("q")); utf8.RuneCountInString(title) > maxWorkspaceTitleFilterRunes {
		return badRequest(fmt.Sprintf("q is at most %d characters", maxWorkspaceTitleFilterRunes))
	} else if title != "" {
		addFilter(`c.title ILIKE '%' || ? || '%'`, escapeLike(title))
	}
	// A label name can hold a comma, so the names come as a repeated parameter.
	// The raw values are bounded before any work, blank ones included.
	if len(query["labels"]) > maxWorkspaceLabelFilters {
		return badRequest(fmt.Sprintf("labels holds at most %d names", maxWorkspaceLabelFilters))
	}
	var labelNames []string
	for _, name := range query["labels"] {
		if utf8.RuneCountInString(name) > budgets.TitleChars {
			return badRequest(fmt.Sprintf("a label name is at most %d characters", budgets.TitleChars))
		}
		if name = strings.TrimSpace(name); name != "" {
			labelNames = append(labelNames, name)
		}
	}
	if len(labelNames) > 0 {
		addFilter(`EXISTS (SELECT 1 FROM card_labels cl JOIN labels lb ON lb.id = cl.label_id
		         WHERE cl.card_id = c.id AND lower(lb.name) IN (SELECT lower(name) FROM unnest(?::text[]) AS name))`, labelNames)
	}
	if dueFrom, err := optionalTime(query.Get("due_from")); err != nil {
		return badRequest("due_from must be an RFC 3339 time")
	} else if dueFrom != nil {
		addFilter("c.due_at >= ?", *dueFrom)
	}
	if dueTo, err := optionalTime(query.Get("due_to")); err != nil {
		return badRequest("due_to must be an RFC 3339 time")
	} else if dueTo != nil {
		addFilter("c.due_at < ?", *dueTo)
	}
	orderBy, ok := workspaceCardOrders[query.Get("sort")]
	if !ok {
		return badRequest("sort is due, updated, title or board")
	}
	args = append(args, maxWorkspaceCards+1)

	ctx, cancel := context.WithTimeout(r.Context(), workspaceQueryTimeout)
	defer cancel()
	rows, err := s.db.Query(ctx, `
		SELECT c.id, c.title, c.number, `+cardRefSQL("c")+`, b.id, b.title, b.background, coalesce(owner_team.name, owner_user.name), l.id, l.title, c.due_at, c.due_complete, `+cardIsDone("c", "l")+`, c.updated_at,
		       (SELECT count(*) FROM checklist_items ci JOIN checklists cl ON cl.id = ci.checklist_id
		         WHERE cl.card_id = c.id),
		       (SELECT count(*) FROM checklist_items ci JOIN checklists cl ON cl.id = ci.checklist_id
		         WHERE cl.card_id = c.id AND ci.done),
		       coalesce((SELECT json_agg(json_build_object('name', lb.name, 'color', lb.color) ORDER BY lb.color, lb.id)
		                 FROM card_labels cl JOIN labels lb ON lb.id = cl.label_id WHERE cl.card_id = c.id), '[]'),
		       coalesce((SELECT json_agg(json_build_object('user_id', u.id, 'name', u.name, 'avatar_color', u.avatar_color,
		                                                   'avatar_url', `+avatarURLColumn("u.")+`) ORDER BY lower(u.name), u.id)
		                 FROM card_members cm JOIN users u ON u.id = cm.user_id WHERE cm.card_id = c.id), '[]'),
		       `+boardRoleAtLeastSQL("b.id", "$1::uuid", roleEditor)+`
		FROM cards c
		JOIN lists l ON l.id = c.list_id
		JOIN boards b ON b.id = c.board_id
		LEFT JOIN teams owner_team ON owner_team.id = b.owner_team_id
		LEFT JOIN users owner_user ON owner_user.id = b.owner_user_id
		WHERE NOT b.archived AND NOT l.archived AND NOT c.archived
		  AND `+isMemberOfBoard+where+fmt.Sprintf(`
		ORDER BY `+orderBy+`
		LIMIT $%d`, len(args)), args...)
	if err != nil {
		return busyOnTimeout(err)
	}
	cards, err := pgx.CollectRows(rows, pgx.RowToStructByPos[workspaceCard])
	if err != nil {
		return busyOnTimeout(err)
	}
	page := workspaceCardPage{Cards: cards, Truncated: len(cards) > maxWorkspaceCards}
	if page.Truncated {
		page.Cards = cards[:maxWorkspaceCards]
	}
	writeJSON(w, http.StatusOK, page)
	return nil
}

// optionalTime parses an RFC 3339 query value; empty means unset (nil).
func optionalTime(value string) (*time.Time, error) {
	if value == "" {
		return nil, nil
	}
	parsed, err := time.Parse(time.RFC3339, value)
	return &parsed, err
}

// listWorkspaceLabels returns the distinct label names (one per name, ignoring case, with the
// color of one of them) of the boards the user is a member of, the choices of the label filter.
// It uses the access rule of listWorkspaceCards, so no label of a foreign board shows up.
func (s *Server) listWorkspaceLabels(w http.ResponseWriter, r *http.Request, me *user) error {
	ctx, cancel := context.WithTimeout(r.Context(), workspaceQueryTimeout)
	defer cancel()
	rows, err := s.db.Query(ctx, `
		SELECT name, color FROM (
		  SELECT DISTINCT ON (lower(lb.name)) lb.name, lb.color
		  FROM labels lb JOIN boards b ON b.id = lb.board_id
		  WHERE lb.name <> '' AND NOT b.archived AND `+isMemberOfBoard+`
		  ORDER BY lower(lb.name), lb.color, lb.id
		) AS names ORDER BY lower(name) LIMIT $2`, me.ID, maxWorkspaceLabelNames)
	if err != nil {
		return busyOnTimeout(err)
	}
	labels, err := pgx.CollectRows(rows, pgx.RowToStructByPos[workspaceLabel])
	if err != nil {
		return busyOnTimeout(err)
	}
	writeJSON(w, http.StatusOK, labels)
	return nil
}
