package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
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
	Bot         *botBadge       `json:"bot" db:"-"`
	CreatedAt   time.Time       `json:"created_at"`
	Body        *string         `json:"body"`
	EditedAt    *time.Time      `json:"edited_at"`
	Data        json.RawMessage `json:"data"`
	// Attachments are the files of a comment, filled in after the query; empty for changes.
	Attachments []attachment `json:"attachments" db:"-"`
	// Reactions are those of a comment; recorded changes have none.
	Reactions []reactionGroup `json:"reactions" db:"-"`
	// Refs is what the reader may know of the #card:<id> tokens of a comment, like the refs of
	// the comment itself; null for recorded changes.
	Refs map[string]*cardTokenRef `json:"refs" db:"-"`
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
// (anyone who can read the card), except that the changes are for those the board's activity
// setting lets see them. The comment_added
// activity rows are left out: the comment itself is in the feed, and it follows edits and deletes.
// So are the card_left_board rows, which are the entry of the board a card left: the feed of the
// card has the card_moved_board row of the same move.
func (s *Server) listCardActivity(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, role, err := s.requireCardRoleFor(r.Context(), me, kindCard, cardID, roleReader)
	if err != nil {
		return err
	}
	s.pause(r.Context())
	limit, err := pageLimit(r, activityPageSize, activityPageSize)
	if err != nil {
		return err
	}
	before, beforeAt, err := activityCursor(r)
	if err != nil {
		return err
	}
	maySeeChanges, err := canSeeBoardActivity(r.Context(), s.db, boardID, role)
	if err != nil {
		return err
	}
	onlyComments := r.URL.Query().Get("only") == "comments" || !maySeeChanges
	var page activityPage
	err = s.readCardOnBoard(r.Context(), cardID, boardID, func(db querier) error {
		rows, err := db.Query(r.Context(), `
			WITH feed AS (
			  SELECT co.id::text, 'comment' AS kind, co.user_id, co.created_at, co.body, co.edited_at, NULL::jsonb AS data
			  FROM comments co WHERE co.card_id = $1
			  UNION ALL
			  SELECT a.id::text, a.kind, a.user_id, a.created_at, NULL, NULL, a.data
			  FROM activity a WHERE a.card_id = $1 AND a.kind NOT IN (`+activityCommentAdded.sql()+`, `+activityCardLeftBoard.sql()+`) AND NOT $4
			    AND `+memberOnlyRowsSQL("board_access_level(a.board_id, $6::uuid)")+`
			)
			SELECT f.id, f.kind, f.user_id, u.name, u.avatar_color, `+avatarURLColumn("u.")+`, f.created_at, f.body, f.edited_at, f.data
			FROM feed f LEFT JOIN users u ON u.id = f.user_id
			WHERE $2::timestamptz IS NULL OR (f.created_at, f.id) < ($2, $5)
			ORDER BY f.created_at DESC, f.id DESC LIMIT $3`, cardID, beforeAt, limit+1, onlyComments, before, viewerOrNil(userIDOf(me)))
		if err != nil {
			return err
		}
		items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[activityItem])
		if err != nil {
			return err
		}
		err = attachBotBadges(r.Context(), db, viewerOf(r.Context()), items, func(item *activityItem) (string, **botBadge) {
			return deref(item.UserID), &item.Bot
		})
		if err != nil {
			return err
		}
		commentIDs := []string{}
		for _, item := range items {
			if item.Kind == "comment" {
				commentIDs = append(commentIDs, item.ID)
			}
		}
		byComment, err := attachmentsOfComments(r.Context(), db, commentIDs)
		if err != nil {
			return err
		}
		for i := range items {
			items[i].Attachments = byComment[items[i].ID]
			if items[i].Attachments == nil {
				items[i].Attachments = []attachment{}
			}
		}
		items, hasMore := trimPage(items, limit)
		moves := make([]moveEntry, len(items))
		for i := range items {
			moves[i] = moveEntry{kind: items[i].Kind, boardID: boardID, data: &items[i].Data}
		}
		if err := redactMoveData(r.Context(), db, userIDOf(me), moves); err != nil {
			return err
		}
		if err := fillActivityRefs(r.Context(), db, userIDOf(me), items); err != nil {
			return err
		}
		page = activityPage{Items: items, HasMore: hasMore, ChangesIncluded: !onlyComments}
		if err := fillActivityReactions(r.Context(), db, userIDOf(me), page.Items); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, page)
	return nil
}

// fillActivityRefs resolves the card tokens of the comments of the page for the reader.
func fillActivityRefs(ctx context.Context, db querier, readerID string, items []activityItem) error {
	bodies := make([]string, len(items))
	for i, item := range items {
		if item.Kind == "comment" {
			bodies[i] = deref(item.Body)
		}
	}
	refs, err := cardTokenRefsOf(ctx, db, viewerOrNil(readerID), bodies...)
	if err != nil {
		return err
	}
	for i := range items {
		if items[i].Kind == "comment" {
			items[i].Refs = refs[i]
		}
	}
	return nil
}

// fillActivityReactions gives the comments of the page their reactions; the other items get none.
func fillActivityReactions(ctx context.Context, db querier, readerID string, items []activityItem) error {
	var commentIDs []string
	for _, item := range items {
		if item.Kind == "comment" {
			commentIDs = append(commentIDs, item.ID)
		}
	}
	byComment, err := reactionsOf(ctx, db, onComment, commentIDs, readerID)
	if err != nil {
		return err
	}
	for i := range items {
		if items[i].Kind != "comment" {
			continue
		}
		items[i].Reactions = byComment[items[i].ID]
		if items[i].Reactions == nil {
			items[i].Reactions = []reactionGroup{}
		}
	}
	return nil
}

// activityCursor reads the position a page continues from: the oldest item the client has, by
// its id (a comment's is a uuid, a recorded change's a number) and its time. Carrying the time
// keeps the paging going when that item has been deleted meanwhile. Both are empty or both given.
func activityCursor(r *http.Request) (before string, beforeAt *time.Time, err error) {
	before = r.URL.Query().Get("before")
	if before == "" {
		return "", nil, nil
	}
	if _, numberErr := strconv.ParseInt(before, 10, 64); numberErr != nil {
		if before, err = parseID(before); err != nil {
			return "", nil, badRequest("before must be an id")
		}
	}
	at, err := time.Parse(time.RFC3339Nano, r.URL.Query().Get("before_at"))
	if err != nil {
		return "", nil, badRequest("before_at must be the RFC 3339 time of the item before points to")
	}
	return before, &at, nil
}
