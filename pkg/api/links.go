package api

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"
)

// cardIsDone is the SQL condition for "this card is done" (see "Card links" in
// docs/design.md), for the card alias and the alias of its list.
func cardIsDone(card, list string) string {
	return "(" + card + ".archived OR " + card + ".due_complete OR " + list + ".is_done)"
}

// cardLink is a link as seen from one of its cards: Name is the type's name for that end.
type cardLink struct {
	ID           string     `json:"id"`
	LinkTypeID   string     `json:"link_type_id"`
	Name         string     `json:"name"`
	Direction    string     `json:"direction" enum:"outward,inward"`
	BlocksTarget bool       `json:"blocks_target"`
	Other        linkedCard `json:"other"`
}

// linkedCard is the card at the other end. A reader without access to it only learns that it
// exists: Hidden is true and everything else, including Done, stays empty.
type linkedCard struct {
	Hidden     bool   `json:"hidden"`
	ID         string `json:"id,omitempty"`
	Ref        string `json:"ref,omitempty" doc:"The card's reference like LT-42; only for a card the reader may read."`
	Title      string `json:"title,omitempty"`
	BoardID    string `json:"board_id,omitempty"`
	BoardTitle string `json:"board_title,omitempty"`
	ListID     string `json:"list_id,omitempty"`
	ListTitle  string `json:"list_title,omitempty"`
	Done       *bool  `json:"done,omitempty"`
	Marker     string `json:"marker,omitempty"`
}

func (s *Server) registerLinkRoutes() {
	s.routePublicRead("GET /api/cards/{id}/links", s.listCardLinks)
	s.routeAuthed("POST /api/cards/{id}/links", s.createCardLink)
	s.routeAuthed("DELETE /api/card-links/{id}", s.deleteCardLink)
}

// cardLinks returns the links of the card as viewerID may see them (nil: logged out), or only
// the link onlyLinkID when given.
func cardLinks(ctx context.Context, db querier, viewerID *string, cardID string, onlyLinkID *string) ([]cardLink, error) {
	rows, err := db.Query(ctx,
		`SELECT k.id, t.id, CASE WHEN k.from_card_id = $2 THEN t.outward_name ELSE t.inward_name END,
		        CASE WHEN k.from_card_id = $2 THEN 'outward' ELSE 'inward' END, t.blocks_target,
		        oc.id, `+cardRefSQL("oc")+`, oc.title, b.id, b.title, l.id, l.title, `+cardIsDone("oc", "l")+`, coalesce(oc.marker, ''),
		        `+boardRoleAtLeastSQL("b.id", "$1::uuid", roleReader)+`
		 FROM card_links k
		 JOIN link_types t ON t.id = k.link_type_id
		 JOIN cards oc ON oc.id = CASE WHEN k.from_card_id = $2 THEN k.to_card_id ELSE k.from_card_id END
		 JOIN lists l ON l.id = oc.list_id
		 JOIN boards b ON b.id = oc.board_id
		 WHERE (k.from_card_id = $2 OR k.to_card_id = $2) AND ($3::uuid IS NULL OR k.id = $3)
		 ORDER BY t.created_at, t.id, (k.from_card_id <> $2), k.created_at`, viewerID, cardID, onlyLinkID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	links := []cardLink{}
	for rows.Next() {
		var link cardLink
		var other linkedCard
		var isDone, canRead bool
		err := rows.Scan(&link.ID, &link.LinkTypeID, &link.Name, &link.Direction, &link.BlocksTarget,
			&other.ID, &other.Ref, &other.Title, &other.BoardID, &other.BoardTitle, &other.ListID, &other.ListTitle, &isDone, &other.Marker, &canRead)
		if err != nil {
			return nil, err
		}
		if canRead {
			other.Done = &isDone
			link.Other = other
		} else {
			link.Other = linkedCard{Hidden: true}
		}
		links = append(links, link)
	}
	return links, rows.Err()
}

func viewerIDOf(me *user) *string {
	if me == nil {
		return nil
	}
	return &me.ID
}

func (s *Server) listCardLinks(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindCard, cardID, roleReader)
	if err != nil {
		return err
	}
	s.pause(r.Context())
	var links []cardLink
	err = s.readCardOnBoard(r.Context(), cardID, boardID, func(db querier) error {
		var err error
		links, err = cardLinks(r.Context(), db, viewerIDOf(me), cardID, nil)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, links)
	return nil
}

type createCardLinkRequest struct {
	LinkTypeID  string `json:"link_type_id"`
	OtherCardID string `json:"other_card_id"`
	Direction   string `json:"direction" enum:"outward,inward" doc:"Optional; outward is the default."`
}

func (s *Server) createCardLink(w http.ResponseWriter, r *http.Request, me *user) error {
	cardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	boardID, err := s.requireRoleFor(r.Context(), me, kindCard, cardID, roleEditor)
	if err != nil {
		return err
	}
	var body createCardLinkRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if body.Direction == "" {
		body.Direction = "outward"
	}
	if body.Direction != "outward" && body.Direction != "inward" {
		return badRequest("direction must be outward or inward")
	}
	typeID, typeErr := parseID(body.LinkTypeID)
	otherID, otherErr := parseID(body.OtherCardID)
	if typeErr != nil || otherErr != nil {
		return badRequest("link_type_id and other_card_id must be ids")
	}

	// The other card counts as unknown unless the user can read its board. Asking for it by id
	// records which board it was read on, so the transaction notices that it moved meanwhile.
	otherBoardID, err := s.requireRoleFor(r.Context(), me, kindCard, otherID, roleReader)
	if err != nil {
		return err
	}
	if otherID == cardID {
		return badRequest("a card cannot be linked to itself")
	}
	s.pause(r.Context())
	var created cardLink
	// The INSERT takes FK locks on both cards, so the boards are locked first, in id order, like
	// every other writer of cards: otherwise a list or board delete could hold one card and wait
	// for the other while this insert does the reverse.
	err = s.inTxPlanned(r.Context(), txPlan{Boards: []string{boardID, otherBoardID}}, func(tx pgx.Tx) error {
		if err := lockCardLinks(r.Context(), tx); err != nil {
			return err
		}
		// Loaded under the lock, so that a concurrent change of the type's flags cannot slip in.
		t, err := loadLinkType(r.Context(), tx, typeID)
		if errors.Is(err, pgx.ErrNoRows) {
			return badRequest("unknown link type")
		}
		if err != nil {
			return err
		}
		if t.BoardID != nil && (*t.BoardID != boardID || *t.BoardID != otherBoardID) {
			return badRequest("this link type only links cards of its own board")
		}
		from, to := cardID, otherID
		if body.Direction == "inward" {
			from, to = to, from
		}
		if t.Symmetric && from > to {
			from, to = to, from
		}
		if t.BlocksTarget {
			if err := refuseCycle(r.Context(), tx, from, to); err != nil {
				return err
			}
		}
		var linkID string
		err = tx.QueryRow(r.Context(),
			`INSERT INTO card_links (from_card_id, to_card_id, link_type_id, created_by) VALUES ($1, $2, $3, $4) RETURNING id`,
			from, to, t.ID, me.ID).Scan(&linkID)
		if err != nil {
			return err
		}
		if err := notifyCardLinks(r, tx, from, to); err != nil {
			return err
		}
		links, err := cardLinks(r.Context(), tx, &me.ID, cardID, &linkID)
		if err != nil {
			return err
		}
		created = links[0]
		return nil
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, created)
	return nil
}

// sortedUnique returns the ids without duplicates in ascending order.
func sortedUnique(ids ...string) []string {
	slices.Sort(ids)
	return slices.Compact(ids)
}

// maxChainCards bounds the cycle check: it runs while holding the instance-wide link lock, so
// it must not walk an unbounded graph. A longer dependency chain is refused instead of being
// checked only in part.
const maxChainCards = 10000

// refuseCycle returns a 409 if the blocking link from -> to would close a cycle, or if the
// chain behind `to` is too long to check. It follows blocking links from `to` looking for
// `from`.
func refuseCycle(ctx context.Context, tx pgx.Tx, from, to string) error {
	var visited int
	var isCycle bool
	// The LIMIT stops the recursive walk once the budget is spent. The next cards are looked up
	// in a subquery per card rather than a join: a join lets the planner pick a hash join that
	// scans all of card_links on every step, which it does until card_links has statistics
	// (say, right after a bulk insert), and that walk is quadratic. A subquery per card
	// cannot be turned into a join, so every step is one lookup in the from_card_id index.
	err := tx.QueryRow(ctx,
		`WITH RECURSIVE downstream(card_id) AS (
		   SELECT $1::uuid
		   UNION
		   SELECT unnest(ARRAY(
		     SELECT k.to_card_id FROM card_links k
		     JOIN link_types t ON t.id = k.link_type_id AND t.blocks_target
		     WHERE k.from_card_id = d.card_id))
		   FROM downstream d),
		 walked AS (SELECT card_id FROM downstream LIMIT $3)
		 SELECT count(*), coalesce(bool_or(card_id = $2::uuid), false) FROM walked`,
		to, from, maxChainCards+1).Scan(&visited, &isCycle)
	switch {
	case err != nil:
		return err
	case isCycle:
		return newError(http.StatusConflict, "this link would make cards block each other in a cycle")
	case visited > maxChainCards:
		return newError(http.StatusConflict, "dependency chain too long")
	}
	return nil
}

// deleteCardLink removes a link. A member of either card's board may do so, so that nobody is
// stuck with a link to a card whose board they cannot write to.
func (s *Server) deleteCardLink(w http.ResponseWriter, r *http.Request, me *user) error {
	linkID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var from, to string
	err = s.db.QueryRow(r.Context(), `SELECT from_card_id, to_card_id FROM card_links WHERE id = $1`, linkID).Scan(&from, &to)
	if err != nil {
		return err
	}
	var bestRole boardRole
	var bestCardID string
	for _, cardID := range []string{from, to} {
		var boardID string
		if err := s.db.QueryRow(r.Context(), boardIDQueries[kindCard], cardID).Scan(&boardID); err != nil {
			return err
		}
		role, err := boardRoleOf(r.Context(), s.db, me.ID, boardID)
		if err != nil {
			return err
		}
		if role > bestRole {
			bestRole, bestCardID = role, cardID
		}
	}
	switch {
	case bestRole == roleNone:
		return errNotFound
	case bestRole < roleEditor:
		return errForbidden
	}
	// The grant and the board it was given on are recorded, so that the transaction checks again,
	// as for every write, that the role still holds and the card has not moved to another board.
	if _, err := s.requireRoleFor(r.Context(), me, kindCard, bestCardID, roleEditor); err != nil {
		return err
	}
	s.pause(r.Context())

	// Both boards are locked, so a card that moves cannot take its link with it while it is
	// deleted. They are read without a lock: the plan is made again if they changed.
	const endpointBoards = `SELECT DISTINCT board_id::text FROM cards WHERE id IN ($1, $2)`
	var plannedBoards []string
	plan := func() (txPlan, error) {
		var err error
		plannedBoards, err = queryIDs(r.Context(), s.db, endpointBoards, from, to)
		s.pause(r.Context()) // between the plan and its locks, where an end can still move
		return txPlan{}.readBoards(plannedBoards...), err
	}
	err = s.inTxReplanned(r.Context(), plan, func(tx pgx.Tx) error {
		if err := requireSameIDs(r.Context(), tx, plannedBoards, endpointBoards, from, to); err != nil {
			return err
		}
		_, err := tx.Exec(r.Context(), `DELETE FROM card_links WHERE id = $1`, linkID)
		if err != nil {
			return err
		}
		return notifyCardLinks(r, tx, from, to)
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// notifyCardLinks tells the boards of both cards that their links changed. Each board gets the
// event for its own card, so that an open card dialog refetches.
func notifyCardLinks(r *http.Request, tx pgx.Tx, cardIDs ...string) error {
	for _, cardID := range cardIDs {
		var boardID string
		err := tx.QueryRow(r.Context(), boardIDQueries[kindCard], cardID).Scan(&boardID)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if err := notify(r, tx, event{BoardID: boardID, Type: eventCardLinks, CardID: cardID}); err != nil {
			return err
		}
	}
	return nil
}
