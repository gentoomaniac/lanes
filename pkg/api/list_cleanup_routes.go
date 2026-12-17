package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5"
)

// The routes of the clean-up of a list; see "List automation", "Clean-up after N days" in
// docs/design.md. Every change is made by an editor under the board lock.

func (s *Server) registerListCleanupRoutes() {
	s.routeAuthed("GET /api/lists/{id}/cleanup", s.getListCleanup)
	s.routeAuthed("PUT /api/lists/{id}/cleanup", peopleOnly(s.putListCleanup))
	s.routeAuthed("DELETE /api/lists/{id}/cleanup", s.deleteListCleanup)
	s.routeAuthed("GET /api/lists/{id}/cleanup/preview", s.previewListCleanup)
}

// checkedCleanupDays is the days of a request, which must be in the range of the setting.
func checkedCleanupDays(days int) error {
	if days < minCleanupDays || days > maxCleanupDays {
		return badRequest(fmt.Sprintf("days must be between %d and %d", minCleanupDays, maxCleanupDays))
	}
	return nil
}

func (s *Server) getListCleanup(w http.ResponseWriter, r *http.Request, me *user) error {
	listID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	// The clean-up names a person, so readers of a public board do not get it.
	boardID, err := s.requireRoleFor(r.Context(), me, kindList, listID, roleViewer)
	if err != nil {
		return err
	}
	return s.answerListCleanup(w, r, me, boardID, listID)
}

// answerListCleanup writes the list's clean-up as the caller may see it.
func (s *Server) answerListCleanup(w http.ResponseWriter, r *http.Request, me *user, boardID, listID string) error {
	cleanup, err := readListCleanup(r.Context(), s.db, boardID, listID)
	if err != nil {
		return err
	}
	role, err := boardRoleOf(r.Context(), s.db, me.ID, boardID)
	if err != nil {
		return err
	}
	if cleanup != nil && role < roleEditor {
		cleanup.PausedReason = ""
	}
	writeJSON(w, http.StatusOK, listCleanupAnswer{Cleanup: cleanup})
	return nil
}

func (s *Server) putListCleanup(w http.ResponseWriter, r *http.Request, me *user) error {
	listID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindList, listID, roleEditor)
	if err != nil {
		return err
	}
	var body saveListCleanupRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if body.Days == nil {
		return badRequest("days is required")
	}
	if err := checkedCleanupDays(*body.Days); err != nil {
		return err
	}
	if body.Condition != "" && body.Condition != cleanupInList {
		return badRequest("condition must be " + cleanupInList)
	}
	if body.Action != "" && body.Action != cleanupArchive {
		return badRequest("action must be " + cleanupArchive)
	}
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		var isArchived bool
		err := tx.QueryRow(r.Context(), `SELECT archived FROM lists WHERE id = $1`, listID).Scan(&isArchived)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if isArchived {
			return badRequest("an archived list has no clean-up")
		}
		var createdBy string
		err = tx.QueryRow(r.Context(),
			`INSERT INTO list_cleanups (list_id, created_by, updated_by, condition, days, action) VALUES ($1, $2, $2, $3, $4, $5)
			 ON CONFLICT (list_id) DO UPDATE SET updated_by = $2, days = $4, needs_review = false, updated_at = now()
			 RETURNING created_by`,
			listID, me.ID, cleanupInList, *body.Days, cleanupArchive).Scan(&createdBy)
		if err != nil {
			return err
		}
		err = recordAutomationChange(r.Context(), tx, me.ID, automationChange{
			boardID: boardID, listID: listID, createdBy: createdBy, updatedBy: me.ID, days: *body.Days,
		})
		if err != nil {
			return err
		}
		return notify(r, tx, event{BoardID: boardID, Type: eventListUpdated, ListID: listID})
	})
	if err != nil {
		return err
	}
	return s.answerListCleanup(w, r, me, boardID, listID)
}

// deleteListCleanup is allowed to bots: taking a standing behaviour away adds none. A list
// without a clean-up is no error and tells nobody.
func (s *Server) deleteListCleanup(w http.ResponseWriter, r *http.Request, me *user) error {
	listID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindList, listID, roleEditor)
	if err != nil {
		return err
	}
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `DELETE FROM list_cleanups WHERE list_id = $1`, listID)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		if err := recordAutomationChange(r.Context(), tx, me.ID, automationChange{boardID: boardID, listID: listID, isRemoved: true}); err != nil {
			return err
		}
		return notify(r, tx, event{BoardID: boardID, Type: eventListUpdated, ListID: listID})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// previewListCleanup counts what a clean-up of the given days would archive now. It is a read of
// what is committed, with no lock: the number is advice, the sweep decides.
func (s *Server) previewListCleanup(w http.ResponseWriter, r *http.Request, me *user) error {
	listID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.requireRoleFor(r.Context(), me, kindList, listID, roleEditor); err != nil {
		return err
	}
	days, err := strconv.Atoi(r.URL.Query().Get("days"))
	if err != nil {
		return badRequest("days must be a number")
	}
	if err := checkedCleanupDays(days); err != nil {
		return err
	}
	var preview listCleanupPreview
	err = s.db.QueryRow(r.Context(),
		`SELECT count(*) FROM cards c JOIN lists l ON l.id = c.list_id
		 WHERE c.list_id = $1 AND NOT l.archived AND NOT c.archived AND NOT c.is_template
		   AND c.list_entered_at < now() - make_interval(hours => 24 * $2)`, listID, days).Scan(&preview.Count)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, preview)
	return nil
}
