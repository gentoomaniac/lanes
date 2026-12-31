package api

import (
	"context"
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

// cardTokenRef is what a reader may know of a card that a #card:<id> token in a chat message,
// description or comment names: the reference LT-42 and the title, never more.
type cardTokenRef struct {
	Number  int    `json:"number"`
	Ref     string `json:"ref"`
	Title   string `json:"title"`
	BoardID string `json:"board_id"`
}

// readableCardRefs returns the cards among cardIDs that the viewer (nil: logged out) may read,
// by id. A card that does not exist and one the viewer may not read are both missing, so the
// token of a hidden card shows as "#hidden card" and says nothing about the card.
func readableCardRefs(ctx context.Context, db querier, viewerID *string, cardIDs []string) (map[string]cardTokenRef, error) {
	readable := map[string]cardTokenRef{}
	if len(cardIDs) == 0 {
		return readable, nil
	}
	rows, err := db.Query(ctx,
		`SELECT c.id, c.number, `+cardRefSQL("c")+`, c.title, c.board_id
		 FROM cards c JOIN boards b ON b.id = c.board_id
		 WHERE c.id = ANY($2::uuid[]) AND `+boardRoleAtLeastSQL("b.id", "$1::uuid", roleReader), viewerID, cardIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var ref cardTokenRef
		if err := rows.Scan(&id, &ref.Number, &ref.Ref, &ref.Title, &ref.BoardID); err != nil {
			return nil, err
		}
		readable[id] = ref
	}
	return readable, rows.Err()
}

// viewerOrNil is the id of the reader as readableCardRefs takes it: nil when logged out.
func viewerOrNil(readerID string) *string {
	if readerID == "" {
		return nil
	}
	return &readerID
}

// cardTokenRefsOf resolves the #card:<id> tokens of the texts for the viewer: the cards they may
// read by id, null for the others, as the refs of chat messages do.
func cardTokenRefsOf(ctx context.Context, db querier, viewerID *string, texts ...string) ([]map[string]*cardTokenRef, error) {
	var cardIDs []string
	for _, text := range texts {
		cardIDs = append(cardIDs, refIDs(cardRefPattern, text)...)
	}
	readable, err := readableCardRefs(ctx, db, viewerID, cardIDs)
	if err != nil {
		return nil, err
	}
	refsOfText := make([]map[string]*cardTokenRef, len(texts))
	for i, text := range texts {
		refsOfText[i] = map[string]*cardTokenRef{}
		for _, id := range refIDs(cardRefPattern, text) {
			if ref, isReadable := readable[id]; isReadable {
				refsOfText[i][id] = &ref
			} else {
				refsOfText[i][id] = nil
			}
		}
	}
	return refsOfText, nil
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
	var namedBoard string // the board the reference names, an SQL expression of $1
	var namedRole boardRole
	var boardArg any
	if match := numberRefPattern.FindStringSubmatch(raw); match != nil {
		boardID, err := parseID(r.URL.Query().Get("board_id"))
		if err != nil {
			return errNotFound
		}
		n, _ := strconv.Atoi(match[1])
		number, boardArg = &n, boardID
		namedBoard, namedRole = `$1::uuid`, roleReader
	} else if match := slugRefPattern.FindStringSubmatch(raw); match != nil {
		if match[2] != "" {
			n, _ := strconv.Atoi(match[2])
			number = &n
		}
		boardArg = strings.ToUpper(match[1])
		namedBoard, namedRole = `(SELECT board_id FROM board_slugs WHERE slug = $1)`, roleViewer
	} else {
		return errNotFound
	}

	var target refTarget
	if number == nil {
		err := s.db.QueryRow(r.Context(),
			`SELECT b.id, b.title, `+currentSlugSQL+` FROM boards b WHERE b.id = `+namedBoard+` AND `+boardRoleAtLeastSQL("b.id", "$2::uuid", namedRole), boardArg, me.ID).
			Scan(&target.BoardID, &target.BoardTitle, &target.Slug)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, target)
		return nil
	}

	// The number is a live one of the board or the old one of a card that moved away from it
	// (card_number_aliases). The role is asked on the board the card is on now, the answer names
	// that board, and the board the number was on needs no role: the old reference works for
	// whoever may read the card where it is. An unknown number, a card the caller may not read
	// and an alias of such a card all have no row.
	var card refCard
	err := s.db.QueryRow(r.Context(),
		`WITH found AS (
		   SELECT c.id FROM cards c WHERE c.board_id = `+namedBoard+` AND c.number = $3
		   UNION ALL
		   SELECT al.card_id FROM card_number_aliases al WHERE al.board_id = `+namedBoard+` AND al.number = $3)
		 SELECT b.id, b.title, `+currentSlugSQL+`, c.id, c.number, c.title, c.list_id, c.archived
		 FROM found JOIN cards c ON c.id = found.id JOIN boards b ON b.id = c.board_id
		 WHERE `+boardRoleAtLeastSQL("b.id", "$2::uuid", namedRole), boardArg, me.ID, number).
		Scan(&target.BoardID, &target.BoardTitle, &target.Slug, &card.ID, &card.Number, &card.Title, &card.ListID, &card.Archived)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	card.Ref = target.Slug + "-" + strconv.Itoa(card.Number)
	target.Card = &card
	writeJSON(w, http.StatusOK, target)
	return nil
}
