package api

import (
	"context"
	"maps"
	"net/http"

	"github.com/jackc/pgx/v5"
)

func (s *Server) registerCardLabelMemberRoutes() {
	s.routeAuthed("PUT /api/cards/{id}/labels/{labelId}", s.addCardLabel)
	s.routeAuthed("DELETE /api/cards/{id}/labels/{labelId}", s.removeCardLabel)
	s.routeAuthed("PUT /api/cards/{id}/members/{userId}", s.addCardMember)
	s.routeAuthed("DELETE /api/cards/{id}/members/{userId}", s.removeCardMember)
}

func (s *Server) addCardLabel(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, labelID, err := cardAndLinkedID(r, "labelId")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindCard, cardID, roleEditor)
	if err != nil {
		return err
	}
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		if err := s.addLabelToCard(r.Context(), tx, boardID, cardID, labelID); err != nil {
			return err
		}
		return notify(r, tx, event{BoardID: boardID, Type: eventCardDetail, CardID: cardID})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// addLabelToCard puts a label of the board on the card, within the board's limit of labels per
// card. The caller holds the board locked and has checked that the card is on the board.
func (s *Server) addLabelToCard(ctx context.Context, tx pgx.Tx, boardID, cardID, labelID string) error {
	var labelOnBoard bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM labels WHERE id = $1 AND board_id = $2)`,
		labelID, boardID).Scan(&labelOnBoard)
	if err != nil {
		return err
	}
	if !labelOnBoard {
		return errNotFound
	}
	err = requireRoom(ctx, tx, "labels on a card", s.budgets.LabelsPerCard, `SELECT count(*) FROM card_labels WHERE card_id = $1 AND label_id <> $2`, cardID, labelID)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO card_labels (card_id, label_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, cardID, labelID)
	return err
}

func (s *Server) removeCardLabel(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, labelID, err := cardAndLinkedID(r, "labelId")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindCard, cardID, roleEditor)
	if err != nil {
		return err
	}
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `DELETE FROM card_labels WHERE card_id = $1 AND label_id = $2`, cardID, labelID)
		if err != nil {
			return err
		}
		return notify(r, tx, event{BoardID: boardID, Type: eventCardDetail, CardID: cardID})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) addCardMember(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, userID, err := cardAndLinkedID(r, "userId")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindCard, cardID, roleEditor)
	if err != nil {
		return err
	}
	role, err := boardRoleOf(r.Context(), s.db, userID, boardID)
	if err != nil {
		return err
	}
	if role < roleViewer {
		return badRequest("user is not a member of this board")
	}
	err = s.inTxPlanned(r.Context(), txPlan{Users: rowLocks{me.ID: lockKeyShare, userID: lockShare}, Boards: []string{boardID}}, func(tx pgx.Tx) error {
		isAdded, err := s.addMemberToCard(r.Context(), tx, boardID, cardID, userID, me.ID, nil, nil)
		if err != nil || !isAdded {
			return err
		}
		return notify(r, tx, event{BoardID: boardID, Type: eventCardDetail, CardID: cardID})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// addMemberToCard makes the user a member of the card and tells them (the entry is for them
// whether or not they watch the card; they start watching if their settings say so). It says
// whether the user was added, false when they were a member already. The caller holds the board
// locked and the user at least FOR SHARE, and has checked that the user is a member of the board.
// An empty actorID is a change nobody made (the automation of a team board). extraData is added to
// the entry's data (the automation's list and authors) and exceptUsers are not notified, the
// added user included.
func (s *Server) addMemberToCard(ctx context.Context, tx pgx.Tx, boardID, cardID, userID, actorID string, extraData map[string]any, exceptUsers []string) (isAdded bool, err error) {
	if err := refuseRetiredBot(ctx, tx, userID); err != nil {
		return false, err
	}
	err = requireRoom(ctx, tx, "members of a card", s.budgets.MembersPerCard, `SELECT count(*) FROM card_members WHERE card_id = $1 AND user_id <> $2`, cardID, userID)
	if err != nil {
		return false, err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO card_members (card_id, user_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, cardID, userID)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	if err := autoWatch(ctx, tx, settingWatchCardsAddedTo, userID, "card", cardID, boardID); err != nil {
		return false, err
	}
	data := map[string]any{"user_id": userID}
	maps.Copy(data, extraData)
	err = recordActivity(ctx, tx, activityEntry{
		BoardID: &boardID, CardID: &cardID, ActorID: actorID, Kind: activityCardMemberAdded,
		Data: data, Direct: []string{userID}, ExceptUsers: exceptUsers,
	})
	if err != nil {
		return false, err
	}
	return true, nil
}

func (s *Server) removeCardMember(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, userID, err := cardAndLinkedID(r, "userId")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindCard, cardID, roleEditor)
	if err != nil {
		return err
	}
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `DELETE FROM card_members WHERE card_id = $1 AND user_id = $2`, cardID, userID)
		if err != nil {
			return err
		}
		return notify(r, tx, event{BoardID: boardID, Type: eventCardDetail, CardID: cardID})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// cardAndLinkedID reads the card id and the id of the label or user to link from the path.
func cardAndLinkedID(r *http.Request, linkedName string) (cardID, linkedID string, err error) {
	if cardID, err = pathID(r, "id"); err != nil {
		return "", "", err
	}
	linkedID, err = pathID(r, linkedName)
	return cardID, linkedID, err
}
