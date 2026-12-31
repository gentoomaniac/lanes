package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// activityVisibility says which roles below the owner see a board's recorded changes (the
// activity panel and the changes in a card's feed). Comments are not affected: they are read
// like the card.
type activityVisibility struct {
	Editors bool `json:"editors"`
	Viewers bool `json:"viewers"`
	// Readers are those who read an instance or world board without being a member, logged in or not.
	Readers bool `json:"readers"`
}

// activityVisibilityPatch changes the switches that are given.
type activityVisibilityPatch struct {
	Editors *bool `json:"editors"`
	Viewers *bool `json:"viewers"`
	Readers *bool `json:"readers"`
}

// shownTo tells whether someone with the role sees the recorded changes. The owner always does.
func (v activityVisibility) shownTo(role boardRole) bool {
	switch role {
	case roleOwner:
		return true
	case roleEditor:
		return v.Editors
	case roleViewer:
		return v.Viewers
	case roleReader:
		return v.Readers
	}
	return false
}

// canSeeBoardActivity reads the board's setting and tells whether someone with the role may see
// the recorded changes.
func (s *Server) canSeeBoardActivity(ctx context.Context, boardID string, role boardRole) (bool, error) {
	var v activityVisibility
	err := s.db.QueryRow(ctx,
		`SELECT activity_editors, activity_viewers, activity_readers FROM boards WHERE id = $1`, boardID).
		Scan(&v.Editors, &v.Viewers, &v.Readers)
	return v.shownTo(role), err
}

// boardActivityItem is one recorded change on a board, with the card it is about (null for
// board-level changes and once the card is deleted).
type boardActivityItem struct {
	ID          string          `json:"id"`
	Kind        string          `json:"kind"`
	UserID      *string         `json:"user_id"`
	UserName    *string         `json:"user_name"`
	AvatarColor *string         `json:"avatar_color"`
	AvatarURL   *string         `json:"avatar_url"`
	Bot         *botBadge       `json:"bot" db:"-"`
	CreatedAt   time.Time       `json:"created_at"`
	CardID      *string         `json:"card_id"`
	CardTitle   *string         `json:"card_title"`
	Data        json.RawMessage `json:"data"`
}

// feedCardTitleSQL is the title a feed row shows for its card, in a query that joins the card as c
// to the activity row a and has the reader (null: logged out) in $6: the title the card had when it
// left the board, for the row that says so, else its current title, and only to a reader of the
// board it is on now (cardReadableSQL). A card that moved on does not show its new title to the
// readers of a board it left.
var feedCardTitleSQL = `CASE WHEN a.kind = ` + activityCardLeftBoard.sql() + ` THEN a.data->>'title'
	       WHEN ` + cardReadableSQL("c", "$6::uuid") + ` THEN c.title END`

// activityRowCursor reads the cursor of a list of recorded changes: the number of the oldest
// activity row the client has and its time.
func activityRowCursor(r *http.Request) (beforeID *int64, beforeAt *time.Time, err error) {
	before, beforeAt, err := activityCursor(r)
	if err != nil || before == "" {
		return nil, nil, err
	}
	number, err := strconv.ParseInt(before, 10, 64)
	if err != nil {
		return nil, nil, badRequest("before must be the id of an activity item")
	}
	return &number, beforeAt, nil
}

type boardActivityPage struct {
	Items   []boardActivityItem `json:"items"`
	HasMore bool                `json:"has_more"`
}

func (s *Server) registerBoardActivityRoutes() {
	s.routePublicRead("GET /api/boards/{id}/activity", s.listBoardActivity)
}

// listBoardActivity returns the board's recorded changes, newest first, for those the board's
// activity setting lets see them (403 for the other readers of the board). Chat mentions belong
// to the chat, not the board, and are left out.
func (s *Server) listBoardActivity(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	role, err := s.requireBoardRole(r.Context(), me, boardID, roleReader)
	if err != nil {
		return err
	}
	if ok, err := s.canSeeBoardActivity(r.Context(), boardID, role); err != nil {
		return err
	} else if !ok {
		return errForbidden
	}
	limit, err := pageLimit(r, activityPageSize, activityPageSize)
	if err != nil {
		return err
	}
	beforeID, beforeAt, err := activityRowCursor(r)
	if err != nil {
		return err
	}
	var cardID *string
	if raw := r.URL.Query().Get("card"); raw != "" {
		parsed, err := parseID(raw)
		if err != nil {
			return badRequest("card must be a card id")
		}
		cardID = &parsed
	}
	rows, err := s.db.Query(r.Context(), `
		SELECT a.id::text, a.kind, a.user_id, u.name, u.avatar_color, `+avatarURLColumn("u.")+`, a.created_at,
		       a.card_id, `+feedCardTitleSQL+`, a.data
		FROM activity a
		LEFT JOIN users u ON u.id = a.user_id
		LEFT JOIN cards c ON c.id = a.card_id
		WHERE a.board_id = $1 AND a.chat_message_id IS NULL
		  AND ($2::uuid IS NULL OR a.card_id = $2)
		  AND ($3::timestamptz IS NULL OR (a.created_at, a.id) < ($3, $4::bigint))
		ORDER BY a.created_at DESC, a.id DESC LIMIT $5`, boardID, cardID, beforeAt, beforeID, limit+1, viewerOrNil(userIDOf(me)))
	if err != nil {
		return err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[boardActivityItem])
	if err != nil {
		return err
	}
	err = attachBotBadges(r.Context(), s.db, viewerOf(r.Context()), items, func(item *boardActivityItem) (string, **botBadge) {
		return deref(item.UserID), &item.Bot
	})
	if err != nil {
		return err
	}
	items, hasMore := trimPage(items, limit)
	moves := make([]moveEntry, len(items))
	for i := range items {
		moves[i] = moveEntry{kind: items[i].Kind, boardID: boardID, data: &items[i].Data}
	}
	if err := redactMoveData(r.Context(), s.db, userIDOf(me), moves); err != nil {
		return err
	}
	page := boardActivityPage{Items: items, HasMore: hasMore}
	writeJSON(w, http.StatusOK, page)
	return nil
}
