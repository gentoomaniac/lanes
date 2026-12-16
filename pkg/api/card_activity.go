package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// activityItem is one line of a card's activity: a comment (Kind "comment", with Body) or a
// recorded change (Kind is the activity kind, Data its details).
type activityItem struct {
	ID          string          `json:"id"`
	Kind        string          `json:"kind"`
	UserID      *string         `json:"user_id"`
	UserName    *string         `json:"user_name"`
	AvatarColor *string         `json:"avatar_color"`
	AvatarURL   *string         `json:"avatar_url"`
	CreatedAt   time.Time       `json:"created_at"`
	Body        *string         `json:"body"`
	EditedAt    *time.Time      `json:"edited_at"`
	Data        json.RawMessage `json:"data"`
}

// activityPage is a page of a card's activity, newest first. HasMore tells whether there are
// older items to load. ChangesIncluded says whether the page may hold recorded changes: false
// when the caller asked for comments only or may not see changes, so a client that loaded
// changes earlier knows to drop them.
type activityPage struct {
	Items           []activityItem `json:"items"`
	HasMore         bool           `json:"has_more"`
	ChangesIncluded bool           `json:"changes_included"`
}

func (s *Server) registerCardActivityRoutes() {
	s.routePublicRead("GET /api/cards/{id}/activity", s.listCardActivity)
}

// listCardActivity merges the card's comments with its recorded changes, read like comments
// (anyone who can read the card), except that the changes are for editors only. The comment_added
// activity rows are left out: the comment itself is in the feed, and it follows edits and deletes.
func (s *Server) listCardActivity(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindCard, cardID, roleReader)
	if err != nil {
		return err
	}
	limit, err := pageLimit(r, commentPageSize, commentPageSize)
	if err != nil {
		return err
	}
	// The cursor is the oldest item the client has: its id (a comment's is a uuid, a recorded
	// change's a number) and its time. Carrying the time keeps the paging going when that
	// item has been deleted meanwhile.
	before := r.URL.Query().Get("before")
	var beforeAt *time.Time
	if before != "" {
		if _, numberErr := strconv.ParseInt(before, 10, 64); numberErr != nil {
			if uuidErr := (&pgtype.UUID{}).Scan(before); uuidErr != nil {
				return badRequest("before must be an id")
			}
		}
		at, err := time.Parse(time.RFC3339Nano, r.URL.Query().Get("before_at"))
		if err != nil {
			return badRequest("before_at must be the RFC 3339 time of the item before points to")
		}
		beforeAt = &at
	}
	userID := ""
	if me != nil {
		userID = me.ID
	}
	role, err := boardRoleOf(r.Context(), s.db, userID, boardID)
	if err != nil {
		return err
	}
	// Until the board owner can set who sees the activity, the planned default holds: editors
	// and above see the changes, everyone else only the comments.
	onlyComments := r.URL.Query().Get("only") == "comments" || role < roleEditor
	rows, err := s.db.Query(r.Context(), `
		WITH feed AS (
		  SELECT co.id::text, 'comment' AS kind, co.user_id, co.created_at, co.body, co.edited_at, NULL::jsonb AS data
		  FROM comments co WHERE co.card_id = $1
		  UNION ALL
		  SELECT a.id::text, a.kind, a.user_id, a.created_at, NULL, NULL, a.data
		  FROM activity a WHERE a.card_id = $1 AND a.kind <> 'comment_added' AND NOT $4
		)
		SELECT f.id, f.kind, f.user_id, u.name, u.avatar_color, `+avatarURLColumn("u.")+`, f.created_at, f.body, f.edited_at, f.data
		FROM feed f LEFT JOIN users u ON u.id = f.user_id
		WHERE $2::timestamptz IS NULL OR (f.created_at, f.id) < ($2, $5)
		ORDER BY f.created_at DESC, f.id DESC LIMIT $3`, cardID, beforeAt, limit+1, onlyComments, before)
	if err != nil {
		return err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[activityItem])
	if err != nil {
		return err
	}
	page := activityPage{Items: items, HasMore: len(items) > limit, ChangesIncluded: !onlyComments}
	if page.HasMore {
		page.Items = items[:limit]
	}
	writeJSON(w, http.StatusOK, page)
	return nil
}
