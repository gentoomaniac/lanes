package api

import (
	"net/http"
	"regexp"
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
	Number     int     `json:"number"`
	Ref        string  `json:"ref"`
	Title      string  `json:"title"`
	BoardID    string  `json:"board_id"`
	BoardTitle string  `json:"board_title"`
	ListID     string  `json:"list_id"`
	ListTitle  string  `json:"list_title"`
	Labels     []label `json:"labels"`
	Marker     *string `json:"marker"`
}

func (s *Server) registerSearchRoutes() {
	s.routeAuthed("GET /api/search", s.searchCards)
}

// searchCards finds non-archived cards by title or description on the boards the user is a
// member of, or only on the board named by ?board_id=. With include_public=true it also
// searches the instance and world boards the user only reads: by default they are not a
// browsable index (see Search in docs/design.md). A query that is a reference, LT-42 (an old
// slug works too) or #LT-42, also finds that card on the boards the user is a member of, and the
// whole search then is limited to those boards (include_public adds nothing), so that a query with
// a slug in it cannot be used to look into boards by their slugs; a bare
// number, 42, finds the card of that number on the board named by board_id, which the user may
// only read.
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
	slug, number := searchedRef(query)
	results := []searchResult{}
	if query != "" {
		rows, err := s.db.Query(r.Context(),
			`WITH hits AS (
			   SELECT c.id
			   FROM accessible_boards($1::uuid, CASE WHEN $5 AND $6::text IS NULL THEN `+strconv.Itoa(int(roleReader))+` ELSE `+strconv.Itoa(int(roleViewer))+` END) a
			   JOIN cards c ON c.board_id = a.board_id
			   WHERE ($4::uuid IS NULL OR a.board_id = $4::uuid) AND (c.title ILIKE $2 OR c.description ILIKE $2)
			   UNION
			   SELECT c.id
			   FROM boards b
			   JOIN cards c ON c.board_id = b.id
			   WHERE $7::int IS NOT NULL AND c.number = $7 AND ($4::uuid IS NULL OR b.id = $4::uuid) AND CASE WHEN $6::text IS NULL
			         THEN $4::uuid IS NOT NULL AND `+boardRoleAtLeastSQL("b.id", "$1::uuid", roleReader)+`
			         ELSE `+boardRoleAtLeastSQL("b.id", "$1::uuid", roleViewer)+`
			              AND EXISTS (SELECT 1 FROM board_slugs s WHERE s.board_id = b.id AND s.slug = $6) END
			   UNION
			   SELECT c.id
			   FROM card_number_aliases al
			   JOIN cards c ON c.id = al.card_id
			   WHERE $7::int IS NOT NULL AND al.number = $7 AND ($4::uuid IS NULL OR al.board_id = $4::uuid) AND CASE WHEN $6::text IS NULL
			         THEN $4::uuid IS NOT NULL AND `+boardRoleAtLeastSQL("c.board_id", "$1::uuid", roleReader)+`
			         ELSE `+boardRoleAtLeastSQL("c.board_id", "$1::uuid", roleViewer)+`
			              AND EXISTS (SELECT 1 FROM board_slugs s WHERE s.board_id = al.board_id AND s.slug = $6) END)
			 SELECT c.id, c.number, `+cardRefSQL("c")+`, c.title, b.id, b.title, l.id, l.title,
			        coalesce((SELECT json_agg(json_build_object('id', lb.id, 'name', lb.name, 'color', lb.color)
			                                  ORDER BY lb.color, lb.id)
			                  FROM card_labels cl JOIN labels lb ON lb.id = cl.label_id WHERE cl.card_id = c.id), '[]'),
			        c.marker
			 FROM hits
			 JOIN cards c ON c.id = hits.id
			 JOIN boards b ON b.id = c.board_id
			 JOIN lists l ON l.id = c.list_id
			 WHERE NOT b.archived AND NOT l.archived AND NOT c.archived
			 ORDER BY c.is_template, c.title ILIKE $2 DESC, c.updated_at DESC
			 LIMIT $3`, me.ID, "%"+escapeLike(query)+"%", maxSearchResults, boardID, includePublic, slug, number)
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

var searchedRefPattern = regexp.MustCompile(`^#?(?:([A-Za-z][A-Za-z0-9]{1,9})-)?([0-9]{1,9})$`)

// searchedRef reads a query that is a reference: the upper-case slug (nil for a bare number) and
// the number. Both are nil for any other query.
func searchedRef(query string) (slug *string, number *int) {
	match := searchedRefPattern.FindStringSubmatch(query)
	if match == nil {
		return nil, nil
	}
	n, _ := strconv.Atoi(match[2])
	if match[1] != "" {
		upper := strings.ToUpper(match[1])
		slug = &upper
	}
	return slug, &n
}
