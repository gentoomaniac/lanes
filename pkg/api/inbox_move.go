package api

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5"
)

type moveInboxCardRequest struct {
	ListID    string `json:"list_id" doc:"An open list of a board where the caller is an editor or the owner."`
	Placement string `json:"placement" enum:"top,bottom" doc:"Where the card goes in the list; defaults to the bottom."`
}

// requireTargetList is requireRoleFor for the list that a card moves to. It stays closed on
// purpose, whatever the card's door says: a list of an inbox, or of a board where the caller is
// not an editor, is no place to move a card to. It returns the list's board.
func (s *Server) requireTargetList(ctx context.Context, me *user, listID string) (string, error) {
	return s.requireRoleFor(ctx, me, kindList, listID, roleEditor)
}

// moveInboxCard moves a card out of the caller's inbox into a list of a board (a card between
// two boards moves with moveCardToBoard). The card keeps its description, checklists, comments
// and files (they hang on its id; the files' rows only learn the new board) and its history,
// takes the next number of the board and leaves labels and members behind: it had none.
func (s *Server) moveInboxCard(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	inboxID, _, err := s.requireCardRoleFor(r.Context(), me, kindCard, cardID, roleEditor)
	if err != nil {
		return err
	}
	// The door also opens cards of boards the caller is an editor of; this route is for the inbox.
	isInbox, err := isInboxBoard(r.Context(), s.db, inboxID)
	if err != nil {
		return err
	}
	if !isInbox {
		return errNotFound
	}
	var body moveInboxCardRequest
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
	targetBoardID, err := s.requireTargetList(r.Context(), me, listID)
	if err != nil {
		return err
	}
	// The list's automation runs for the card as for any arrival; the user chose the list, so
	// its rule is theirs to trigger (see takeCopyAllowance).
	copiesAllowed, err := s.takeCopyAllowance(r.Context(), me.ID, listID)
	if err != nil {
		return err
	}

	// The target board is found without a lock, so the plan is made again when the list is gone.
	planAutomation, requireSamePeople := s.automationPlan(r.Context(), targetBoardID, listID)
	plan := func() (txPlan, error) {
		if err := s.db.QueryRow(r.Context(), `SELECT board_id FROM lists WHERE id = $1`, listID).Scan(&targetBoardID); err != nil {
			return txPlan{}, err
		}
		planned, err := planAutomation()
		return planned.readBoards(inboxID, targetBoardID), err
	}
	var moved cardDetail
	err = s.inTxReplanned(r.Context(), plan, func(tx pgx.Tx) error {
		if err := requireSamePeople(tx); err != nil {
			return err
		}
		if err := requireSameIDs(r.Context(), tx, []string{targetBoardID}, `SELECT board_id FROM lists WHERE id = $1`, listID); err != nil {
			return err
		}
		// Two moves of one card take turns on the inbox lock: the second finds the card gone.
		var isCardArchived, isListArchived bool
		err := tx.QueryRow(r.Context(), `SELECT archived FROM cards WHERE id = $1 AND board_id = $2`, cardID, inboxID).Scan(&isCardArchived)
		if err != nil {
			return err
		}
		if isCardArchived {
			return newError(http.StatusConflict, "the card is archived: unarchive it first")
		}
		if err := tx.QueryRow(r.Context(), `SELECT archived FROM lists WHERE id = $1`, listID).Scan(&isListArchived); err != nil {
			return err
		}
		if isListArchived {
			return badRequest("list_id is an archived list")
		}
		if err := s.requireRoomForOpenCard(r.Context(), tx, targetBoardID); err != nil {
			return err
		}

		number, err := takeCardNumber(r.Context(), tx, targetBoardID)
		if err != nil {
			return err
		}
		positionFor := nextPosition
		if body.Placement == placementTop {
			positionFor = firstPosition
		}
		position, err := positionFor(r.Context(), tx, "cards", "list_id", listID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(),
			`UPDATE cards SET board_id = $2, list_id = $3, number = $4, position = $5, updated_at = now() WHERE id = $1`,
			cardID, targetBoardID, listID, number, position)
		if err != nil {
			return err
		}
		// The files stay the same rows: their keys come from the content and hold no board, and
		// nothing is copied or deleted, so nobody's storage changes.
		if _, err := tx.Exec(r.Context(), `UPDATE attachments SET board_id = $2 WHERE card_id = $1`, cardID, targetBoardID); err != nil {
			return err
		}
		// The history goes with the card, so that its feed is whole on the board.
		if _, err := tx.Exec(r.Context(), `UPDATE activity SET board_id = $2 WHERE card_id = $1`, cardID, targetBoardID); err != nil {
			return err
		}
		err = recordActivity(r.Context(), tx, activityEntry{
			BoardID: &targetBoardID, CardID: &cardID, ActorID: me.ID, Kind: activityCardAddedFromInbox,
			Data: map[string]any{"list_id": listID},
		})
		if err != nil {
			return err
		}
		if _, err := s.runListAutomation(r.Context(), tx, arrival{boardID: targetBoardID, listID: listID, cardID: cardID, triggeredBy: me.ID, copiesAllowed: copiesAllowed}); err != nil {
			return err
		}
		if err := notify(r, tx, event{BoardID: inboxID, Type: eventCardDeleted, CardID: cardID}); err != nil {
			return err
		}
		if err := notify(r, tx, event{BoardID: targetBoardID, Type: eventCardCreated, CardID: cardID, ListID: listID}); err != nil {
			return err
		}
		moved, err = loadCardDetail(r.Context(), tx, me, targetBoardID, cardID)
		return err
	})
	if err != nil {
		return err
	}
	s.queueCardPreviews(r.Context(), cardID)
	writeJSON(w, http.StatusOK, moved)
	return nil
}
