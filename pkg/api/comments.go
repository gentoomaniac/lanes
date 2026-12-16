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
}

var commentQuery = `SELECT co.id, co.user_id, u.name, u.avatar_color, ` + avatarURLColumn("u.") + `, co.body, co.created_at, co.edited_at
	FROM comments co JOIN users u ON u.id = co.user_id`

func (s *Server) attachCommentBots(ctx context.Context, comments []comment) error {
	return attachBotBadges(ctx, s, viewerOf(ctx), comments, func(c *comment) (string, **botBadge) {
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
// ones before the comment with id `before`.
func (s *Server) cardComments(ctx context.Context, cardID, readerID string, before *string, limit int) (commentPage, error) {
	rows, err := s.db.Query(ctx, commentQuery+`
		WHERE co.card_id = $1
		  AND ($2::uuid IS NULL OR (co.created_at, co.id) < (SELECT b.created_at, b.id FROM comments b WHERE b.id = $2 AND b.card_id = $1))
		ORDER BY co.created_at DESC, co.id DESC LIMIT $3`, cardID, before, limit+1)
	if err != nil {
		return commentPage{}, err
	}
	comments, err := pgx.CollectRows(rows, pgx.RowToStructByPos[comment])
	if err != nil {
		return commentPage{}, err
	}
	if err := s.attachCommentBots(ctx, comments); err != nil {
		return commentPage{}, err
	}
	page := commentPage{HasMore: len(comments) > limit}
	if page.HasMore {
		comments = comments[:limit]
	}
	slices.Reverse(comments)
	page.Comments = comments
	if err := s.loadCommentAttachments(ctx, comments); err != nil {
		return commentPage{}, err
	}
	return page, fillCommentReactions(ctx, s.db, readerID, comments)
}

func fillCommentReactions(ctx context.Context, db querier, readerID string, comments []comment) error {
	return fillReactions(ctx, db, onComment, readerID, comments,
		func(c *comment) string { return c.ID }, func(c *comment, groups []reactionGroup) { c.Reactions = groups })
}

// loadCommentAttachments fills Attachments of the comments, oldest file first.
func (s *Server) loadCommentAttachments(ctx context.Context, comments []comment) error {
	ids := make([]string, len(comments))
	for i, c := range comments {
		ids[i] = c.ID
	}
	byComment, err := s.attachmentsOfComments(ctx, ids)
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
func (s *Server) attachmentsOfComments(ctx context.Context, commentIDs []string) (map[string][]attachment, error) {
	rows, err := s.db.Query(ctx,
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

func (s *Server) listComments(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.requireRoleFor(r.Context(), me, kindCard, cardID, roleReader); err != nil {
		return err
	}
	limit, before, err := pageParams(r, commentPageSize, commentPageSize)
	if err != nil {
		return err
	}
	page, err := s.cardComments(r.Context(), cardID, userIDOf(me), before, limit)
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
	boardID, err := s.requireRoleFor(r.Context(), me, kindCard, cardID, roleEditor)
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
			BoardID: &boardID, CardID: &cardID, ActorID: me.ID, Kind: "comment_added",
			Data: map[string]any{"comment_id": commentID, "mentioned": mentioned}, Direct: mentioned,
		})
		if err != nil {
			return err
		}
		if err := notify(r, tx, event{BoardID: boardID, Type: "card.detail", CardID: cardID}); err != nil {
			return err
		}
		saved, err = loadComment(r.Context(), tx, me.ID, commentID)
		return err
	})
	if err != nil {
		return err
	}
	return s.writeSavedComment(w, r, http.StatusCreated, saved)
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
		if err := notify(r, tx, event{BoardID: boardID, Type: "card.detail", CardID: cardID}); err != nil {
			return err
		}
		saved, err = loadComment(r.Context(), tx, me.ID, commentID)
		return err
	})
	if err != nil {
		return err
	}
	return s.writeSavedComment(w, r, http.StatusOK, saved)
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
		return notify(r, tx, event{BoardID: boardID, Type: "card.detail"})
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
	boardID, err = s.requireRoleFor(r.Context(), me, kindComment, commentID, roleEditor)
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
	draftIDs = slices.Compact(slices.Sorted(slices.Values(draftIDs)))
	if len(draftIDs) == 0 {
		return nil
	}
	invalid := badRequest("attachment_ids must be your own uploads for this card (draft=true) that no comment has taken yet")
	for _, id := range draftIDs {
		if _, err := parseID(id); err != nil {
			return invalid
		}
	}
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

// loadComment reads one comment with its reactions as the reader sees them. A mutation calls it
// in its transaction, which checked that the reader may still comment, so that nothing is read
// after the access was lost.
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
	if err := fillCommentReactions(ctx, db, readerID, comments); err != nil {
		return comment{}, err
	}
	return comments[0], nil
}

// writeSavedComment adds what is not in the transaction's answer (the bot badge and the files)
// and writes the comment; its reactions were read in the transaction that checked the access.
func (s *Server) writeSavedComment(w http.ResponseWriter, r *http.Request, status int, saved comment) error {
	one := []comment{saved}
	if err := s.attachCommentBots(r.Context(), one); err != nil {
		return err
	}
	if err := s.loadCommentAttachments(r.Context(), one); err != nil {
		return err
	}
	writeJSON(w, status, one[0])
	return nil
}
