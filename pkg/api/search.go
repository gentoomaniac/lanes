package api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// maxSearchResults keeps the dropdown short; more specific words narrow it down.
const maxSearchResults = 50

// escapeLike makes user input match literally inside an ILIKE pattern.
func escapeLike(s string) string { return likeReplacer.Replace(s) }

var likeReplacer = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// searchResult is a card found by a search, with where it lives.
type searchResult struct {
	ID         string  `json:"id"`
	Title      string  `json:"title"`
	BoardID    string  `json:"board_id"`
	BoardTitle string  `json:"board_title"`
	ListID     string  `json:"list_id"`
	ListTitle  string  `json:"list_title"`
	Labels     []label `json:"labels"`
}

func (s *Server) registerSearchRoutes() {
	s.routeAuthed("GET /api/search", s.searchCards)
}

// searchCards finds non-archived cards by title or description on the boards the user is a
// member of, or only on the board named by ?board_id=. With include_public=true it also
// searches the instance and world boards the user only reads: by default they are not a
// browsable index (see Search in docs/design.md).
func (s *Server) searchCards(w http.ResponseWriter, r *http.Request, me *user) error {
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	includePublic := r.URL.Query().Get("include_public") == "true"
	var boardID *string
	if raw := r.URL.Query().Get("board_id"); raw != "" {
		parsed, err := parseID(raw)
		if err != nil {
			return badRequest("invalid board_id")
		}
		boardID = &parsed
	}
	results := []searchResult{}
	if query != "" {
		rows, err := s.db.Query(r.Context(),
			`SELECT c.id, c.title, b.id, b.title, l.id, l.title,
			        coalesce((SELECT json_agg(json_build_object('id', lb.id, 'name', lb.name, 'color', lb.color)
			                                  ORDER BY lb.color, lb.id)
			                  FROM card_labels cl JOIN labels lb ON lb.id = cl.label_id WHERE cl.card_id = c.id), '[]')
			 FROM boards b
			 JOIN cards c ON c.board_id = b.id
			 JOIN lists l ON l.id = c.list_id
			 WHERE board_access_level(b.id, $1::uuid) >= CASE WHEN $5 THEN `+strconv.Itoa(int(roleReader))+` ELSE `+strconv.Itoa(int(roleViewer))+` END AND NOT b.archived AND NOT l.archived AND NOT c.archived
			   AND (c.title ILIKE $2 OR c.description ILIKE $2)
			   AND ($4::uuid IS NULL OR b.id = $4::uuid)
			 ORDER BY c.is_template, c.title ILIKE $2 DESC, c.updated_at DESC
			 LIMIT $3`, me.ID, "%"+escapeLike(query)+"%", maxSearchResults, boardID, includePublic)
		if err != nil {
			return err
		}
		if results, err = pgx.CollectRows(rows, pgx.RowToStructByPos[searchResult]); err != nil {
			return err
		}
	}
	writeJSON(w, http.StatusOK, results)
	return nil
}
