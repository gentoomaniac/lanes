package api

import (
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
}

// archivedContent is what getArchived returns: the archived lists and cards of a board.
type archivedContent struct {
	Lists []list        `json:"lists"`
	Cards []cardSummary `json:"cards"`
}

func (s *Server) registerListRoutes() {
	s.routeAuthed("POST /api/boards/{id}/lists", s.createList)
	s.routeAuthed("PATCH /api/lists/{id}", s.patchList)
	s.routeAuthed("DELETE /api/lists/{id}", s.deleteList)
	s.routeAuthed("POST /api/lists/{id}/move", s.moveList)
	s.routeAuthed("POST /api/lists/{id}/cards", s.createCard)
	s.routePublicRead("GET /api/boards/{id}/archived", s.getArchived)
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
	var created list
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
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
		return recordActivity(r.Context(), tx, activityEntry{
			BoardID: &boardID, ActorID: me.ID, Kind: "list_created",
			Data: map[string]any{"list_id": created.ID, "title": title},
		})
	})
	if err != nil {
		return err
	}
	s.notify(r, event{BoardID: boardID, Type: "list.created", ListID: created.ID})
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
	var updated list
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		return tx.QueryRow(r.Context(),
			`UPDATE lists SET title = coalesce($2, title), archived = coalesce($3, archived), is_done = coalesce($4, is_done) WHERE id = $1
			 RETURNING id, title, position, archived, is_done`, listID, body.Title, body.Archived, body.IsDone).
			Scan(&updated.ID, &updated.Title, &updated.Position, &updated.Archived, &updated.IsDone)
	})
	if err != nil {
		return err
	}
	s.notify(r, event{BoardID: boardID, Type: "list.updated", ListID: listID})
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
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		if err := lockBoard(r.Context(), tx, boardID); err != nil {
			return err
		}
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
		return nil
	})
	if err != nil {
		return err
	}
	s.removeFiles(r.Context(), keys)
	s.notify(r, event{BoardID: boardID, Type: "list.deleted", ListID: listID})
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
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		if err := lockBoard(r.Context(), tx, boardID); err != nil {
			return err
		}
		var err error
		result.Position, result.Renumbered, err = moveTo(r.Context(), tx, "lists", "board_id", boardID, listID, body.Index)
		return err
	})
	if err != nil {
		return err
	}
	s.notify(r, event{BoardID: boardID, Type: "list.moved", ListID: listID})
	writeJSON(w, http.StatusOK, result)
	return nil
}

// getArchived returns the archived lists and cards of a board, for the "restore" view.
func (s *Server) getArchived(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.requireBoardRole(r.Context(), me, boardID, roleReader); err != nil {
		return err
	}
	lists, err := s.boardLists(r.Context(), boardID, true)
	if err != nil {
		return err
	}
	cards, err := s.queryCards(r.Context(), `c.board_id = $1 AND (c.archived OR l.archived)`, boardID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, archivedContent{Lists: lists, Cards: cards})
	return nil
}
