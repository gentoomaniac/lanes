package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// maxActivityBotFilter caps the bot ids of one request, far above the bots a person manages.
const maxActivityBotFilter = 100

// myActivityItem is one recorded change of the user or of a bot they manage, with the board and
// card it is about (the card is null for board-level changes and once it is deleted). The actor
// is null once the account is gone.
type myActivityItem struct {
	ID         string          `json:"id"`
	Kind       string          `json:"kind"`
	UserID     *string         `json:"user_id"`
	UserName   *string         `json:"user_name"`
	CreatedAt  time.Time       `json:"created_at"`
	BoardID    string          `json:"board_id"`
	BoardTitle string          `json:"board_title"`
	CardID     *string         `json:"card_id"`
	CardTitle  *string         `json:"card_title"`
	Data       json.RawMessage `json:"data"`
}

type myActivityPage struct {
	Items   []myActivityItem `json:"items"`
	HasMore bool             `json:"has_more"`
}

func (s *Server) registerMyFeedRoutes() {
	s.routeAuthed("GET /api/me/activity", s.listMyActivity)
	s.routeAuthed("GET /api/me/bots", s.listMyBots)
	s.routeAuthed("GET /api/me/cards", s.listWorkspaceCards)
	s.routeAuthed("GET /api/me/labels", s.listWorkspaceLabels)
}

// myBot is a bot the user manages, as the filter of the activity page needs it. The team is
// null for a personal bot.
type myBot struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	AvatarColor string  `json:"avatar_color"`
	AvatarURL   *string `json:"avatar_url"`
	TeamID      *string `json:"team_id"`
	TeamName    *string `json:"team_name"`
}

// listMyBots lists every bot the user manages, personal and team bots, by name.
func (s *Server) listMyBots(w http.ResponseWriter, r *http.Request, me *user) error {
	rows, err := s.db.Query(r.Context(), `
		SELECT b.id::text, b.name, b.avatar_color, `+avatarURLColumn("b.")+`, t.id::text, t.name
		FROM users b
		LEFT JOIN teams t ON t.id = b.bot_owner_team_id
		WHERE b.id IN (`+managedBotIDsSQL+`)
		ORDER BY lower(b.name), b.id`, me.ID)
	if err != nil {
		return err
	}
	bots, err := pgx.CollectRows(rows, pgx.RowToStructByPos[myBot])
	if err != nil {
		return err
	}
	if bots == nil {
		bots = []myBot{}
	}
	writeJSON(w, http.StatusOK, bots)
	return nil
}

// activityActors reads which accounts a request of the activity page asks for and returns the
// SQL condition on a.user_id for them and the bot ids that narrow it (nil for none). `of=me`
// (the default) is the user; `of=bots` is the bots the user manages, narrowed to the `bot` ids
// when given. Any id that is not a managed bot is a 404, so that it does not tell whether the
// bot exists.
func (s *Server) activityActors(r *http.Request, me *user) (condition string, botIDs []string, err error) {
	query := r.URL.Query()
	botParams := query["bot"]
	switch query.Get("of") {
	case "", "me":
		if len(botParams) > 0 {
			return "", nil, badRequest("bot goes with of=bots")
		}
		return "a.user_id = $1", nil, nil
	case "bots":
	default:
		return "", nil, badRequest("of must be me or bots")
	}
	if len(botParams) > maxActivityBotFilter {
		return "", nil, badRequest("too many bot ids")
	}
	for _, param := range botParams {
		botID, err := parseID(param)
		if err != nil {
			return "", nil, err
		}
		if !slices.Contains(botIDs, botID) {
			botIDs = append(botIDs, botID)
		}
	}
	condition = "a.user_id IN (" + managedBotIDsSQL + ")"
	if len(botIDs) == 0 {
		return condition, nil, nil
	}
	var managed int
	err = s.db.QueryRow(r.Context(),
		`SELECT count(*) FROM (`+managedBotIDsSQL+`) m WHERE m.id = ANY($2::uuid[])`, me.ID, botIDs).Scan(&managed)
	if err != nil {
		return "", nil, err
	}
	if managed != len(botIDs) {
		return "", nil, errNotFound
	}
	return condition, botIDs, nil
}

// listMyActivity returns the recorded changes the user made on boards, or those of the bots
// they manage (of=bots), newest first. A board shows up only while the user can still read it
// and its activity setting lets the user see its changes, both asked from the user's side
// (accessible_boards and activityLevelShownSQL, for the user and never for the bot), so leaving a
// board or losing the view of its activity hides the rows.
func (s *Server) listMyActivity(w http.ResponseWriter, r *http.Request, me *user) error {
	limit, err := pageLimit(r, activityPageSize, activityPageSize)
	if err != nil {
		return err
	}
	beforeID, beforeAt, err := activityRowCursor(r)
	if err != nil {
		return err
	}
	actorCondition, botIDs, err := s.activityActors(r, me)
	if err != nil {
		return err
	}
	rows, err := s.db.Query(r.Context(), `
		WITH readable AS MATERIALIZED (
		  SELECT board_id, level FROM accessible_boards($1::uuid, `+strconv.Itoa(int(roleReader))+`))
		SELECT a.id::text, a.kind, a.user_id::text, actor.name, a.created_at, a.board_id, b.title, a.card_id, `+feedCardTitleSQL+`, a.data
		FROM activity a
		JOIN readable ON readable.board_id = a.board_id
		JOIN boards b ON b.id = a.board_id
		LEFT JOIN users actor ON actor.id = a.user_id
		LEFT JOIN cards c ON c.id = a.card_id
		WHERE `+actorCondition+` AND ($5::uuid[] IS NULL OR a.user_id = ANY($5))
		  AND a.chat_message_id IS NULL
		  AND EXISTS (SELECT 1 FROM users u WHERE u.id = $1::uuid AND NOT u.deactivated)
		  AND `+logRowShownSQL(activityLevelShownSQL("readable.level", "b"))+`
		  AND `+memberOnlyRowsSQL("readable.level")+`
		  AND ($2::timestamptz IS NULL OR (a.created_at, a.id) < ($2, $3::bigint))
		ORDER BY a.created_at DESC, a.id DESC LIMIT $4`, me.ID, beforeAt, beforeID, limit+1, botIDs, me.ID)
	if err != nil {
		return err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[myActivityItem])
	if err != nil {
		return err
	}
	items, hasMore := trimPage(items, limit)
	moves := make([]moveEntry, len(items))
	for i := range items {
		moves[i] = moveEntry{kind: items[i].Kind, boardID: items[i].BoardID, data: &items[i].Data}
	}
	if err := redactMoveData(r.Context(), s.db, me.ID, moves); err != nil {
		return err
	}
	page := myActivityPage{Items: items, HasMore: hasMore}
	writeJSON(w, http.StatusOK, page)
	return nil
}
