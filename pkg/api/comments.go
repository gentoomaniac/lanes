package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type comment struct {
	ID          string     `json:"id"`
	UserID      string     `json:"user_id"`
	UserName    string     `json:"user_name"`
	AvatarColor string     `json:"avatar_color"`
	AvatarURL   *string    `json:"avatar_url"`
	Bot         *botBadge  `json:"bot" db:"-"`
	Body        string     `json:"body"`
	CreatedAt   time.Time  `json:"created_at"`
	EditedAt    *time.Time `json:"edited_at"`
	// Attachments are the files added from this comment's box, filled in after the query.
	Attachments []attachment    `json:"attachments" db:"-"`
	Reactions   []reactionGroup `json:"reactions" db:"-"`
	// Refs says what the reader may know of the #card:<id> tokens in the body, like the refs of
	// a chat message: a card is null when the reader may not read it.
	Refs map[string]*cardTokenRef `json:"refs" db:"-"`
}

var commentQuery = `SELECT co.id, co.user_id, u.name, u.avatar_color, ` + avatarURLColumn("u.") + `, co.body, co.created_at, co.edited_at
	FROM comments co JOIN users u ON u.id = co.user_id`

func attachCommentBots(ctx context.Context, db querier, comments []comment) error {
	return attachBotBadges(ctx, db, viewerOf(ctx), comments, func(c *comment) (string, **botBadge) {
		return c.UserID, &c.Bot
	})
}

// commentPageSize is how many comments the card shows and listComments returns at most.
const commentPageSize = 50

// commentPage is a page of comments in reading order (oldest first). HasMore tells whether
// there are older ones to load.
type commentPage struct {
	Comments []comment `json:"comments"`
	HasMore  bool      `json:"has_more"`
}

func (s *Server) registerCommentRoutes() {
	s.routePublicRead("GET /api/cards/{id}/comments", s.listComments)
	s.routeAuthed("POST /api/cards/{id}/comments", s.createComment)
	s.routeAuthed("PATCH /api/comments/{id}", s.patchComment)
	s.routeAuthed("DELETE /api/comments/{id}", s.deleteComment)
}

// cardComments returns up to limit comments of a card, oldest first: the newest ones, or the
// ones before the position (beforeAt, before) of the oldest comment the client has, a position
// that stays valid when that comment is deleted meanwhile. Both are nil for the newest ones.
func cardComments(ctx context.Context, db querier, cardID, readerID string, before *string, beforeAt *time.Time, limit int) (commentPage, error) {
	rows, err := db.Query(ctx, commentQuery+`
		WHERE co.card_id = $1
		  AND ($2::timestamptz IS NULL OR (co.created_at, co.id) < ($2, $4::uuid))
		ORDER BY co.created_at DESC, co.id DESC LIMIT $3`, cardID, beforeAt, limit+1, before)
	if err != nil {
		return commentPage{}, err
	}
	comments, err := pgx.CollectRows(rows, pgx.RowToStructByPos[comment])
	if err != nil {
		return commentPage{}, err
	}
	if err := attachCommentBots(ctx, db, comments); err != nil {
		return commentPage{}, err
	}
	comments, hasMore := trimPage(comments, limit)
	page := commentPage{HasMore: hasMore}
	slices.Reverse(comments)
	page.Comments = comments
	if err := loadCommentAttachments(ctx, db, comments); err != nil {
		return commentPage{}, err
	}
	if err := fillCommentRefs(ctx, db, readerID, comments); err != nil {
		return commentPage{}, err
	}
	return page, fillCommentReactions(ctx, db, readerID, comments)
}

// fillCommentRefs resolves the card tokens of the comments for the reader (empty: logged out).
func fillCommentRefs(ctx context.Context, db querier, readerID string, comments []comment) error {
	bodies := make([]string, len(comments))
	for i, c := range comments {
		bodies[i] = c.Body
	}
	refs, err := cardTokenRefsOf(ctx, db, viewerOrNil(readerID), bodies...)
	for i := range comments {
		comments[i].Refs = refs[i]
	}
	return err
}

func fillCommentReactions(ctx context.Context, db querier, readerID string, comments []comment) error {
	return fillReactions(ctx, db, onComment, readerID, comments,
		func(c *comment) string { return c.ID }, func(c *comment, groups []reactionGroup) { c.Reactions = groups })
}

// loadCommentAttachments fills Attachments of the comments, oldest file first.
func loadCommentAttachments(ctx context.Context, db querier, comments []comment) error {
	ids := make([]string, len(comments))
	for i, c := range comments {
		ids[i] = c.ID
	}
	byComment, err := attachmentsOfComments(ctx, db, ids)
	if err != nil {
		return err
	}
	for i := range comments {
		comments[i].Attachments = byComment[comments[i].ID]
		if comments[i].Attachments == nil {
			comments[i].Attachments = []attachment{}
		}
	}
	return nil
}

// attachmentsOfComments returns the files of the comments with the given ids, by comment id.
func attachmentsOfComments(ctx context.Context, db querier, commentIDs []string) (map[string][]attachment, error) {
	rows, err := db.Query(ctx,
		`SELECT `+attachmentColumns+` FROM attachments WHERE comment_id = ANY($1::uuid[]) ORDER BY created_at, id`, commentIDs)
	if err != nil {
		return nil, err
	}
	attachments, err := pgx.CollectRows(rows, pgx.RowToStructByPos[attachment])
	byComment := map[string][]attachment{}
	for _, a := range attachments {
		byComment[*a.CommentID] = append(byComment[*a.CommentID], a)
	}
	return byComment, err
}

// commentCursor reads the position of the oldest comment the client has, the same pair as the
// activity feed takes: its id (before) and created_at (before_at), both or none.
func commentCursor(r *http.Request) (before *string, beforeAt *time.Time, err error) {
	rawBefore, beforeAt, err := activityCursor(r)
	if err != nil || rawBefore == "" {
		return nil, nil, err
	}
	id, err := parseID(rawBefore)
	if err != nil {
		return nil, nil, badRequest("before must be a comment id")
	}
	return &id, beforeAt, nil
}

func (s *Server) listComments(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, _, err := s.requireCardRoleFor(r.Context(), me, kindCard, cardID, roleReader)
	if err != nil {
		return err
	}
	s.pause(r.Context())
	limit, err := pageLimit(r, commentPageSize, commentPageSize)
	if err != nil {
		return err
	}
	before, beforeAt, err := commentCursor(r)
	if err != nil {
		return err
	}
	var page commentPage
	err = s.readCardOnBoard(r.Context(), cardID, boardID, func(db querier) error {
		var err error
		page, err = cardComments(r.Context(), db, cardID, userIDOf(me), before, beforeAt, limit)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, page)
	return nil
}

func (s *Server) createComment(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, _, err := s.requireCardRoleFor(r.Context(), me, kindCard, cardID, roleEditor)
	if err != nil {
		return err
	}
	request, err := readCommentRequest(r)
	if err != nil {
		return err
	}
	body := request.Body
	var commentID string
	var saved comment
	mentioned := mentionedUserIDs(body)
	err = s.inTxPlanned(r.Context(), txPlan{Users: keyShared(append([]string{me.ID}, mentioned...)), Boards: []string{boardID}}, func(tx pgx.Tx) error {
		err := tx.QueryRow(r.Context(), `INSERT INTO comments (card_id, user_id, body) VALUES ($1, $2, $3) RETURNING id`,
			cardID, me.ID, body).Scan(&commentID)
		if err != nil {
			return err
		}
		if err := claimDrafts(r.Context(), tx, commentID, cardID, me.ID, request.AttachmentIDs); err != nil {
			return err
		}
		err = recordActivity(r.Context(), tx, activityEntry{
			BoardID: &boardID, CardID: &cardID, ActorID: me.ID, Kind: activityCommentAdded,
			Data: map[string]any{"comment_id": commentID, "mentioned": mentioned}, Direct: mentioned,
		})
		if err != nil {
			return err
		}
		if err := notify(r, tx, event{BoardID: boardID, Type: eventCardDetail, CardID: cardID}); err != nil {
			return err
		}
		saved, err = loadComment(r.Context(), tx, me.ID, commentID)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, saved)
	return nil
}

func (s *Server) patchComment(w http.ResponseWriter, r *http.Request, me *user) error {
	commentID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireOwnComment(r, me, commentID)
	if err != nil {
		return err
	}
	request, err := readCommentRequest(r)
	if err != nil {
		return err
	}
	var saved comment
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		var cardID string
		err := tx.QueryRow(r.Context(), `UPDATE comments SET body = $2, edited_at = now() WHERE id = $1 RETURNING card_id`,
			commentID, request.Body).Scan(&cardID)
		if err != nil {
			return err
		}
		if err := claimDrafts(r.Context(), tx, commentID, cardID, me.ID, request.AttachmentIDs); err != nil {
			return err
		}
		if err := notify(r, tx, event{BoardID: boardID, Type: eventCardDetail, CardID: cardID}); err != nil {
			return err
		}
		saved, err = loadComment(r.Context(), tx, me.ID, commentID)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, saved)
	return nil
}

func (s *Server) deleteComment(w http.ResponseWriter, r *http.Request, me *user) error {
	commentID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireOwnComment(r, me, commentID)
	if err != nil {
		return err
	}
	var keys []string
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		// The rows would go with the comment, but their files need removing after the commit.
		var err error
		if keys, err = deleteAttachmentRows(r.Context(), tx, `comment_id = $1`, commentID); err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(), `DELETE FROM comments WHERE id = $1`, commentID)
		if err != nil {
			return err
		}
		return notify(r, tx, event{BoardID: boardID, Type: eventCardDetail})
	})
	if err != nil {
		return err
	}
	s.removeFiles(r.Context(), keys)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// requireOwnComment allows only the author, and only while they can still comment on the board.
func (s *Server) requireOwnComment(r *http.Request, me *user, commentID string) (boardID string, err error) {
	boardID, _, err = s.requireCardRoleFor(r.Context(), me, kindComment, commentID, roleEditor)
	if err != nil {
		return "", err
	}
	var authorID string
	if err := s.db.QueryRow(r.Context(), `SELECT user_id FROM comments WHERE id = $1`, commentID).Scan(&authorID); err != nil {
		return "", err
	}
	if authorID != me.ID {
		return "", newError(http.StatusForbidden, "only the author can change a comment")
	}
	return boardID, nil
}

type commentRequest struct {
	Body string `json:"body"`
	// AttachmentIDs are drafts the author uploaded for this card (draft=true); they become files of the comment.
	AttachmentIDs []string `json:"attachment_ids"`
}

// maxCommentAttachmentsPerSave keeps one request small; there is no other limit on a comment's files.
const maxCommentAttachmentsPerSave = 20

func readCommentRequest(r *http.Request) (commentRequest, error) {
	var request commentRequest
	if err := readJSON(r, &request); err != nil {
		return commentRequest{}, err
	}
	if strings.TrimSpace(request.Body) == "" {
		return commentRequest{}, badRequest("body is required")
	}
	if err := checkText("body", request.Body); err != nil {
		return commentRequest{}, err
	}
	if len(request.AttachmentIDs) > maxCommentAttachmentsPerSave {
		return commentRequest{}, badRequest("too many attachment_ids")
	}
	return request, nil
}

// claimDrafts makes the drafts the comment's files. Only the author's own drafts of this very
// card qualify: the update matches on all three, so another user's upload, a file of another
// card or board, a card or comment file and an unknown id all fail the same way. The caller
// holds the board lock, and the row locks of the update make a draft go to one comment only.
func claimDrafts(ctx context.Context, tx pgx.Tx, commentID, cardID, authorID string, draftIDs []string) error {
	if len(draftIDs) == 0 {
		return nil
	}
	invalid := badRequest("attachment_ids must be your own uploads for this card (draft=true) that no comment has taken yet")
	parsed := make([]string, len(draftIDs))
	for i, id := range draftIDs {
		var err error
		if parsed[i], err = parseID(id); err != nil {
			return invalid
		}
	}
	// The same file named twice, whatever the case, counts once.
	draftIDs = slices.Compact(slices.Sorted(slices.Values(parsed)))
	tag, err := tx.Exec(ctx,
		`UPDATE attachments SET comment_id = $1, is_draft = false
		 WHERE id = ANY($2::uuid[]) AND is_draft AND card_id = $3 AND uploaded_by = $4`,
		commentID, draftIDs, cardID, authorID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != int64(len(draftIDs)) {
		return invalid
	}
	return nil
}

// loadComment reads one comment with its bot badge, files and reactions as the reader sees them.
// A mutation calls it in its transaction, which checked that the reader may still comment, so
// that nothing is read after the access was lost.
func loadComment(ctx context.Context, db querier, readerID, commentID string) (comment, error) {
	rows, err := db.Query(ctx, commentQuery+` WHERE co.id = $1`, commentID)
	if err != nil {
		return comment{}, err
	}
	saved, err := pgx.CollectOneRow(rows, pgx.RowToStructByPos[comment])
	if err != nil {
		return comment{}, err
	}
	comments := []comment{saved}
	if err := attachCommentBots(ctx, db, comments); err != nil {
		return comment{}, err
	}
	if err := loadCommentAttachments(ctx, db, comments); err != nil {
		return comment{}, err
	}
	if err := fillCommentRefs(ctx, db, readerID, comments); err != nil {
		return comment{}, err
	}
	if err := fillCommentReactions(ctx, db, readerID, comments); err != nil {
		return comment{}, err
	}
	return comments[0], nil
}
