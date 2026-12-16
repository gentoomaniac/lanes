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
func (s *Server) cardComments(ctx context.Context, cardID string, before *string, limit int) (commentPage, error) {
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
	return page, nil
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
	page, err := s.cardComments(r.Context(), cardID, before, limit)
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
	body, err := readCommentBody(r)
	if err != nil {
		return err
	}
	var commentID string
	mentioned := mentionedUserIDs(body)
	err = s.inBoardTxWithUsers(r.Context(), boardID, append([]string{me.ID}, mentioned...), func(tx pgx.Tx) error {
		err := tx.QueryRow(r.Context(), `INSERT INTO comments (card_id, user_id, body) VALUES ($1, $2, $3) RETURNING id`,
			cardID, me.ID, body).Scan(&commentID)
		if err != nil {
			return err
		}
		err = recordActivity(r.Context(), tx, activityEntry{
			BoardID: &boardID, CardID: &cardID, ActorID: me.ID, Kind: "comment_added",
			Data: map[string]any{"comment_id": commentID, "mentioned": mentioned}, Direct: mentioned,
		})
		if err != nil {
			return err
		}
		return notify(r, tx, event{BoardID: boardID, Type: "card.detail", CardID: cardID})
	})
	if err != nil {
		return err
	}
	return s.writeComment(w, r, http.StatusCreated, commentID)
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
	body, err := readCommentBody(r)
	if err != nil {
		return err
	}
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `UPDATE comments SET body = $2, edited_at = now() WHERE id = $1`, commentID, body)
		if err != nil {
			return err
		}
		return notify(r, tx, event{BoardID: boardID, Type: "card.detail"})
	})
	if err != nil {
		return err
	}
	return s.writeComment(w, r, http.StatusOK, commentID)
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
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `DELETE FROM comments WHERE id = $1`, commentID)
		if err != nil {
			return err
		}
		return notify(r, tx, event{BoardID: boardID, Type: "card.detail"})
	})
	if err != nil {
		return err
	}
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
}

func readCommentBody(r *http.Request) (string, error) {
	var body commentRequest
	if err := readJSON(r, &body); err != nil {
		return "", err
	}
	if strings.TrimSpace(body.Body) == "" {
		return "", badRequest("body is required")
	}
	return body.Body, nil
}

func (s *Server) writeComment(w http.ResponseWriter, r *http.Request, status int, commentID string) error {
	rows, err := s.db.Query(r.Context(), commentQuery+` WHERE co.id = $1`, commentID)
	if err != nil {
		return err
	}
	saved, err := pgx.CollectOneRow(rows, pgx.RowToStructByPos[comment])
	if err != nil {
		return err
	}
	one := []comment{saved}
	if err := s.attachCommentBots(r.Context(), one); err != nil {
		return err
	}
	writeJSON(w, status, one[0])
	return nil
}
