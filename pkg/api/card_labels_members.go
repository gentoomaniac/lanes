package api

import (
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
		var labelOnBoard bool
		err := tx.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM labels WHERE id = $1 AND board_id = $2)`,
			labelID, boardID).Scan(&labelOnBoard)
		if err != nil {
			return err
		}
		if !labelOnBoard {
			return errNotFound
		}
		err = requireRoom(r.Context(), tx, "labels on a card", s.budgets.LabelsPerCard, `SELECT count(*) FROM card_labels WHERE card_id = $1 AND label_id <> $2`, cardID, labelID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(),
			`INSERT INTO card_labels (card_id, label_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, cardID, labelID)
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
		if err := refuseRetiredBot(r.Context(), tx, userID); err != nil {
			return err
		}
		err := requireRoom(r.Context(), tx, "members of a card", s.budgets.MembersPerCard, `SELECT count(*) FROM card_members WHERE card_id = $1 AND user_id <> $2`, cardID, userID)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(r.Context(),
			`INSERT INTO card_members (card_id, user_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, cardID, userID)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		if err := autoWatch(r.Context(), tx, settingWatchCardsAddedTo, userID, "card", cardID, boardID); err != nil {
			return err
		}
		err = recordActivity(r.Context(), tx, activityEntry{
			BoardID: &boardID, CardID: &cardID, ActorID: me.ID, Kind: activityCardMemberAdded,
			Data: map[string]any{"user_id": userID}, Direct: []string{userID},
		})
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
