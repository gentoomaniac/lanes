package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// cardSummary is a card as shown on the board: no description text, no comments.
type cardSummary struct {
	ID              string     `json:"id"`
	ListID          string     `json:"list_id"`
	Title           string     `json:"title"`
	Position        float64    `json:"position"`
	HasDescription  bool       `json:"has_description"`
	DueAt           *time.Time `json:"due_at"`
	DueComplete     bool       `json:"due_complete"`
	StartAt         *time.Time `json:"start_at"`
	CoverColor      *string    `json:"cover_color"`
	Archived        bool       `json:"archived"`
	LabelIDs        []string   `json:"label_ids"`
	MemberIDs       []string   `json:"member_ids"`
	ChecklistTotal  int        `json:"checklist_total"`
	ChecklistDone   int        `json:"checklist_done"`
	CommentCount    int        `json:"comment_count"`
	AttachmentCount int        `json:"attachment_count"`
	// CoverAttachmentID is an image attachment of the card that is shown as its cover.
	CoverAttachmentID *string `json:"cover_attachment_id"`
	// Blocked: a card that blocks this one is not done. Blocking: this card is not done and
	// blocks one that is not done either. LinkCount counts links of every type.
	Blocked   bool `json:"blocked"`
	Blocking  bool `json:"blocking"`
	LinkCount int  `json:"link_count"`
}

// canReadBoard is the SQL condition that the viewer (a uuid parameter, NULL when logged out)
// can read the board with the given alias: public, a board member, or a member of the team of
// a team-visible board. Same rule as effectiveBoardRole.
func canReadBoard(board, viewer string) string {
	return `(` + board + `.visibility = 'public'
		OR EXISTS (SELECT 1 FROM board_members vbm WHERE vbm.board_id = ` + board + `.id AND vbm.user_id = ` + viewer + `::uuid)
		OR (` + board + `.visibility = 'team' AND EXISTS (SELECT 1 FROM team_members vtm
		      WHERE vtm.team_id = ` + board + `.team_id AND vtm.user_id = ` + viewer + `::uuid)))`
}

// queryCards returns card summaries ordered by position. where is a constant SQL condition on
// c (cards) and l (their lists) with the arguments as $1... The viewer (nil when logged out)
// decides which linked cards count for blocked and blocking: ones the viewer cannot read are
// ignored, so that these flags do not reveal their progress.
func (s *Server) queryCards(ctx context.Context, viewerID *string, where string, args ...any) ([]cardSummary, error) {
	viewer := "$" + strconv.Itoa(len(args)+1)
	rows, err := s.db.Query(ctx,
		`SELECT c.id, c.list_id, c.title, c.position, c.description <> '', c.due_at, c.due_complete, c.start_at,
		        c.cover_color, c.archived,
		        coalesce((SELECT array_agg(label_id::text) FROM card_labels WHERE card_id = c.id), '{}'),
		        coalesce((SELECT array_agg(user_id::text) FROM card_members WHERE card_id = c.id), '{}'),
		        (SELECT count(*) FROM checklist_items ci JOIN checklists cl ON cl.id = ci.checklist_id
		          WHERE cl.card_id = c.id),
		        (SELECT count(*) FROM checklist_items ci JOIN checklists cl ON cl.id = ci.checklist_id
		          WHERE cl.card_id = c.id AND ci.done),
		        (SELECT count(*) FROM comments WHERE card_id = c.id),
		        (SELECT count(*) FROM attachments WHERE card_id = c.id),
		        c.cover_attachment_id,
		        EXISTS (SELECT 1 FROM card_links k JOIN link_types t ON t.id = k.link_type_id AND t.blocks_target
		                JOIN cards oc ON oc.id = k.from_card_id JOIN lists ol ON ol.id = oc.list_id
		                JOIN boards ob ON ob.id = oc.board_id
		                WHERE k.to_card_id = c.id AND NOT `+cardIsDone("oc", "ol")+` AND `+canReadBoard("ob", viewer)+`),
		        NOT `+cardIsDone("c", "l")+` AND EXISTS (SELECT 1 FROM card_links k
		                JOIN link_types t ON t.id = k.link_type_id AND t.blocks_target
		                JOIN cards oc ON oc.id = k.to_card_id JOIN lists ol ON ol.id = oc.list_id
		                JOIN boards ob ON ob.id = oc.board_id
		                WHERE k.from_card_id = c.id AND NOT `+cardIsDone("oc", "ol")+` AND `+canReadBoard("ob", viewer)+`),
		        (SELECT count(*) FROM card_links k WHERE k.from_card_id = c.id)
		          + (SELECT count(*) FROM card_links k WHERE k.to_card_id = c.id)
		 FROM cards c JOIN lists l ON l.id = c.list_id
		 WHERE `+where+` ORDER BY c.position`, append(args, viewerID)...)
	if err != nil {
		return nil, err
	}
	cards, err := pgx.CollectRows(rows, pgx.RowToStructByPos[cardSummary])
	if cards == nil {
		cards = []cardSummary{}
	}
	return cards, err
}

// cardDetail is a card as shown in the card dialog: the summary plus everything on the card.
type cardDetail struct {
	cardSummary
	BoardID     string       `json:"board_id"`
	Description string       `json:"description"`
	CreatedBy   *string      `json:"created_by"`
	CreatedAt   time.Time    `json:"created_at"`
	UpdatedAt   time.Time    `json:"updated_at"`
	Labels      []label      `json:"labels"`
	Members     []cardMember `json:"members"`
	Checklists  []checklist  `json:"checklists"`
	Comments    []comment    `json:"comments"`
	Attachments []attachment `json:"attachments"`
}

type cardMember struct {
	UserID      string `json:"user_id"`
	Name        string `json:"name"`
	Email       string `json:"email,omitempty"`
	AvatarColor string `json:"avatar_color"`
}

func (s *Server) registerCardRoutes() {
	s.routeOpen("GET /api/cards/{id}", s.getCard)
	s.routeAuthed("PATCH /api/cards/{id}", s.patchCard)
	s.routeAuthed("DELETE /api/cards/{id}", s.deleteCard)
	s.routeAuthed("POST /api/cards/{id}/move", s.moveCard)
}

func (s *Server) createCard(w http.ResponseWriter, r *http.Request, me *user) error {
	listID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindList, listID, roleMember)
	if err != nil {
		return err
	}
	var body struct {
		Title string `json:"title"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	title := strings.TrimSpace(body.Title)
	if title == "" {
		return badRequest("title is required")
	}
	var cardID string
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		// Lock the board before the insert takes its foreign key locks on list and board;
		// deleteList locks in this order too.
		if err := lockBoard(r.Context(), tx, boardID); err != nil {
			return err
		}
		var listArchived bool
		if err := tx.QueryRow(r.Context(), `SELECT archived FROM lists WHERE id = $1`, listID).Scan(&listArchived); err != nil {
			return err
		}
		if listArchived {
			return badRequest("the list is archived")
		}
		position, err := nextPosition(r.Context(), tx, "cards", "list_id", listID)
		if err != nil {
			return err
		}
		return tx.QueryRow(r.Context(),
			`INSERT INTO cards (list_id, board_id, title, position, created_by) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
			listID, boardID, title, position, me.ID).Scan(&cardID)
	})
	if err != nil {
		return err
	}
	s.logActivity(r.Context(), boardID, &cardID, me, "card_created", map[string]any{"list_id": listID, "title": title})
	s.notify(r, event{BoardID: boardID, Type: "card.created", CardID: cardID, ListID: listID})
	return s.writeCard(w, r, me, http.StatusCreated, cardID)
}

func (s *Server) getCard(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.requireRoleFor(r.Context(), me, kindCard, cardID, roleObserver); err != nil {
		return err
	}
	return s.writeCard(w, r, me, http.StatusOK, cardID)
}

// writeCard writes the card with its details. me is nil for logged-out visitors of public boards,
// who do not get to see email addresses.
func (s *Server) writeCard(w http.ResponseWriter, r *http.Request, me *user, status int, cardID string) error {
	ctx := r.Context()
	summaries, err := s.queryCards(ctx, viewerIDOf(me), `c.id = $1`, cardID)
	if err != nil {
		return err
	}
	if len(summaries) == 0 {
		return errNotFound
	}
	card := cardDetail{cardSummary: summaries[0]}
	err = s.db.QueryRow(ctx,
		`SELECT board_id, description, created_by, created_at, updated_at FROM cards WHERE id = $1`, cardID).
		Scan(&card.BoardID, &card.Description, &card.CreatedBy, &card.CreatedAt, &card.UpdatedAt)
	if err != nil {
		return err
	}

	rows, err := s.db.Query(ctx,
		`SELECT l.id, l.name, l.color FROM card_labels cl JOIN labels l ON l.id = cl.label_id
		 WHERE cl.card_id = $1 ORDER BY l.color, l.id`, cardID)
	if err != nil {
		return err
	}
	if card.Labels, err = pgx.CollectRows(rows, pgx.RowToStructByPos[label]); err != nil {
		return err
	}
	rows, err = s.db.Query(ctx,
		`SELECT u.id, u.name, u.email, u.avatar_color FROM card_members cm JOIN users u ON u.id = cm.user_id
		 WHERE cm.card_id = $1 ORDER BY lower(u.name)`, cardID)
	if err != nil {
		return err
	}
	if card.Members, err = pgx.CollectRows(rows, pgx.RowToStructByPos[cardMember]); err != nil {
		return err
	}
	if card.Checklists, err = s.cardChecklists(ctx, cardID); err != nil {
		return err
	}
	if card.Comments, err = s.cardComments(ctx, cardID); err != nil {
		return err
	}
	if card.Attachments, err = s.cardAttachments(ctx, cardID); err != nil {
		return err
	}
	if me == nil {
		for i := range card.Members {
			card.Members[i].Email = ""
		}
	}
	writeJSON(w, status, card)
	return nil
}

func (s *Server) patchCard(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindCard, cardID, roleMember)
	if err != nil {
		return err
	}
	var body struct {
		Title       *string             `json:"title"`
		Description *string             `json:"description"`
		DueAt       optional[time.Time] `json:"due_at"`
		DueComplete *bool               `json:"due_complete"`
		StartAt     optional[time.Time] `json:"start_at"`
		CoverColor  optional[string]    `json:"cover_color"`
		Archived    *bool               `json:"archived"`
		// CoverAttachmentID must name an image attachment of this card, or be null.
		CoverAttachmentID optional[string] `json:"cover_attachment_id"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if body.Title != nil && strings.TrimSpace(*body.Title) == "" {
		return badRequest("title must not be empty")
	}
	// Under the board lock like attachment deletion, which would otherwise lock attachment and
	// card in the opposite order.
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		if err := lockBoard(r.Context(), tx, boardID); err != nil {
			return err
		}
		if body.CoverAttachmentID.Value != nil {
			var isCoverImage bool
			err := tx.QueryRow(r.Context(),
				`SELECT EXISTS (SELECT 1 FROM attachments WHERE id::text = $1 AND card_id = $2 AND content_type = ANY($3))`,
				*body.CoverAttachmentID.Value, cardID, inlineTypeList()).Scan(&isCoverImage)
			if err != nil {
				return err
			}
			if !isCoverImage {
				return badRequest("cover_attachment_id must be an image attached to this card")
			}
		}
		_, err := tx.Exec(r.Context(),
			`UPDATE cards SET title = coalesce($2, title), description = coalesce($3, description),
		        due_at = CASE WHEN $4 THEN $5::timestamptz ELSE due_at END,
		        due_complete = coalesce($6, due_complete),
		        start_at = CASE WHEN $7 THEN $8::timestamptz ELSE start_at END,
		        cover_color = CASE WHEN $9 THEN $10::text ELSE cover_color END,
		        archived = coalesce($11, archived),
		        cover_attachment_id = CASE WHEN $12 THEN $13::uuid ELSE cover_attachment_id END,
		        updated_at = now()
		 WHERE id = $1`,
			cardID, body.Title, body.Description, body.DueAt.Set, body.DueAt.Value, body.DueComplete,
			body.StartAt.Set, body.StartAt.Value, body.CoverColor.Set, body.CoverColor.Value, body.Archived,
			body.CoverAttachmentID.Set, body.CoverAttachmentID.Value)
		return err
	})
	if err != nil {
		return err
	}
	if body.Archived != nil && *body.Archived {
		s.logActivity(r.Context(), boardID, &cardID, me, "card_archived", map[string]any{})
	}
	s.notify(r, event{BoardID: boardID, Type: "card.updated", CardID: cardID})
	return s.writeCard(w, r, me, http.StatusOK, cardID)
}

// deleteCard deletes for good; cards have to be archived first so that a stray click cannot
// destroy work.
func (s *Server) deleteCard(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindCard, cardID, roleMember)
	if err != nil {
		return err
	}
	var keys []string
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		if err := lockBoard(r.Context(), tx, boardID); err != nil {
			return err
		}
		if keys, err = deleteAttachmentRows(r.Context(), tx, `card_id = $1`, cardID); err != nil {
			return err
		}
		tag, err := tx.Exec(r.Context(), `DELETE FROM cards WHERE id = $1 AND archived`, cardID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return newError(http.StatusConflict, "only archived cards can be deleted")
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.removeFiles(r.Context(), keys)
	s.notify(r, event{BoardID: boardID, Type: "card.deleted", CardID: cardID})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) moveCard(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindCard, cardID, roleMember)
	if err != nil {
		return err
	}
	var body struct {
		ListID string `json:"list_id"`
		Index  int    `json:"index"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	var targetBoardID string
	var targetArchived bool
	err = s.db.QueryRow(r.Context(), `SELECT board_id, archived FROM lists WHERE id::text = $1`, body.ListID).
		Scan(&targetBoardID, &targetArchived)
	if err != nil || targetBoardID != boardID {
		return badRequest("list_id must be a list of the same board")
	}
	if targetArchived {
		return badRequest("list_id is an archived list")
	}

	result := moveResult{ID: cardID, ListID: body.ListID}
	var fromListID string
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		if err := lockBoard(r.Context(), tx, boardID); err != nil {
			return err
		}
		if err := tx.QueryRow(r.Context(), `SELECT list_id FROM cards WHERE id = $1`, cardID).Scan(&fromListID); err != nil {
			return err
		}
		var err error
		result.Position, result.Renumbered, err = moveTo(r.Context(), tx, "cards", "list_id", body.ListID, cardID, body.Index)
		return err
	})
	if err != nil {
		return err
	}
	s.logActivity(r.Context(), boardID, &cardID, me, "card_moved",
		map[string]any{"from_list_id": fromListID, "to_list_id": body.ListID})
	s.notify(r, event{BoardID: boardID, Type: "card.moved", CardID: cardID, ListID: body.ListID})
	writeJSON(w, http.StatusOK, result)
	return nil
}
