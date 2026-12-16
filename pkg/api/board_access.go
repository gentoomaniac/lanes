package api

import (
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
)

// maxBoardAccessIDs bounds one check; a device saves far fewer boards than that.
const maxBoardAccessIDs = 200

type boardAccessResponse struct {
	Boards []string `json:"boards" doc:"The asked-for boards the user can still open, archived ones and boards they only read included."`
}

func (s *Server) registerBoardAccessRoutes() {
	s.routeAuthed("GET /api/me/board-access", s.getBoardAccess)
}

// getBoardAccess tells which of the boards the app saved for offline reading the user can still
// open, so that it can delete the copies of the others (see "Offline reading" in docs/design.md).
// Ids that are malformed, unknown or not readable are simply left out: the answer must not tell
// a board that is gone from one the user never saw.
func (s *Server) getBoardAccess(w http.ResponseWriter, r *http.Request, me *user) error {
	var candidates []string
	for _, id := range strings.Split(r.URL.Query().Get("boards"), ",") {
		if parsed, err := parseID(id); err == nil {
			candidates = append(candidates, parsed)
		}
	}
	if len(candidates) > maxBoardAccessIDs {
		return newError(http.StatusBadRequest, "too many boards")
	}
	readable := []string{}
	if len(candidates) > 0 {
		rows, err := s.db.Query(r.Context(),
			`SELECT b.id::text FROM boards b WHERE b.id = ANY($1::uuid[]) AND `+boardRoleAtLeastSQL("b.id", "$2::uuid", roleReader),
			candidates, me.ID)
		if err != nil {
			return err
		}
		if readable, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return err
		}
	}
	writeJSON(w, http.StatusOK, boardAccessResponse{Boards: readable})
	return nil
}
