package api

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// References: LT is a board by its slug, LT-42 a card by its number, see "Card numbers and board
// slugs" in docs/design.md. Slug and number routes are for members only: short slugs and running
// numbers would otherwise let anyone walk the world and instance boards.

var (
	slugRefPattern   = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9]{1,9})(?:-([0-9]{1,9}))?$`)
	numberRefPattern = regexp.MustCompile(`^#?([0-9]{1,9})$`)
)

// refTarget is what a reference leads to. Card is null for a board reference.
type refTarget struct {
	Slug       string   `json:"slug" doc:"The board's current slug, which may differ from the one asked for."`
	BoardID    string   `json:"board_id"`
	BoardTitle string   `json:"board_title"`
	Card       *refCard `json:"card"`
}

type refCard struct {
	ID       string `json:"id"`
	Number   int    `json:"number"`
	Ref      string `json:"ref" doc:"The reference with the board's current slug."`
	Title    string `json:"title"`
	ListID   string `json:"list_id"`
	Archived bool   `json:"archived"`
}

func (s *Server) registerRefRoutes() {
	s.routePublicRead("GET /api/refs/{ref}", s.resolveRef)
}

// resolveRef follows LT or LT-42 (old slugs of a renamed board too), or a bare number with
// board_id. Everyone without a role on the board, a logged-out visitor included, gets the same
// 404 as for a slug or number that does not exist, and from the same work: one query from slug
// through board and access to card, which has no row in either case.
//
// A bare number with board_id is read like the board route, which needs read access only (a
// reader of an instance or world board may use it): such a reader already sees every card of the
// board with its number, so the number tells nothing new. Slug forms need a role.
func (s *Server) resolveRef(w http.ResponseWriter, r *http.Request, me *user) error {
	if me == nil {
		return errNotFound
	}
	raw := r.PathValue("ref")
	var number *int
	var boardCondition string
	var boardArg any
	if match := numberRefPattern.FindStringSubmatch(raw); match != nil {
		boardID, err := parseID(r.URL.Query().Get("board_id"))
		if err != nil {
			return errNotFound
		}
		n, _ := strconv.Atoi(match[1])
		number, boardArg = &n, boardID
		boardCondition = `b.id = $1::uuid AND ` + boardRoleAtLeastSQL("b.id", "$2::uuid", roleReader)
	} else if match := slugRefPattern.FindStringSubmatch(raw); match != nil {
		if match[2] != "" {
			n, _ := strconv.Atoi(match[2])
			number = &n
		}
		boardArg = strings.ToUpper(match[1])
		boardCondition = `b.id = (SELECT board_id FROM board_slugs WHERE slug = $1) AND ` + boardRoleAtLeastSQL("b.id", "$2::uuid", roleViewer)
	} else {
		return errNotFound
	}

	var target refTarget
	var card refCard
	var cardID, cardTitle, cardListID *string
	var isArchived *bool
	err := s.db.QueryRow(r.Context(),
		`SELECT b.id, b.title, `+currentSlugSQL+`, c.id, c.title, c.list_id, c.archived
		 FROM boards b LEFT JOIN cards c ON c.board_id = b.id AND c.number = $3
		 WHERE `+boardCondition, boardArg, me.ID, number).
		Scan(&target.BoardID, &target.BoardTitle, &target.Slug, &cardID, &cardTitle, &cardListID, &isArchived)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	if number != nil {
		if cardID == nil {
			return errNotFound
		}
		card = refCard{ID: *cardID, Number: *number, Ref: target.Slug + "-" + strconv.Itoa(*number), Title: *cardTitle, ListID: *cardListID, Archived: *isArchived}
		target.Card = &card
	}
	writeJSON(w, http.StatusOK, target)
	return nil
}
