package api

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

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

func (s *Server) registerMyFeedRoutes() {
	s.routeAuthed("GET /api/me/activity", s.listMyActivity)
	s.routeAuthed("GET /api/me/cards", s.listWorkspaceCards)
	s.routeAuthed("GET /api/me/labels", s.listWorkspaceLabels)
}

// listMyActivity returns the recorded changes the user made on boards, newest first. A board
// shows up only while the user can still read it and its activity setting lets the user see its
// changes (canReadSQL), so leaving a board or losing the view of its activity hides the rows.
func (s *Server) listMyActivity(w http.ResponseWriter, r *http.Request, me *user) error {
	limit, err := pageLimit(r, activityPageSize, activityPageSize)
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
	items, hasMore := trimPage(items, limit)
	page := myActivityPage{Items: items, HasMore: hasMore}
	writeJSON(w, http.StatusOK, page)
	return nil
}
