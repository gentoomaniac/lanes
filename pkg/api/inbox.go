package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
)

// The personal inbox is a board of kind 'inbox' with one list (see "Personal inbox" in
// docs/design.md). Its handlers ask the door for the owner's role and take no decision of their
// own: the lookup by owner only finds the board that the door is then asked about.

// inboxTitle names the inbox board and its list; it is never shown.
const inboxTitle = "Inbox"

// isInboxBoard says whether the board is a personal inbox. It reads a fact about the board and
// decides no access.
func isInboxBoard(ctx context.Context, db querier, boardID string) (bool, error) {
	var isInbox bool
	err := db.QueryRow(ctx, `SELECT kind = 'inbox' FROM boards WHERE id = $1`, boardID).Scan(&isInbox)
	return isInbox, err
}

// requireOrdinaryBoard is the guard of the routes that do not ask the access function (the admin
// panel and the deletion of a board): an inbox is a board for nobody, an admin included, so it
// answers 404 as for a board that does not exist.
func requireOrdinaryBoard(ctx context.Context, tx pgx.Tx, boardID string) error {
	var isOrdinary bool
	err := tx.QueryRow(ctx, `SELECT kind = 'board' FROM boards WHERE id = $1`, boardID).Scan(&isOrdinary)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !isOrdinary) {
		return errNotFound
	}
	return err
}

// findInbox returns the ids of the account's inbox board and its list; boardID is empty when the
// account has not used its inbox yet.
func findInbox(ctx context.Context, db querier, userID string) (boardID, listID string, err error) {
	err = db.QueryRow(ctx,
		`SELECT b.id, l.id FROM boards b JOIN lists l ON l.board_id = b.id
		 WHERE b.kind = 'inbox' AND b.owner_user_id = $1 ORDER BY l.position, l.id LIMIT 1`, userID).Scan(&boardID, &listID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	return boardID, listID, err
}

// ensureInbox returns the account's inbox, which it makes on first use. A read does not make it.
// The transaction holds the account FOR SHARE first (the actor lock of every change), then
// inserts the board, so that it follows the global lock order; of two first adds at once the
// second finds the row of the first and waits for it to commit.
func (s *Server) ensureInbox(ctx context.Context, me *user) (boardID, listID string, err error) {
	if boardID, listID, err = findInbox(ctx, s.db, me.ID); err != nil || boardID != "" {
		return boardID, listID, err
	}
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx,
			`INSERT INTO boards (kind, title, owner_user_id, created_by, link_previews_enabled)
			 VALUES ('inbox', $1, $2, $2, false) ON CONFLICT (owner_user_id) WHERE kind = 'inbox' DO NOTHING`, inboxTitle, me.ID)
		if err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `SELECT id FROM boards WHERE kind = 'inbox' AND owner_user_id = $1`, me.ID).Scan(&boardID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx,
			`INSERT INTO lists (board_id, title, position) SELECT $1, $2, $3
			 WHERE NOT EXISTS (SELECT 1 FROM lists WHERE board_id = $1)`, boardID, inboxTitle, positionStep)
		if err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT id FROM lists WHERE board_id = $1`, boardID).Scan(&listID)
	})
	return boardID, listID, err
}

func (s *Server) registerInboxRoutes() {
	s.routeAuthed("GET /api/inbox", peopleOnly(s.getInbox))
	s.routeAuthed("POST /api/inbox/cards", peopleOnly(s.createInboxCard))
	s.routeAuthed("POST /api/inbox/cards/{id}/move", peopleOnly(s.moveInboxCard))
}

// maxArchivedInboxCards is how many archived cards the listing sends, the first in the list's
// order; the open cards are limited by the budget of open cards already.
const maxArchivedInboxCards = 200

// inboxExcerptChars is how much of a description the inbox listing carries: the page and the
// tool show the first line, which the card summary does not have.
const inboxExcerptChars = 200

// inboxCard is a card of the inbox listing.
type inboxCard struct {
	cardSummary
	DescriptionExcerpt string `json:"description_excerpt" doc:"The first characters of the description, Markdown as written."`
}

// inboxView is what GET /api/inbox answers.
type inboxView struct {
	BoardID *string `json:"board_id" doc:"The inbox board, which the event stream of the page follows; null until the first card was added."`
	ListID  *string `json:"list_id" doc:"The inbox's one list; null until the first card was added."`
	// Cards are the open cards, newest first, or the archived ones with archived=true.
	Cards         []inboxCard `json:"cards"`
	ArchivedCount int         `json:"archived_count"`
}

// getInbox lists the cards of the caller's inbox. An account that never used it gets an empty
// answer and nothing is made.
func (s *Server) getInbox(w http.ResponseWriter, r *http.Request, me *user) error {
	view := inboxView{Cards: []inboxCard{}}
	boardID, listID, err := findInbox(r.Context(), s.db, me.ID)
	if err != nil {
		return err
	}
	if boardID == "" {
		writeJSON(w, http.StatusOK, view)
		return nil
	}
	if _, err := s.requireBoardOrInboxRole(r.Context(), me, boardID, roleReader); err != nil {
		return err
	}
	view.BoardID, view.ListID = &boardID, &listID
	isArchivedList := r.URL.Query().Get("archived") == "true"
	summaries, err := queryCards(r.Context(), s.db, `c.board_id = $1 AND c.archived = $2`, boardID, isArchivedList)
	if err != nil {
		return err
	}
	if isArchivedList && len(summaries) > maxArchivedInboxCards {
		summaries = summaries[:maxArchivedInboxCards]
	}
	rows, err := s.db.Query(r.Context(),
		`SELECT id::text, left(description, $3) FROM cards WHERE board_id = $1 AND archived = $2`, boardID, isArchivedList, inboxExcerptChars)
	if err != nil {
		return err
	}
	excerpts := map[string]string{}
	for rows.Next() {
		var cardID, excerpt string
		if err := rows.Scan(&cardID, &excerpt); err != nil {
			return err
		}
		excerpts[cardID] = excerpt
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, summary := range summaries {
		view.Cards = append(view.Cards, inboxCard{cardSummary: summary, DescriptionExcerpt: excerpts[summary.ID]})
	}
	err = s.db.QueryRow(r.Context(), `SELECT count(*) FROM cards WHERE board_id = $1 AND archived`, boardID).Scan(&view.ArchivedCount)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, view)
	return nil
}

type createInboxCardRequest struct {
	Title       string `json:"title" doc:"Required; a pasted address is stored as it is, nothing is fetched."`
	Description string `json:"description" doc:"Markdown."`
	Placement   string `json:"placement" enum:"top,bottom" doc:"Where the card goes in the inbox; defaults to the top, because the newest thing comes first."`
}

// createInboxCard adds a card to the caller's inbox, which it makes first when it is the first.
// It is an insert path of cards next to createCard and copyCardTo: the inbox has no list
// automation, so nothing triggers on it.
func (s *Server) createInboxCard(w http.ResponseWriter, r *http.Request, me *user) error {
	var body createInboxCardRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	title := strings.TrimSpace(body.Title)
	if title == "" {
		return badRequest("title is required")
	}
	if err := checkTitle("title", title); err != nil {
		return err
	}
	if err := checkText("description", body.Description); err != nil {
		return err
	}
	switch body.Placement {
	case "":
		body.Placement = placementTop
	case placementTop, placementBottom:
	default:
		return badRequest("placement must be " + placementTop + " or " + placementBottom)
	}

	boardID, listID, err := s.ensureInbox(r.Context(), me)
	if err != nil {
		return err
	}
	if _, err := s.requireBoardOrInboxRole(r.Context(), me, boardID, roleEditor); err != nil {
		return err
	}
	var created cardDetail
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		if err := s.requireRoomForOpenCard(r.Context(), tx, boardID); err != nil {
			return err
		}
		positionFor := firstPosition
		if body.Placement == placementBottom {
			positionFor = nextPosition
		}
		position, err := positionFor(r.Context(), tx, "cards", "list_id", listID)
		if err != nil {
			return err
		}
		number, err := takeCardNumber(r.Context(), tx, boardID)
		if err != nil {
			return err
		}
		var cardID string
		err = tx.QueryRow(r.Context(),
			`INSERT INTO cards (list_id, board_id, number, title, description, position, created_by)
			 VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`,
			listID, boardID, number, title, body.Description, position, me.ID).Scan(&cardID)
		if err != nil {
			return err
		}
		if err := refreshCardLinks(r.Context(), tx, cardID); err != nil {
			return err
		}
		err = recordActivity(r.Context(), tx, activityEntry{
			BoardID: &boardID, CardID: &cardID, ActorID: me.ID, Kind: activityCardCreated,
			Data: map[string]any{"list_id": listID, "title": title},
		})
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
	writeJSON(w, http.StatusCreated, created)
	return nil
}
