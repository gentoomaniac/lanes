package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
)

type checklist struct {
	ID       string          `json:"id"`
	Title    string          `json:"title"`
	Position float64         `json:"position"`
	Items    []checklistItem `json:"items"`
}

type checklistItem struct {
	ID       string  `json:"id"`
	Text     string  `json:"text"`
	Done     bool    `json:"done"`
	Position float64 `json:"position"`
}

func (s *Server) registerChecklistRoutes() {
	s.routeAuthed("POST /api/cards/{id}/checklists", s.createChecklist)
	s.routeAuthed("PATCH /api/checklists/{id}", s.patchChecklist)
	s.routeAuthed("DELETE /api/checklists/{id}", s.deleteChecklist)
	s.routeAuthed("POST /api/checklists/{id}/items", s.createChecklistItem)
	s.routeAuthed("PATCH /api/checklist-items/{id}", s.patchChecklistItem)
	s.routeAuthed("DELETE /api/checklist-items/{id}", s.deleteChecklistItem)
}

// cardChecklists loads the checklists of a card with their items, both ordered by position.
func cardChecklists(ctx context.Context, db querier, cardID string) ([]checklist, error) {
	rows, err := db.Query(ctx,
		`SELECT id, title, position FROM checklists WHERE card_id = $1 ORDER BY position`, cardID)
	if err != nil {
		return nil, err
	}
	checklists, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (checklist, error) {
		c := checklist{Items: []checklistItem{}}
		err := row.Scan(&c.ID, &c.Title, &c.Position)
		return c, err
	})
	if err != nil {
		return nil, err
	}
	if checklists == nil {
		checklists = []checklist{}
	}

	rows, err = db.Query(ctx,
		`SELECT ci.checklist_id, ci.id, ci.text, ci.done, ci.position
		 FROM checklist_items ci JOIN checklists cl ON cl.id = ci.checklist_id
		 WHERE cl.card_id = $1 ORDER BY ci.position`, cardID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byID := make(map[string]*checklist, len(checklists))
	for i := range checklists {
		byID[checklists[i].ID] = &checklists[i]
	}
	for rows.Next() {
		var checklistID string
		var item checklistItem
		if err := rows.Scan(&checklistID, &item.ID, &item.Text, &item.Done, &item.Position); err != nil {
			return nil, err
		}
		byID[checklistID].Items = append(byID[checklistID].Items, item)
	}
	return checklists, rows.Err()
}

type createChecklistRequest struct {
	Title string `json:"title"`
}

func (s *Server) createChecklist(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, _, err := s.requireCardRoleFor(r.Context(), me, kindCard, cardID, roleEditor)
	if err != nil {
		return err
	}
	var body createChecklistRequest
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
	created := checklist{Title: title, Items: []checklistItem{}}
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		err := requireRoom(r.Context(), tx, "checklists", s.budgets.ChecklistsPerCard, `SELECT count(*) FROM checklists WHERE card_id = $1`, cardID)
		if err != nil {
			return err
		}
		if created.Position, err = nextPosition(r.Context(), tx, "checklists", "card_id", cardID); err != nil {
			return err
		}
		err = tx.QueryRow(r.Context(), `INSERT INTO checklists (card_id, title, position) VALUES ($1, $2, $3) RETURNING id`,
			cardID, title, created.Position).Scan(&created.ID)
		if err != nil {
			return err
		}
		return notify(r, tx, event{BoardID: boardID, Type: eventCardDetail, CardID: cardID})
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, created)
	return nil
}

type patchChecklistRequest struct {
	Title string `json:"title"`
}

func (s *Server) patchChecklist(w http.ResponseWriter, r *http.Request, me *user) error {
	checklistID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, _, err := s.requireCardRoleFor(r.Context(), me, kindChecklist, checklistID, roleEditor)
	if err != nil {
		return err
	}
	var body patchChecklistRequest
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
	var saved checklist
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		var cardID string
		err := tx.QueryRow(r.Context(), `UPDATE checklists SET title = $2 WHERE id = $1 RETURNING card_id`,
			checklistID, title).Scan(&cardID)
		if err != nil {
			return err
		}
		if err := notify(r, tx, event{BoardID: boardID, Type: eventCardDetail}); err != nil {
			return err
		}
		checklists, err := cardChecklists(r.Context(), tx, cardID)
		if err != nil {
			return err
		}
		for _, c := range checklists {
			if c.ID == checklistID {
				saved = c
				return nil
			}
		}
		return errNotFound
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, saved)
	return nil
}

func (s *Server) deleteChecklist(w http.ResponseWriter, r *http.Request, me *user) error {
	checklistID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, _, err := s.requireCardRoleFor(r.Context(), me, kindChecklist, checklistID, roleEditor)
	if err != nil {
		return err
	}
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `DELETE FROM checklists WHERE id = $1`, checklistID)
		if err != nil {
			return err
		}
		return notify(r, tx, event{BoardID: boardID, Type: eventCardDetail})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type createChecklistItemRequest struct {
	Text string `json:"text"`
	Done bool   `json:"done"`
}

func (s *Server) createChecklistItem(w http.ResponseWriter, r *http.Request, me *user) error {
	checklistID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, _, err := s.requireCardRoleFor(r.Context(), me, kindChecklist, checklistID, roleEditor)
	if err != nil {
		return err
	}
	var body createChecklistItemRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	text := strings.TrimSpace(body.Text)
	if text == "" {
		return badRequest("text is required")
	}
	if err := checkTitle("text", text); err != nil {
		return err
	}
	created := checklistItem{Text: text, Done: body.Done}
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		err := requireRoom(r.Context(), tx, "checklist items", s.budgets.ChecklistItemsPerCard, `SELECT count(*) FROM checklist_items ci JOIN checklists cl ON cl.id = ci.checklist_id
			 WHERE cl.card_id = (SELECT card_id FROM checklists WHERE id = $1)`, checklistID)
		if err != nil {
			return err
		}
		if created.Position, err = nextPosition(r.Context(), tx, "checklist_items", "checklist_id", checklistID); err != nil {
			return err
		}
		err = tx.QueryRow(r.Context(),
			`INSERT INTO checklist_items (checklist_id, text, done, position) VALUES ($1, $2, $3, $4) RETURNING id`,
			checklistID, text, body.Done, created.Position).Scan(&created.ID)
		if err != nil {
			return err
		}
		return notify(r, tx, event{BoardID: boardID, Type: eventCardDetail})
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, created)
	return nil
}

type patchChecklistItemRequest struct {
	Text *string `json:"text"`
	Done *bool   `json:"done"`
}

func (s *Server) patchChecklistItem(w http.ResponseWriter, r *http.Request, me *user) error {
	itemID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, _, err := s.requireCardRoleFor(r.Context(), me, kindItem, itemID, roleEditor)
	if err != nil {
		return err
	}
	var body patchChecklistItemRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if body.Text != nil && strings.TrimSpace(*body.Text) == "" {
		return badRequest("text must not be empty")
	}
	if err := checkOptionalTitle("text", body.Text); err != nil {
		return err
	}
	var updated checklistItem
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		var cardID string
		var wasDone bool
		err := tx.QueryRow(r.Context(),
			`SELECT cl.card_id, ci.done FROM checklist_items ci JOIN checklists cl ON cl.id = ci.checklist_id
			 WHERE ci.id = $1 FOR UPDATE OF ci`, itemID).Scan(&cardID, &wasDone)
		if err != nil {
			return err
		}
		err = tx.QueryRow(r.Context(),
			`UPDATE checklist_items SET text = coalesce($2, text), done = coalesce($3, done) WHERE id = $1
			 RETURNING id, text, done, position`, itemID, body.Text, body.Done).
			Scan(&updated.ID, &updated.Text, &updated.Done, &updated.Position)
		if err != nil {
			return err
		}
		if !wasDone && updated.Done {
			err = recordActivity(r.Context(), tx, activityEntry{
				BoardID: &boardID, CardID: &cardID, ActorID: me.ID, Kind: activityChecklistItemDone,
				Data: map[string]any{"text": updated.Text},
			})
			if err != nil {
				return err
			}
		}
		return notify(r, tx, event{BoardID: boardID, Type: eventCardDetail})
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, updated)
	return nil
}

func (s *Server) deleteChecklistItem(w http.ResponseWriter, r *http.Request, me *user) error {
	itemID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, _, err := s.requireCardRoleFor(r.Context(), me, kindItem, itemID, roleEditor)
	if err != nil {
		return err
	}
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `DELETE FROM checklist_items WHERE id = $1`, itemID)
		if err != nil {
			return err
		}
		return notify(r, tx, event{BoardID: boardID, Type: eventCardDetail})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
