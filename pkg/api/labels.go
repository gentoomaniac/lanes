package api

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5"
)

func (s *Server) createLabel(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.requireBoardRole(r.Context(), me, boardID, roleEditor); err != nil {
		return err
	}
	var body label
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if body.Color == "" {
		return badRequest("color is required")
	}
	if err := checkColor("color", body.Color); err != nil {
		return err
	}
	if err := checkTitle("name", body.Name); err != nil {
		return err
	}
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		err := requireRoom(r.Context(), tx, "labels", s.budgets.LabelsPerBoard, `SELECT count(*) FROM labels WHERE board_id = $1`, boardID)
		if err != nil {
			return err
		}
		err = tx.QueryRow(r.Context(), `INSERT INTO labels (board_id, name, color) VALUES ($1, $2, $3) RETURNING id`,
			boardID, body.Name, body.Color).Scan(&body.ID)
		if err != nil {
			return err
		}
		err = recordActivity(r.Context(), tx, activityEntry{
			BoardID: &boardID, ActorID: me.ID, Kind: activityLabelCreated,
			Data: map[string]any{"label_id": body.ID, "name": body.Name, "color": body.Color},
		})
		if err != nil {
			return err
		}
		return notify(r, tx, event{BoardID: boardID, Type: eventBoardUpdated})
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, body)
	return nil
}

type patchLabelRequest struct {
	Name  *string `json:"name"`
	Color *string `json:"color"`
}

func (s *Server) patchLabel(w http.ResponseWriter, r *http.Request, me *user) error {
	labelID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindLabel, labelID, roleEditor)
	if err != nil {
		return err
	}
	var body patchLabelRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if body.Color != nil && *body.Color == "" {
		return badRequest("color must not be empty")
	}
	if err := checkOptionalColor("color", body.Color); err != nil {
		return err
	}
	if err := checkOptionalTitle("name", body.Name); err != nil {
		return err
	}
	var updated label
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		var before label
		err := tx.QueryRow(r.Context(), `SELECT name, color FROM labels WHERE id = $1`, labelID).Scan(&before.Name, &before.Color)
		if err != nil {
			return err
		}
		err = tx.QueryRow(r.Context(),
			`UPDATE labels SET name = coalesce($2, name), color = coalesce($3, color) WHERE id = $1
			 RETURNING id, name, color`, labelID, body.Name, body.Color).Scan(&updated.ID, &updated.Name, &updated.Color)
		if err != nil {
			return err
		}
		if err := recordLabelChange(r.Context(), tx, boardID, me.ID, before, updated); err != nil {
			return err
		}
		return notify(r, tx, event{BoardID: boardID, Type: eventBoardUpdated})
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, updated)
	return nil
}

func (s *Server) deleteLabel(w http.ResponseWriter, r *http.Request, me *user) error {
	labelID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindLabel, labelID, roleEditor)
	if err != nil {
		return err
	}
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		var cards int
		err := tx.QueryRow(r.Context(), `SELECT count(*) FROM card_labels WHERE label_id = $1`, labelID).Scan(&cards)
		if err != nil {
			return err
		}
		var deleted label
		err = tx.QueryRow(r.Context(), `DELETE FROM labels WHERE id = $1 RETURNING name, color`, labelID).Scan(&deleted.Name, &deleted.Color)
		if err != nil {
			return err
		}
		err = recordActivity(r.Context(), tx, activityEntry{
			BoardID: &boardID, ActorID: me.ID, Kind: activityLabelDeleted,
			Data: map[string]any{"label_id": labelID, "name": deleted.Name, "color": deleted.Color, "cards": cards},
		})
		if err != nil {
			return err
		}
		return notify(r, tx, event{BoardID: boardID, Type: eventBoardUpdated})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// recordLabelChange writes a row with the name and the color that changed, as they were and are, and
// the name the label has now, which is how the row names a label that is deleted later. A patch
// that changes nothing writes none.
func recordLabelChange(ctx context.Context, tx pgx.Tx, boardID, actorID string, before, after label) error {
	from, to := map[string]any{}, map[string]any{}
	if before.Name != after.Name {
		from["name"], to["name"] = before.Name, after.Name
	}
	if before.Color != after.Color {
		from["color"], to["color"] = before.Color, after.Color
	}
	if len(to) == 0 {
		return nil
	}
	return recordActivity(ctx, tx, activityEntry{
		BoardID: &boardID, ActorID: actorID, Kind: activityLabelChanged,
		Data: map[string]any{"label_id": after.ID, "name": after.Name, "from": from, "to": to},
	})
}
