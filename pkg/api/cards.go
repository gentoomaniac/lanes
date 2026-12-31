package api

import (
	"context"
	"errors"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/gentoomaniac/lanes/pkg/emoji"
)

// cardSummary is a card as shown on the board: no description text, no comments.
type cardSummary struct {
	ID string `json:"id"`
	// Number is the card's number on its board, never reused; Ref is it behind the board's slug.
	Number         int        `json:"number"`
	Ref            string     `json:"ref" doc:"The board's slug and the card's number, like LT-42."`
	ListID         string     `json:"list_id"`
	Title          string     `json:"title"`
	Position       float64    `json:"position" doc:"Order in the list; use the move endpoint to change it."`
	HasDescription bool       `json:"has_description"`
	DueAt          *time.Time `json:"due_at"`
	DueComplete    bool       `json:"due_complete"`
	StartAt        *time.Time `json:"start_at"`
	CoverColor     *string    `json:"cover_color"`
	Archived       bool       `json:"archived"`
	// IsTemplate marks a card that new cards of the board are made from, see "Templates" in docs/design.md.
	IsTemplate bool `json:"is_template"`
	// Marker is one emoji that shows in front of the title, see "List automation" in docs/design.md.
	Marker          *string  `json:"marker"`
	LabelIDs        []string `json:"label_ids"`
	MemberIDs       []string `json:"member_ids"`
	ChecklistTotal  int      `json:"checklist_total"`
	ChecklistDone   int      `json:"checklist_done"`
	CommentCount    int      `json:"comment_count"`
	AttachmentCount int      `json:"attachment_count"`
	// CoverAttachmentID is an image attachment of the card that is shown as its cover.
	CoverAttachmentID *string `json:"cover_attachment_id"`
	// Blocked: a card that blocks this one is not done. Blocking: this card is not done and
	// blocks one that is not done either. LinkCount counts links of every type.
	Blocked   bool `json:"blocked"`
	Blocking  bool `json:"blocking"`
	LinkCount int  `json:"link_count"`
	// LinkPreview is the first preview of the addresses in the title and description, if one was fetched.
	LinkPreview *linkPreview `json:"link_preview"`
	UpdatedAt   time.Time    `json:"updated_at"`
	// Reactions are the card's emoji with how many people chose each, in the order of the first
	// reaction. They name nobody (the card detail does), so a board stays small.
	Reactions []cardReaction `json:"reactions"`
	// Watching tells whether the viewer (the logged-in user of the request) watches the card
	// itself; false for a visitor.
	Watching bool `json:"watching"`
}

// cardReaction is one emoji on a card as the board shows it.
type cardReaction struct {
	Emoji string `json:"emoji"`
	Count int    `json:"count"`
	Mine  bool   `json:"mine" doc:"Whether the caller reacted with it; false for logged-out visitors."`
}

// requireRoomForOpenCard answers 400 when the board shows as many cards as it may.
func (s *Server) requireRoomForOpenCard(ctx context.Context, tx pgx.Tx, boardID string) error {
	return requireRoom(ctx, tx, "open cards", s.budgets.OpenCardsPerBoard,
		`SELECT count(*) FROM cards c JOIN lists l ON l.id = c.list_id
		  WHERE c.board_id = $1 AND NOT c.archived AND NOT l.archived`, boardID)
}

// queryCards returns card summaries ordered by position. where is a constant SQL condition on
// c (cards) and l (their lists) with the arguments as $1... The viewer (the request's user, for
// Watching) takes the placeholder after the last argument, so where must not use it.
// Blocked and blocking count linked cards whether or not the viewer can read them (user decision
// 2026-12-15): the flags do reveal when a hidden blocker is done, which is accepted.
func queryCards(ctx context.Context, db querier, where string, args ...any) ([]cardSummary, error) {
	viewerPlaceholder := "$" + strconv.Itoa(len(args)+1)
	queryArgs := append(slices.Clone(args), viewerOf(ctx))
	rows, err := db.Query(ctx,
		`SELECT c.id, c.number, `+cardRefSQL("c")+`, c.list_id, c.title, c.position, c.description <> '', c.due_at, c.due_complete, c.start_at,
		        c.cover_color, c.archived, c.is_template, c.marker,
		        coalesce((SELECT array_agg(label_id::text) FROM card_labels WHERE card_id = c.id), '{}'),
		        coalesce((SELECT array_agg(user_id::text) FROM card_members WHERE card_id = c.id), '{}'),
		        (SELECT count(*) FROM checklist_items ci JOIN checklists cl ON cl.id = ci.checklist_id
		          WHERE cl.card_id = c.id),
		        (SELECT count(*) FROM checklist_items ci JOIN checklists cl ON cl.id = ci.checklist_id
		          WHERE cl.card_id = c.id AND ci.done),
		        (SELECT count(*) FROM comments WHERE card_id = c.id),
		        (SELECT count(*) FROM attachments WHERE card_id = c.id AND comment_id IS NULL AND NOT is_draft AND deleted_at IS NULL),
		        c.cover_attachment_id,
		        EXISTS (SELECT 1 FROM card_links k JOIN link_types t ON t.id = k.link_type_id AND t.blocks_target
		                JOIN cards oc ON oc.id = k.from_card_id JOIN lists ol ON ol.id = oc.list_id
		                WHERE k.to_card_id = c.id AND NOT `+cardIsDone("oc", "ol")+`),
		        NOT `+cardIsDone("c", "l")+` AND EXISTS (SELECT 1 FROM card_links k
		                JOIN link_types t ON t.id = k.link_type_id AND t.blocks_target
		                JOIN cards oc ON oc.id = k.to_card_id JOIN lists ol ON ol.id = oc.list_id
		                WHERE k.from_card_id = c.id AND NOT `+cardIsDone("oc", "ol")+`),
		        (SELECT count(*) FROM card_links k WHERE k.from_card_id = c.id)
		          + (SELECT count(*) FROM card_links k WHERE k.to_card_id = c.id),
		        `+firstLinkPreviewSQL+`, c.updated_at,
		        coalesce((SELECT jsonb_agg(jsonb_build_object('emoji', emoji, 'count', total, 'mine', mine)
		                                   ORDER BY first_at, emoji)
		                  FROM (SELECT emoji, count(*) AS total, min(created_at) AS first_at,
		                               coalesce(bool_or(user_id = `+viewerPlaceholder+`::uuid), false) AS mine
		                        FROM reactions WHERE card_id = c.id GROUP BY emoji) groups), '[]'),
		        EXISTS (SELECT 1 FROM watches w WHERE w.user_id = `+viewerPlaceholder+`::uuid
		                AND w.object_kind = 'card' AND w.object_id = c.id)
		 FROM cards c JOIN lists l ON l.id = c.list_id
		 WHERE `+where+` ORDER BY c.position`, queryArgs...)
	if err != nil {
		return nil, err
	}
	cards, err := pgx.CollectRows(rows, pgx.RowToStructByPos[cardSummary])
	if cards == nil {
		cards = []cardSummary{}
	}
	if err != nil {
		return nil, err
	}
	enabled, err := linkPreviewsEnabled(ctx, db)
	if err != nil || enabled {
		markTitleLinks(cards)
		return cards, err
	}
	for i := range cards {
		cards[i].LinkPreview = nil
	}
	return cards, nil
}

// markTitleLinks sets IsTitle on the cards' first previews.
func markTitleLinks(cards []cardSummary) {
	for i := range cards {
		if cards[i].LinkPreview != nil {
			markTitleLink(cards[i].Title, cards[i].LinkPreview)
		}
	}
}

// cardDetail is a card as shown in the card dialog: the summary plus everything on the card.
type cardDetail struct {
	cardSummary
	BoardID     string       `json:"board_id"`
	BoardKind   string       `json:"board_kind" enum:"board,inbox" doc:"inbox for a card of the caller's personal inbox, which has no labels, members, links or reactions and no board to read."`
	Description string       `json:"description" doc:"Markdown."`
	CreatedBy   *string      `json:"created_by"`
	CreatedAt   time.Time    `json:"created_at"`
	Labels      []label      `json:"labels"`
	Members     []cardMember `json:"members"`
	Checklists  []checklist  `json:"checklists"`
	// Refs says what the reader may know of the #card:<id> tokens in the description.
	Refs        map[string]*cardTokenRef `json:"refs"`
	Comments    []comment                `json:"comments"`
	Reactions   []reactionGroup          `json:"reactions"`
	Attachments []attachment             `json:"attachments"`
	// LinkPreviews are the previews of up to three addresses in the title and description.
	LinkPreviews []linkPreview `json:"link_previews"`
	// PendingLinkPreviews are the addresses whose preview is still to be fetched.
	PendingLinkPreviews []string `json:"pending_link_previews"`
	// DismissedLinkPreviews are the addresses an editor removed the preview of.
	DismissedLinkPreviews []string `json:"dismissed_link_previews"`
}

type cardMember struct {
	UserID      string  `json:"user_id"`
	Name        string  `json:"name"`
	Email       string  `json:"email,omitempty"`
	AvatarColor string  `json:"avatar_color"`
	AvatarURL   *string `json:"avatar_url"`
	IsBot       bool    `json:"is_bot"`
	// Bot is set for a bot: whose it is, to show it with its owner's avatar.
	Bot *botBadge `json:"bot" db:"-"`
}

func (s *Server) registerCardRoutes() {
	s.routePublicRead("GET /api/cards/{id}", s.getCard)
	s.routeAuthed("PATCH /api/cards/{id}", s.patchCard)
	s.routeAuthed("DELETE /api/cards/{id}", s.deleteCard)
	s.routeAuthed("POST /api/cards/{id}/move", s.moveCard)
	s.routeAuthed("POST /api/cards/{id}/move-board", s.moveCardToBoard)
}

type createCardRequest struct {
	Title string `json:"title" doc:"Required, unless the card is made from a template: then it defaults to the template's."`
	// TemplateID makes the card a copy of a template card of the same board.
	TemplateID string `json:"template_id" doc:"A template card of the same board: its description, cover colour, labels and checklists (unchecked) are copied."`
}

func (s *Server) createCard(w http.ResponseWriter, r *http.Request, me *user) error {
	listID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindList, listID, roleEditor)
	if err != nil {
		return err
	}
	var body createCardRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	title := strings.TrimSpace(body.Title)
	if title == "" && body.TemplateID == "" {
		return badRequest("title is required")
	}
	if err := checkTitle("title", title); err != nil {
		return err
	}
	templateID := ""
	if body.TemplateID != "" {
		if templateID, err = parseID(body.TemplateID); err != nil {
			return badRequest("template_id must be a template card of this board")
		}
		if !s.cardCopyStarts.allow(me.ID, 1) {
			return errTooManyCardCopies
		}
	}
	copiesAllowed, err := s.takeCopyAllowance(r.Context(), me.ID, listID)
	if err != nil {
		return err
	}
	var cardID string
	var created cardDetail
	// The board is locked before the insert takes its foreign key locks on list and board;
	// deleteList locks in this order too. The people of the list's automation are locked first.
	plan, requireSamePeople := s.automationPlan(r.Context(), boardID, listID)
	err = s.inTxReplanned(r.Context(), plan, func(tx pgx.Tx) error {
		if err := requireSamePeople(tx); err != nil {
			return err
		}
		var listArchived bool
		if err := tx.QueryRow(r.Context(), `SELECT archived FROM lists WHERE id = $1`, listID).Scan(&listArchived); err != nil {
			return err
		}
		if listArchived {
			return badRequest("the list is archived")
		}
		if err := s.requireRoomForOpenCard(r.Context(), tx, boardID); err != nil {
			return err
		}
		activityData := map[string]any{"list_id": listID, "title": title}
		if templateID != "" {
			if cardID, title, err = copyTemplateCard(r.Context(), tx, boardID, listID, templateID, title, me.ID); err != nil {
				return err
			}
			activityData["title"] = title
			activityData["template_id"] = templateID
		} else {
			position, err := nextPosition(r.Context(), tx, "cards", "list_id", listID)
			if err != nil {
				return err
			}
			number, err := takeCardNumber(r.Context(), tx, boardID)
			if err != nil {
				return err
			}
			err = tx.QueryRow(r.Context(),
				`INSERT INTO cards (list_id, board_id, number, title, position, created_by) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
				listID, boardID, number, title, position, me.ID).Scan(&cardID)
			if err != nil {
				return err
			}
		}
		if err := refreshCardLinks(r.Context(), tx, cardID); err != nil {
			return err
		}
		if err := autoWatch(r.Context(), tx, settingWatchCreatedCards, me.ID, "card", cardID, boardID); err != nil {
			return err
		}
		err = recordActivity(r.Context(), tx, activityEntry{
			BoardID: &boardID, CardID: &cardID, ActorID: me.ID, Kind: activityCardCreated, Data: activityData,
		})
		if err != nil {
			return err
		}
		_, err = s.runListAutomation(r.Context(), tx, arrival{boardID: boardID, listID: listID, cardID: cardID, triggeredBy: me.ID, copiesAllowed: copiesAllowed})
		if err != nil {
			return err
		}
		if err := notify(r, tx, event{BoardID: boardID, Type: eventCardCreated, CardID: cardID, ListID: listID}); err != nil {
			return err
		}
		created, err = loadCardDetail(r.Context(), tx, me, boardID, cardID)
		return err
	})
	if err != nil {
		return err
	}
	s.queueCardPreviews(r.Context(), cardID)
	writeJSON(w, http.StatusCreated, created)
	return nil
}

func (s *Server) getCard(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, _, err := s.requireCardRoleFor(r.Context(), me, kindCard, cardID, roleReader)
	if err != nil {
		return err
	}
	s.pause(r.Context())
	// A mutation answers with loadCardDetail in its own transaction instead.
	var card cardDetail
	err = s.readCardOnBoard(r.Context(), cardID, boardID, func(db querier) error {
		var err error
		card, err = loadCardDetailPausing(r.Context(), db, me, boardID, cardID, func() { s.pause(r.Context()) })
		s.pause(r.Context())
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, card)
	return nil
}

// loadCardDetail reads the card with its details, on the board the caller's access was checked
// for: a card that is on another board by now is not found. A mutation calls it in its
// transaction, which checked that the user may still change the card, so that the answer is what
// was committed and nothing is read after the access was lost. me is nil for logged-out visitors
// of world boards; like everybody who only reads the board, they do not get to see email
// addresses.
func loadCardDetail(ctx context.Context, db querier, me *user, boardID, cardID string) (cardDetail, error) {
	return loadCardDetailPausing(ctx, db, me, boardID, cardID, func() {})
}

// loadCardDetailPausing is loadCardDetail that calls afterSummary between its first statement and
// the others, which is where a test moves the card (see Server.pause).
func loadCardDetailPausing(ctx context.Context, db querier, me *user, boardID, cardID string, afterSummary func()) (cardDetail, error) {
	summaries, err := queryCards(ctx, db, `c.id = $1 AND c.board_id = $2`, cardID, boardID)
	if err != nil {
		return cardDetail{}, err
	}
	afterSummary()
	if len(summaries) == 0 {
		return cardDetail{}, errNotFound
	}
	card := cardDetail{cardSummary: summaries[0]}
	err = db.QueryRow(ctx,
		`SELECT c.board_id, b.kind, c.description, c.created_by, c.created_at
		 FROM cards c JOIN boards b ON b.id = c.board_id WHERE c.id = $1`, cardID).
		Scan(&card.BoardID, &card.BoardKind, &card.Description, &card.CreatedBy, &card.CreatedAt)
	if err != nil {
		return cardDetail{}, err
	}

	rows, err := db.Query(ctx,
		`SELECT l.id, l.name, l.color FROM card_labels cl JOIN labels l ON l.id = cl.label_id
		 WHERE cl.card_id = $1 ORDER BY l.color, l.id`, cardID)
	if err != nil {
		return cardDetail{}, err
	}
	if card.Labels, err = pgx.CollectRows(rows, pgx.RowToStructByPos[label]); err != nil {
		return cardDetail{}, err
	}
	rows, err = db.Query(ctx,
		`SELECT u.id, u.name, u.email, u.avatar_color, `+avatarURLColumn("u.")+`, u.is_bot FROM card_members cm JOIN users u ON u.id = cm.user_id
		 WHERE cm.card_id = $1 ORDER BY lower(u.name)`, cardID)
	if err != nil {
		return cardDetail{}, err
	}
	if card.Members, err = pgx.CollectRows(rows, pgx.RowToStructByPos[cardMember]); err != nil {
		return cardDetail{}, err
	}
	err = attachBotBadges(ctx, db, viewerOf(ctx), card.Members, func(m *cardMember) (string, **botBadge) {
		return m.UserID, &m.Bot
	})
	if err != nil {
		return cardDetail{}, err
	}
	if card.Checklists, err = cardChecklists(ctx, db, cardID); err != nil {
		return cardDetail{}, err
	}
	commentPage, err := cardComments(ctx, db, cardID, userIDOf(me), nil, nil, commentPageSize)
	if err != nil {
		return cardDetail{}, err
	}
	card.Comments = commentPage.Comments
	refs, err := cardTokenRefsOf(ctx, db, viewerIDOf(me), card.Description)
	if err != nil {
		return cardDetail{}, err
	}
	card.Refs = refs[0]
	if card.Reactions, err = reactionsOfOne(ctx, db, onCard, cardID, userIDOf(me)); err != nil {
		return cardDetail{}, err
	}
	if card.Attachments, err = cardAttachments(ctx, db, cardID); err != nil {
		return cardDetail{}, err
	}
	if card.LinkPreviews, err = cardLinkPreviews(ctx, db, cardID, card.Title); err != nil {
		return cardDetail{}, err
	}
	if card.PendingLinkPreviews, err = cardPendingLinks(ctx, db, cardID); err != nil {
		return cardDetail{}, err
	}
	if card.DismissedLinkPreviews, err = cardDismissedLinks(ctx, db, cardID); err != nil {
		return cardDetail{}, err
	}
	role, err := boardRoleOf(ctx, db, userIDOf(me), card.BoardID)
	if err != nil {
		return cardDetail{}, err
	}
	if role < roleViewer {
		for i := range card.Members {
			card.Members[i].Email = ""
		}
	}
	return card, nil
}

type patchCardRequest struct {
	Title       *string             `json:"title"`
	Description *string             `json:"description"`
	DueAt       optional[time.Time] `json:"due_at"`
	DueComplete *bool               `json:"due_complete"`
	StartAt     optional[time.Time] `json:"start_at"`
	CoverColor  optional[string]    `json:"cover_color"`
	Archived    *bool               `json:"archived"`
	IsTemplate  *bool               `json:"is_template"`
	Marker      optional[string]    `json:"marker" doc:"One emoji of the bundled list, or null to clear it."`
	// CoverAttachmentID must name an image attachment of this card, or be null.
	CoverAttachmentID optional[string] `json:"cover_attachment_id"`
	// DismissLinkPreviews are addresses that get no preview, for the previews that were still
	// placeholders in the editor when the card was saved.
	DismissLinkPreviews []string `json:"dismiss_link_previews" doc:"Addresses (at most 3) the card gets no link preview for; they are stored with the other changes."`
}

func (s *Server) patchCard(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, _, err := s.requireCardRoleFor(r.Context(), me, kindCard, cardID, roleEditor)
	if err != nil {
		return err
	}
	var body patchCardRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if body.Title != nil && strings.TrimSpace(*body.Title) == "" {
		return badRequest("title must not be empty")
	}
	if err := checkOptionalTitle("title", body.Title); err != nil {
		return err
	}
	if err := checkOptionalText("description", body.Description); err != nil {
		return err
	}
	if err := checkOptionalColor("cover_color", body.CoverColor.Value); err != nil {
		return err
	}
	if body.Marker.Value != nil {
		marker, ok := emoji.Canonical(*body.Marker.Value)
		if !ok {
			return badRequest("marker must be exactly one emoji")
		}
		body.Marker.Value = &marker
	}
	dismissed, err := normalizeAddresses(body.DismissLinkPreviews)
	if err != nil {
		return err
	}
	if body.IsTemplate != nil && *body.IsTemplate {
		// Templates make cards of their own board; an inbox has no other card to make.
		isInbox, err := isInboxBoard(r.Context(), s.db, boardID)
		if err != nil {
			return err
		}
		if isInbox {
			return badRequest("a card of the inbox cannot be a template")
		}
	}
	var saved cardDetail
	var unusedPreviewKeys []string
	// Under the board lock like attachment deletion, which would otherwise lock attachment and
	// card in the opposite order.
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		if body.CoverAttachmentID.Value != nil {
			coverID, err := coverImageOf(r.Context(), tx, cardID, *body.CoverAttachmentID.Value)
			if err != nil {
				return err
			}
			body.CoverAttachmentID.Value = &coverID
		}
		var before cardBeforePatch
		err := tx.QueryRow(r.Context(), `SELECT due_at, description, archived FROM cards WHERE id = $1`, cardID).
			Scan(&before.dueAt, &before.description, &before.archived)
		if err != nil {
			return err
		}
		if before.archived && body.Archived != nil && !*body.Archived {
			if err := s.requireRoomForOpenCard(r.Context(), tx, boardID); err != nil {
				return err
			}
			if err := leaveArchivedList(r.Context(), tx, boardID, cardID); err != nil {
				return err
			}
		}
		_, err = tx.Exec(r.Context(),
			`UPDATE cards SET title = coalesce($2, title), description = coalesce($3, description),
		        due_at = CASE WHEN $4 THEN $5::timestamptz ELSE due_at END,
		        due_complete = coalesce($6, due_complete),
		        start_at = CASE WHEN $7 THEN $8::timestamptz ELSE start_at END,
		        cover_color = CASE WHEN $9 THEN $10::text ELSE cover_color END,
		        archived = coalesce($11, archived),
		        cover_attachment_id = CASE WHEN $12 THEN $13::uuid ELSE cover_attachment_id END,
		        is_template = coalesce($14, is_template),
		        marker = CASE WHEN $15 THEN $16::text ELSE marker END,
		        updated_at = now()
		 WHERE id = $1`,
			cardID, body.Title, body.Description, body.DueAt.Set, body.DueAt.Value, body.DueComplete,
			body.StartAt.Set, body.StartAt.Value, body.CoverColor.Set, body.CoverColor.Value, body.Archived,
			body.CoverAttachmentID.Set, body.CoverAttachmentID.Value, body.IsTemplate,
			body.Marker.Set, body.Marker.Value)
		if err != nil {
			return err
		}
		if err := recordDismissals(r.Context(), tx, cardID, dismissed); err != nil {
			return err
		}
		if body.Title != nil || body.Description != nil || len(dismissed) > 0 {
			if err := refreshCardLinks(r.Context(), tx, cardID); err != nil {
				return err
			}
		}
		if unusedPreviewKeys, err = deleteUnusedLinkPreviews(r.Context(), tx, boardID, dismissed); err != nil {
			return err
		}
		if err := recordCardChanges(r.Context(), tx, boardID, cardID, me.ID, body, before); err != nil {
			return err
		}
		if err := notify(r, tx, event{BoardID: boardID, Type: eventCardUpdated, CardID: cardID}); err != nil {
			return err
		}
		saved, err = loadCardDetail(r.Context(), tx, me, boardID, cardID)
		return err
	})
	if err != nil {
		return err
	}
	s.removeFiles(r.Context(), unusedPreviewKeys)
	s.queueCardPreviews(r.Context(), cardID)
	writeJSON(w, http.StatusOK, saved)
	return nil
}

// coverImageOf returns the normalised id of the cover attachment, which must be an image
// attached to the card itself (not to one of its comments, and no draft).
func coverImageOf(ctx context.Context, tx pgx.Tx, cardID, rawAttachmentID string) (string, error) {
	coverID, idErr := parseID(rawAttachmentID)
	isCoverImage := false
	if idErr == nil {
		err := tx.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM attachments WHERE id = $1 AND card_id = $2 AND comment_id IS NULL AND NOT is_draft AND deleted_at IS NULL AND content_type = ANY($3))`,
			coverID, cardID, inlineTypeList()).Scan(&isCoverImage)
		if err != nil {
			return "", err
		}
	}
	if !isCoverImage {
		return "", badRequest("cover_attachment_id must be an image attached to this card")
	}
	return coverID, nil
}

// cardBeforePatch is what patchCard compares the new values with for the activity feed.
type cardBeforePatch struct {
	dueAt       *time.Time
	description string
	archived    bool
}

// recordCardChanges writes an activity entry for each change in the patch that the feed shows.
func recordCardChanges(ctx context.Context, tx pgx.Tx, boardID, cardID, actorID string, body patchCardRequest, before cardBeforePatch) error {
	record := func(kind activityKind, data map[string]any) error {
		return recordActivity(ctx, tx, activityEntry{
			BoardID: &boardID, CardID: &cardID, ActorID: actorID, Kind: kind, Data: data,
		})
	}
	if body.Archived != nil && *body.Archived != before.archived {
		kind := activityCardRestored
		if *body.Archived {
			kind = activityCardArchived
		}
		if err := record(kind, map[string]any{}); err != nil {
			return err
		}
	}
	if body.DueAt.Set && !sameInstant(before.dueAt, body.DueAt.Value) {
		if err := record(activityCardDueChanged, map[string]any{"from": before.dueAt, "to": body.DueAt.Value}); err != nil {
			return err
		}
	}
	if body.Description != nil && *body.Description != before.description {
		return record(activityCardDescriptionChanged, map[string]any{})
	}
	return nil
}

// leaveArchivedList moves a card that is about to be restored to the end of the board's first
// open list when its own list is archived (it would stay invisible there). A card whose list is
// open is restored in place.
func leaveArchivedList(ctx context.Context, tx pgx.Tx, boardID, cardID string) error {
	var listArchived bool
	err := tx.QueryRow(ctx, `SELECT l.archived FROM cards c JOIN lists l ON l.id = c.list_id WHERE c.id = $1`, cardID).Scan(&listArchived)
	if err != nil || !listArchived {
		return err
	}
	var firstListID string
	err = tx.QueryRow(ctx, `SELECT id FROM lists WHERE board_id = $1 AND NOT archived ORDER BY position, id LIMIT 1`, boardID).
		Scan(&firstListID)
	if errors.Is(err, pgx.ErrNoRows) {
		return newError(http.StatusConflict, "the card's list is archived and the board has no other list: restore a list first")
	}
	if err != nil {
		return err
	}
	_, _, err = moveTo(ctx, tx, "cards", "list_id", firstListID, cardID, math.MaxInt32)
	return err
}

// sameInstant compares two optional times by the instant they denote.
func sameInstant(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

// deleteCard deletes for good; cards have to be archived first so that a stray click cannot
// destroy work.
func (s *Server) deleteCard(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, _, err := s.requireCardRoleFor(r.Context(), me, kindCard, cardID, roleEditor)
	if err != nil {
		return err
	}
	var keys []string
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		if keys, err = deleteAttachmentRows(r.Context(), tx, `card_id = $1`, cardID); err != nil {
			return err
		}
		var number int
		var title, listID string
		err = tx.QueryRow(r.Context(), `DELETE FROM cards WHERE id = $1 AND archived RETURNING number, title, list_id`, cardID).
			Scan(&number, &title, &listID)
		if errors.Is(err, pgx.ErrNoRows) {
			return newError(http.StatusConflict, "only archived cards can be deleted")
		}
		if err != nil {
			return err
		}
		// The row has no card (the delete would null it): the number and the title are what the log
		// has left of it, and the card's earlier rows lose their card_id the same way.
		err = recordActivity(r.Context(), tx, activityEntry{
			BoardID: &boardID, ActorID: me.ID, Kind: activityCardDeleted,
			Data: map[string]any{"card_id": cardID, "number": number, "title": title, "list_id": listID},
		})
		if err != nil {
			return err
		}
		return notify(r, tx, event{BoardID: boardID, Type: eventCardDeleted, CardID: cardID})
	})
	if err != nil {
		return err
	}
	s.removeFiles(r.Context(), keys)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type moveCardRequest struct {
	ListID string `json:"list_id"`
	Index  int    `json:"index"`
}

func (s *Server) moveCard(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, _, err := s.requireCardRoleFor(r.Context(), me, kindCard, cardID, roleEditor)
	if err != nil {
		return err
	}
	var body moveCardRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	listID, err := parseID(body.ListID)
	if err != nil {
		return badRequest("list_id must be a list of the same board")
	}
	var targetBoardID string
	var targetArchived bool
	err = s.db.QueryRow(r.Context(), `SELECT board_id, archived FROM lists WHERE id = $1`, listID).
		Scan(&targetBoardID, &targetArchived)
	if err != nil || targetBoardID != boardID {
		return badRequest("list_id must be a list of the same board")
	}
	if targetArchived {
		return badRequest("list_id is an archived list")
	}

	// A card that is likely to arrive in the list pays for the copies its automation may make
	// before the transaction, see takeCopyAllowance; the transaction decides what really happens.
	var likelyFromListID string
	var isOpenCard bool
	err = s.db.QueryRow(r.Context(), `SELECT list_id, NOT archived AND NOT is_template FROM cards WHERE id = $1`, cardID).
		Scan(&likelyFromListID, &isOpenCard)
	if err != nil {
		return err
	}
	copiesAllowed := 0
	if isOpenCard && likelyFromListID != listID {
		if copiesAllowed, err = s.takeCopyAllowance(r.Context(), me.ID, listID); err != nil {
			return err
		}
	}

	result := moveResult{ID: cardID}
	var fromListID string
	plan, requireSamePeople := s.automationPlan(r.Context(), boardID, listID)
	err = s.inTxReplanned(r.Context(), plan, func(tx pgx.Tx) error {
		if err := requireSamePeople(tx); err != nil {
			return err
		}
		result.ListID, result.AutomationRan = listID, false
		var isCardArchived, isFromListArchived bool
		err := tx.QueryRow(r.Context(),
			`SELECT c.list_id, c.archived, l.archived FROM cards c JOIN lists l ON l.id = c.list_id WHERE c.id = $1`, cardID).
			Scan(&fromListID, &isCardArchived, &isFromListArchived)
		if err != nil {
			return err
		}
		// The card was hidden in an archived list and shows up in the open one.
		if isFromListArchived && !isCardArchived {
			if err := s.requireRoomForOpenCard(r.Context(), tx, boardID); err != nil {
				return err
			}
		}
		result.Position, result.Renumbered, err = moveTo(r.Context(), tx, "cards", "list_id", listID, cardID, body.Index)
		if err != nil {
			return err
		}
		// Reordering within a list is not news to anybody.
		if fromListID != listID {
			err = recordActivity(r.Context(), tx, activityEntry{
				BoardID: &boardID, CardID: &cardID, ActorID: me.ID, Kind: activityCardMoved,
				Data: map[string]any{"from_list_id": fromListID, "to_list_id": listID},
			})
			if err != nil {
				return err
			}
			run, err := s.runListAutomation(r.Context(), tx, arrival{boardID: boardID, listID: listID, cardID: cardID, triggeredBy: me.ID, copiesAllowed: copiesAllowed})
			if err != nil {
				return err
			}
			if run.Ran {
				result.ListID, result.AutomationRan = run.ListID, true
			}
		}
		return notify(r, tx, event{BoardID: boardID, Type: eventCardMoved, CardID: cardID, ListID: listID})
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, result)
	return nil
}
