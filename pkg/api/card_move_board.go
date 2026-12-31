package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
)

// Moving a card to a board of another owner, see "Moving cards between boards" in
// docs/design.md.

type moveCardToBoardRequest struct {
	ListID    string `json:"list_id" doc:"An open list of another board where the caller is an editor or the owner."`
	Placement string `json:"placement" enum:"top,bottom" doc:"Where the card goes in the list; defaults to the bottom."`
}

// namedUser is a person as the history of a move names them.
type namedUser struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// movedBoardData is what a card_moved_board row stores: ids and numbers, and what the move did
// not take along. redactMoveData turns it into what a reader may see.
type movedBoardData struct {
	FromBoardID     string         `json:"from_board_id"`
	FromNumber      int            `json:"from_number"`
	ToBoardID       string         `json:"to_board_id"`
	ToNumber        int            `json:"to_number"`
	FromListID      string         `json:"from_list_id"`
	ListID          string         `json:"list_id"`
	LabelsCarried   []string       `json:"labels_carried"`
	LabelsDropped   []droppedLabel `json:"labels_dropped"`
	MembersRemoved  []namedUser    `json:"members_removed"`
	WatchersRemoved []namedUser    `json:"watchers_removed"`
	LinksDropped    []droppedLink  `json:"links_dropped"`
}

// leftBoardData is what a card_left_board row stores: what the board knew of the card.
type leftBoardData struct {
	Number    int    `json:"number"`
	Title     string `json:"title"`
	ToBoardID string `json:"to_board_id"`
}

// requireMovable refuses what cannot move or cannot be moved to: an archived card, a template
// card, an archived or template board on either side, an archived list. It reads on db, and the
// handler asks it again in the transaction, since an archive may have run while the request waited.
func requireMovable(ctx context.Context, db querier, cardID, sourceBoardID, targetBoardID, listID string) error {
	var isCardArchived, isTemplateCard, isListArchived bool
	err := db.QueryRow(ctx, `SELECT archived, is_template FROM cards WHERE id = $1 AND board_id = $2`, cardID, sourceBoardID).Scan(&isCardArchived, &isTemplateCard)
	if errors.Is(err, pgx.ErrNoRows) {
		// The caller was let in for the board the card was on, and it has left since: the answer
		// of every request in that case, and no word of where it went.
		return errObjectMoved
	}
	if err != nil {
		return err
	}
	if err := db.QueryRow(ctx, `SELECT archived FROM lists WHERE id = $1 AND board_id = $2`, listID, targetBoardID).Scan(&isListArchived); err != nil {
		return err
	}
	for _, board := range []struct {
		id, side string
	}{{sourceBoardID, "the card's board"}, {targetBoardID, "the other board"}} {
		var isArchived, isTemplate bool
		if err := db.QueryRow(ctx, `SELECT archived, is_template FROM boards WHERE id = $1`, board.id).Scan(&isArchived, &isTemplate); err != nil {
			return err
		}
		switch {
		case isArchived:
			return newError(http.StatusConflict, board.side+" is archived: restore the board first")
		case isTemplate && board.id == targetBoardID:
			return newError(http.StatusConflict, "a template board has no cards to move into")
		case isTemplate:
			return newError(http.StatusConflict, "the cards of a template board stay on it")
		}
	}
	switch {
	case isCardArchived:
		return newError(http.StatusConflict, "the card is archived: unarchive it first")
	case isTemplateCard:
		return newError(http.StatusConflict, "a template card stays on its board")
	case isListArchived:
		return badRequest("list_id is an archived list")
	}
	return nil
}

// moveCardToBoard moves a card to a list of another board where the caller is an editor too. The
// card keeps its id, text, checklists, comments, files and history; it takes the next number of
// the board (or the one it had there, if it was there before), and its old reference stays an
// alias for whoever may read it on its new board. Labels are matched by name, and members,
// watchers and links that make no sense on the new board are dropped. The history gets one entry
// per board, which each side reads as far as the reader may know the other.
func (s *Server) moveCardToBoard(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	// Closed for the inbox: a card of an inbox answers as if it were not there.
	sourceBoardID, err := s.requireRoleFor(r.Context(), me, kindCard, cardID, roleEditor)
	if err != nil {
		return err
	}
	var body moveCardToBoardRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	listID, err := parseID(body.ListID)
	if err != nil {
		return badRequest("list_id must be a list of a board where you are an editor")
	}
	if body.Placement == "" {
		body.Placement = placementBottom
	}
	if body.Placement != placementTop && body.Placement != placementBottom {
		return badRequest("placement must be " + placementTop + " or " + placementBottom)
	}
	// The same answer for a list that does not exist and for one on a board the caller may not edit.
	targetBoardID, err := s.requireTargetList(r.Context(), me, listID)
	if err != nil {
		return err
	}
	if targetBoardID == sourceBoardID {
		return badRequest("use move for a list of the same board")
	}
	s.pause(r.Context())
	if err := requireMovable(r.Context(), s.db, cardID, sourceBoardID, targetBoardID, listID); err != nil {
		return err
	}
	copiesAllowed, err := s.takeCopyAllowance(r.Context(), me.ID, listID)
	if err != nil {
		return err
	}

	// Both boards are found without a lock, so the plan is made again when the card or the list moved.
	planAutomation, requireSamePeople := s.automationPlan(r.Context(), targetBoardID, listID)
	plan := func() (txPlan, error) {
		if err := s.db.QueryRow(r.Context(), `SELECT board_id FROM cards WHERE id = $1`, cardID).Scan(&sourceBoardID); err != nil {
			return txPlan{}, err
		}
		if err := s.db.QueryRow(r.Context(), `SELECT board_id FROM lists WHERE id = $1`, listID).Scan(&targetBoardID); err != nil {
			return txPlan{}, err
		}
		planned, err := planAutomation()
		return planned.readBoards(sourceBoardID, targetBoardID), err
	}
	var moved cardDetail
	err = s.inTxReplanned(r.Context(), plan, func(tx pgx.Tx) error {
		if err := requireSamePeople(tx); err != nil {
			return err
		}
		if err := requireSameIDs(r.Context(), tx, []string{targetBoardID}, `SELECT board_id FROM lists WHERE id = $1`, listID); err != nil {
			return err
		}
		if err := requireSameIDs(r.Context(), tx, []string{sourceBoardID}, `SELECT board_id FROM cards WHERE id = $1`, cardID); err != nil {
			return err
		}
		if targetBoardID == sourceBoardID {
			return badRequest("use move for a list of the same board")
		}
		if err := requireMovable(r.Context(), tx, cardID, sourceBoardID, targetBoardID, listID); err != nil {
			return err
		}
		if err := s.requireRoomForOpenCard(r.Context(), tx, targetBoardID); err != nil {
			return err
		}
		var err error
		moved, err = s.writeCardMove(r, tx, me, cardMove{
			cardID: cardID, sourceBoardID: sourceBoardID, targetBoardID: targetBoardID, listID: listID,
			placement: body.Placement, copiesAllowed: copiesAllowed,
		})
		return err
	})
	if err != nil {
		return err
	}
	s.queueCardPreviews(r.Context(), cardID)
	writeJSON(w, http.StatusOK, moved)
	return nil
}

// cardMove is what writeCardMove moves: the card and the places it leaves and goes to.
type cardMove struct {
	cardID, sourceBoardID, targetBoardID, listID string
	placement                                    string
	copiesAllowed                                int
}

// writeCardMove does the writes of a move in the order the database needs (migration 00075: no
// state of the transaction may have a live number and an alias that are equal, or a link of a
// local type between two boards). The caller holds both boards and has checked everything.
func (s *Server) writeCardMove(r *http.Request, tx pgx.Tx, me *user, move cardMove) (cardDetail, error) {
	ctx := r.Context()
	var fromNumber int
	var fromListID, title string
	if err := tx.QueryRow(ctx, `SELECT number, list_id, title FROM cards WHERE id = $1`, move.cardID).Scan(&fromNumber, &fromListID, &title); err != nil {
		return cardDetail{}, err
	}

	// A card that was on the board before takes its old number back, so LT -> SL -> LT is LT-149
	// again and a card has one number per board; any other takes the next one.
	number := 0
	err := tx.QueryRow(ctx, `DELETE FROM card_number_aliases WHERE card_id = $1 AND board_id = $2 RETURNING number`, move.cardID, move.targetBoardID).Scan(&number)
	if errors.Is(err, pgx.ErrNoRows) {
		number, err = takeCardNumber(ctx, tx, move.targetBoardID)
	}
	if err != nil {
		return cardDetail{}, err
	}
	positionFor := nextPosition
	if move.placement == placementTop {
		positionFor = firstPosition
	}
	position, err := positionFor(ctx, tx, "cards", "list_id", move.listID)
	if err != nil {
		return cardDetail{}, err
	}
	droppedLinks, err := convertBoardLocalLinks(ctx, tx, move.cardID, move.sourceBoardID)
	if err != nil {
		return cardDetail{}, err
	}
	_, err = tx.Exec(ctx,
		`UPDATE cards SET board_id = $2, list_id = $3, number = $4, position = $5, list_entered_at = now(), updated_at = now() WHERE id = $1`,
		move.cardID, move.targetBoardID, move.listID, number, position)
	if err != nil {
		return cardDetail{}, err
	}
	// A conflict here is a bug: the plan holds both boards, so it fails the request.
	_, err = tx.Exec(ctx, `INSERT INTO card_number_aliases (board_id, number, card_id) VALUES ($1, $2, $3)`, move.sourceBoardID, fromNumber, move.cardID)
	if err != nil {
		return cardDetail{}, err
	}
	// The files stay the same rows (see moveInboxCard); only their board changes.
	if _, err := tx.Exec(ctx, `UPDATE attachments SET board_id = $2 WHERE card_id = $1`, move.cardID, move.targetBoardID); err != nil {
		return cardDetail{}, err
	}

	mapping, err := mapCardLabels(ctx, tx, move.cardID, move.targetBoardID, s.budgets.LabelsPerCard)
	if err != nil {
		return cardDetail{}, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM card_labels WHERE card_id = $1`, move.cardID); err != nil {
		return cardDetail{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO card_labels (card_id, label_id) SELECT $1, unnest($2::uuid[])`, move.cardID, mapping.Keep); err != nil {
		return cardDetail{}, err
	}

	// People who cannot read the new board as members leave the card, before the history is
	// written: the watchers among them must not hear of the move.
	membersRemoved, err := removeFromCard(ctx, tx, move, `DELETE FROM card_members m USING users u WHERE m.card_id = $1 AND u.id = m.user_id AND `+boardRoleBelowSQL("$2::uuid", "m.user_id", roleViewer)+` RETURNING u.id, u.name`)
	if err != nil {
		return cardDetail{}, err
	}
	watchersRemoved, err := removeFromCard(ctx, tx, move, `DELETE FROM watches w USING users u WHERE w.object_kind = 'card' AND w.object_id = $1 AND u.id = w.user_id AND `+boardRoleBelowSQL("$2::uuid", "w.user_id", roleViewer)+` RETURNING u.id, u.name`)
	if err != nil {
		return cardDetail{}, err
	}

	// The card's history goes with it: only the entries of the boards it left stay where they are.
	if _, err := tx.Exec(ctx, `UPDATE activity SET board_id = $2 WHERE card_id = $1 AND kind <> `+activityCardLeftBoard.sql(), move.cardID, move.targetBoardID); err != nil {
		return cardDetail{}, err
	}
	err = recordActivity(ctx, tx, activityEntry{
		BoardID: &move.targetBoardID, CardID: &move.cardID, ActorID: me.ID, Kind: activityCardMovedBoard,
		Data: movedBoardData{
			FromBoardID: move.sourceBoardID, FromNumber: fromNumber, ToBoardID: move.targetBoardID, ToNumber: number,
			FromListID: fromListID, ListID: move.listID,
			LabelsCarried: mapping.Carried, LabelsDropped: mapping.Dropped,
			MembersRemoved: membersRemoved, WatchersRemoved: watchersRemoved, LinksDropped: nonNil(droppedLinks),
		},
	})
	if err != nil {
		return cardDetail{}, err
	}
	err = recordActivity(ctx, tx, activityEntry{
		BoardID: &move.sourceBoardID, CardID: &move.cardID, ActorID: me.ID, Kind: activityCardLeftBoard, NoWatchers: true,
		Data: leftBoardData{Number: fromNumber, Title: title, ToBoardID: move.targetBoardID},
	})
	if err != nil {
		return cardDetail{}, err
	}

	entered := arrival{boardID: move.targetBoardID, listID: move.listID, cardID: move.cardID, triggeredBy: me.ID, copiesAllowed: move.copiesAllowed}
	if _, err := s.runListAutomation(ctx, tx, entered); err != nil {
		return cardDetail{}, err
	}
	// The views of the board it left drop the card, those of the board it went to add it.
	if err := notify(r, tx, event{BoardID: move.sourceBoardID, Type: eventCardDeleted, CardID: move.cardID}); err != nil {
		return cardDetail{}, err
	}
	if err := notify(r, tx, event{BoardID: move.targetBoardID, Type: eventCardCreated, CardID: move.cardID, ListID: move.listID}); err != nil {
		return cardDetail{}, err
	}
	return loadCardDetail(ctx, tx, me, move.targetBoardID, move.cardID)
}

// removeFromCard runs a DELETE of the card's people ($1 the card, $2 the board it went to) and
// returns who it removed, by name.
func removeFromCard(ctx context.Context, tx pgx.Tx, move cardMove, deleteSQL string) ([]namedUser, error) {
	rows, err := tx.Query(ctx, deleteSQL, move.cardID, move.targetBoardID)
	if err != nil {
		return nil, err
	}
	removed, err := pgx.CollectRows(rows, pgx.RowToStructByPos[namedUser])
	return nonNil(removed), err
}
