package api

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

// maxMyCards keeps the "my cards" listing bounded; a person with more open cards than this
// narrows them down on the boards.
const maxMyCards = 200

// myActivityItem is one recorded change the user made, with the board and card it is about
// (the card is null for board-level changes and once it is deleted).
type myActivityItem struct {
	ID         string          `json:"id"`
	Kind       string          `json:"kind"`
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

// myCard is an open card the user is a member of.
type myCard struct {
	ID          string     `json:"id"`
	Title       string     `json:"title"`
	BoardID     string     `json:"board_id"`
	BoardTitle  string     `json:"board_title"`
	ListID      string     `json:"list_id"`
	ListTitle   string     `json:"list_title"`
	DueAt       *time.Time `json:"due_at"`
	DueComplete bool       `json:"due_complete"`
}

func (s *Server) registerMyFeedRoutes() {
	s.routeAuthed("GET /api/me/activity", s.listMyActivity)
	s.routeAuthed("GET /api/me/cards", s.listMyCards)
}

// listMyActivity returns the recorded changes the user made on boards, newest first. A board
// shows up only while the user can still read it and its activity setting lets the user see its
// changes (canReadSQL), so leaving a board or losing the view of its activity hides the rows.
func (s *Server) listMyActivity(w http.ResponseWriter, r *http.Request, me *user) error {
	limit, err := pageLimit(r, commentPageSize, commentPageSize)
	if err != nil {
		return err
	}
	beforeID, beforeAt, err := activityRowCursor(r)
	if err != nil {
		return err
	}
	rows, err := s.db.Query(r.Context(), `
		SELECT a.id::text, a.kind, a.created_at, a.board_id, b.title, a.card_id, c.title, a.data
		FROM activity a
		JOIN boards b ON b.id = a.board_id
		LEFT JOIN cards c ON c.id = a.card_id
		WHERE a.user_id = $1 AND a.chat_message_id IS NULL AND `+canReadSQL("$1::uuid")+`
		  AND ($2::timestamptz IS NULL OR (a.created_at, a.id) < ($2, $3::bigint))
		ORDER BY a.created_at DESC, a.id DESC LIMIT $4`, me.ID, beforeAt, beforeID, limit+1)
	if err != nil {
		return err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[myActivityItem])
	if err != nil {
		return err
	}
	page := myActivityPage{Items: items, HasMore: len(items) > limit}
	if page.HasMore {
		page.Items = items[:limit]
	}
	writeJSON(w, http.StatusOK, page)
	return nil
}

// listMyCards returns the open cards the user is a member of, those due first, on the boards the
// user can still read (a card member who lost the board does not see the card any more).
func (s *Server) listMyCards(w http.ResponseWriter, r *http.Request, me *user) error {
	rows, err := s.db.Query(r.Context(), `
		SELECT c.id, c.title, b.id, b.title, l.id, l.title, c.due_at, c.due_complete
		FROM card_members cm
		JOIN cards c ON c.id = cm.card_id
		JOIN lists l ON l.id = c.list_id
		JOIN boards b ON b.id = c.board_id
		WHERE cm.user_id = $1 AND NOT b.archived AND NOT l.archived AND NOT c.archived
		  AND `+boardRoleAtLeastSQL("b.id", "$1::uuid", roleReader)+`
		ORDER BY c.due_at IS NULL, c.due_at, c.updated_at DESC, c.id
		LIMIT $2`, me.ID, maxMyCards)
	if err != nil {
		return err
	}
	cards, err := pgx.CollectRows(rows, pgx.RowToStructByPos[myCard])
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, cards)
	return nil
}
