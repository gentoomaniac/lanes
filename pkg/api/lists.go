package api

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
)

// moveResult is the response of the move endpoints. ListID is only set for cards.
type moveResult struct {
	ID         string  `json:"id"`
	ListID     string  `json:"list_id,omitempty"`
	Position   float64 `json:"position"`
	Renumbered bool    `json:"renumbered"`
	// AutomationRan says that the list the card was moved into has an automation that ran: the card
	// may have been moved on or changed, and ListID is where it is now.
	AutomationRan bool `json:"automation_ran,omitempty"`
}

func (s *Server) registerListRoutes() {
	s.routeAuthed("POST /api/boards/{id}/lists", s.createList)
	s.routeAuthed("PATCH /api/lists/{id}", s.patchList)
	s.routeAuthed("DELETE /api/lists/{id}", s.deleteList)
	s.routeAuthed("POST /api/lists/{id}/move", s.moveList)
	s.routeAuthed("POST /api/lists/{id}/cards", s.createCard)
}

type createListRequest struct {
	Title string `json:"title"`
}

func (s *Server) createList(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.requireBoardRole(r.Context(), me, boardID, roleEditor); err != nil {
		return err
	}
	var body createListRequest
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
	var created list
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		err := requireRoom(r.Context(), tx, "lists", s.budgets.ListsPerBoard, `SELECT count(*) FROM lists WHERE board_id = $1`, boardID)
		if err != nil {
			return err
		}
		position, err := nextPosition(r.Context(), tx, "lists", "board_id", boardID)
		if err != nil {
			return err
		}
		err = tx.QueryRow(r.Context(),
			`INSERT INTO lists (board_id, title, position) VALUES ($1, $2, $3) RETURNING id, title, position, archived, is_done`,
			boardID, title, position).Scan(&created.ID, &created.Title, &created.Position, &created.Archived, &created.IsDone)
		if err != nil {
			return err
		}
		err = recordActivity(r.Context(), tx, activityEntry{
			BoardID: &boardID, ActorID: me.ID, Kind: activityListCreated,
			Data: map[string]any{"list_id": created.ID, "title": title},
		})
		if err != nil {
			return err
		}
		return notify(r, tx, event{BoardID: boardID, Type: eventListCreated, ListID: created.ID})
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, created)
	return nil
}

type patchListRequest struct {
	Title    *string `json:"title"`
	Archived *bool   `json:"archived"`
	IsDone   *bool   `json:"is_done"`
}

func (s *Server) patchList(w http.ResponseWriter, r *http.Request, me *user) error {
	listID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindList, listID, roleEditor)
	if err != nil {
		return err
	}
	var body patchListRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if body.Title != nil && strings.TrimSpace(*body.Title) == "" {
		return badRequest("title must not be empty")
	}
	if err := checkOptionalTitle("title", body.Title); err != nil {
		return err
	}
	var updated list
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		if body.Archived != nil && !*body.Archived {
			// Unarchiving shows the list's cards again, on top of those shown now.
			var openAfter int
			err := tx.QueryRow(r.Context(),
				`SELECT count(*) FROM cards c JOIN lists l ON l.id = c.list_id
				  WHERE c.board_id = $1 AND NOT c.archived AND (NOT l.archived OR l.id = $2)`,
				boardID, listID).Scan(&openAfter)
			if err != nil {
				return err
			}
			if openAfter > s.budgets.OpenCardsPerBoard {
				return badRequest(fmt.Sprintf("the board would show more than %d open cards", s.budgets.OpenCardsPerBoard))
			}
		}
		err := tx.QueryRow(r.Context(),
			`UPDATE lists SET title = coalesce($2, title), archived = coalesce($3, archived), is_done = coalesce($4, is_done) WHERE id = $1
			 RETURNING id, title, position, archived, is_done`, listID, body.Title, body.Archived, body.IsDone).
			Scan(&updated.ID, &updated.Title, &updated.Position, &updated.Archived, &updated.IsDone)
		if err != nil {
			return err
		}
		withAutomation := []list{updated}
		if err := attachListAutomations(r.Context(), tx, withAutomation); err != nil {
			return err
		}
		if err := attachListCleanups(r.Context(), tx, withAutomation); err != nil {
			return err
		}
		updated = withAutomation[0]
		return notify(r, tx, event{BoardID: boardID, Type: eventListUpdated, ListID: listID})
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, updated)
	return nil
}

// deleteList deletes for good, with the list's cards; like cards, lists have to be archived
// first so that a stray click cannot destroy work.
func (s *Server) deleteList(w http.ResponseWriter, r *http.Request, me *user) error {
	listID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindList, listID, roleEditor)
	if err != nil {
		return err
	}
	var keys []string
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		keys, err = deleteAttachmentRows(r.Context(), tx, `card_id IN (SELECT id FROM cards WHERE list_id = $1)`, listID)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(r.Context(), `DELETE FROM lists WHERE id = $1 AND archived`, listID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return newError(http.StatusConflict, "only archived lists can be deleted")
		}
		return notify(r, tx, event{BoardID: boardID, Type: eventListDeleted, ListID: listID})
	})
	if err != nil {
		return err
	}
	s.removeFiles(r.Context(), keys)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type moveListRequest struct {
	Index int `json:"index"`
}

func (s *Server) moveList(w http.ResponseWriter, r *http.Request, me *user) error {
	listID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindList, listID, roleEditor)
	if err != nil {
		return err
	}
	var body moveListRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}

	result := moveResult{ID: listID}
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		var err error
		result.Position, result.Renumbered, err = moveTo(r.Context(), tx, "lists", "board_id", boardID, listID, body.Index)
		if err != nil {
			return err
		}
		return notify(r, tx, event{BoardID: boardID, Type: eventListMoved, ListID: listID})
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, result)
	return nil
}
