package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

const (
	maxLinkNameLength = 40
	linkLockTimeout   = "5s"
)

// linkType is a kind of card link, see "Card links" in docs/design.md. BoardID is nil for a
// global type. LinkCount tells how many links use it, so the settings pages know what a delete
// would affect; the list endpoint only counts what the viewer may know about.
type linkType struct {
	ID           string  `json:"id"`
	BoardID      *string `json:"board_id"`
	OutwardName  string  `json:"outward_name"`
	InwardName   string  `json:"inward_name"`
	Symmetric    bool    `json:"symmetric"`
	BlocksTarget bool    `json:"blocks_target"`
	LinkCount    int     `json:"link_count"`
}

const linkTypeColumns = `t.id, t.board_id, t.outward_name, t.inward_name, t.is_symmetric, t.blocks_target,
	(SELECT count(*) FROM card_links k WHERE k.link_type_id = t.id)`

func (s *Server) registerLinkTypeRoutes() {
	s.routeAuthed("GET /api/link-types", s.listLinkTypes)
	s.routeAuthed("POST /api/link-types", s.createLinkType)
	s.routeAuthed("PATCH /api/link-types/{id}", s.patchLinkType)
	s.routeAuthed("DELETE /api/link-types/{id}", s.deleteLinkType)
}

// listLinkTypes returns the global types, plus the types of the board named by ?board_id=.
func (s *Server) listLinkTypes(w http.ResponseWriter, r *http.Request, me *user) error {
	var boardID *string
	if raw := r.URL.Query().Get("board_id"); raw != "" {
		id, err := parseID(raw)
		if err != nil {
			return err
		}
		if _, err := s.requireBoardRole(r.Context(), me, id, roleReader); err != nil {
			return err
		}
		boardID = &id
	}
	// Global types are used on every board, so their full count would reveal activity on boards
	// the viewer cannot see: only instance admins get it, everybody else the links that touch
	// the board they asked for.
	rows, err := s.db.Query(r.Context(),
		`SELECT t.id, t.board_id, t.outward_name, t.inward_name, t.is_symmetric, t.blocks_target,
		        (SELECT count(*) FROM card_links k WHERE k.link_type_id = t.id AND ($2::bool OR EXISTS (
		           SELECT 1 FROM cards c WHERE c.board_id = $1::uuid AND c.id IN (k.from_card_id, k.to_card_id))))
		 FROM link_types t
		 WHERE t.board_id IS NULL OR t.board_id = $1::uuid
		 ORDER BY t.board_id NULLS FIRST, t.created_at, t.outward_name`, boardID, me.IsAdmin)
	if err != nil {
		return err
	}
	types, err := pgx.CollectRows(rows, pgx.RowToStructByPos[linkType])
	if types == nil {
		types = []linkType{}
	}
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, types)
	return nil
}

// requireLinkTypeEditor loads the type and checks that me may change it: instance admins for
// global types, board members for board types.
func (s *Server) requireLinkTypeEditor(ctx context.Context, me *user, typeID string) (linkType, error) {
	t, err := loadLinkType(ctx, s.db, typeID)
	if err != nil {
		return t, err
	}
	if t.BoardID == nil {
		if !me.IsAdmin {
			return t, errForbidden
		}
		return t, nil
	}
	_, err = s.requireBoardRole(ctx, me, *t.BoardID, roleEditor)
	return t, err
}

func loadLinkType(ctx context.Context, db querier, typeID string) (linkType, error) {
	var t linkType
	err := db.QueryRow(ctx, `SELECT `+linkTypeColumns+` FROM link_types t WHERE t.id = $1`, typeID).
		Scan(&t.ID, &t.BoardID, &t.OutwardName, &t.InwardName, &t.Symmetric, &t.BlocksTarget, &t.LinkCount)
	return t, err
}

// normalize trims the names and gives a symmetric type its one name on both sides.
func (t *linkType) normalize() error {
	t.OutwardName = strings.TrimSpace(t.OutwardName)
	t.InwardName = strings.TrimSpace(t.InwardName)
	if t.Symmetric {
		t.InwardName = t.OutwardName
	}
	if t.OutwardName == "" || t.InwardName == "" {
		return badRequest("outward_name and inward_name are required")
	}
	if utf8.RuneCountInString(t.OutwardName) > maxLinkNameLength || utf8.RuneCountInString(t.InwardName) > maxLinkNameLength {
		return badRequest("names are limited to 40 characters")
	}
	if t.Symmetric && t.BlocksTarget {
		return badRequest("a symmetric type cannot block")
	}
	return nil
}

type createLinkTypeRequest struct {
	BoardID      *string `json:"board_id"`
	OutwardName  string  `json:"outward_name"`
	InwardName   string  `json:"inward_name"`
	Symmetric    bool    `json:"symmetric"`
	BlocksTarget bool    `json:"blocks_target"`
}

func (s *Server) createLinkType(w http.ResponseWriter, r *http.Request, me *user) error {
	var body createLinkTypeRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if body.BoardID == nil {
		if !me.IsAdmin {
			return errForbidden
		}
	} else {
		boardID, err := parseID(*body.BoardID)
		if err != nil {
			return badRequest("invalid board_id")
		}
		if _, err := s.requireBoardRole(r.Context(), me, boardID, roleEditor); err != nil {
			return err
		}
		body.BoardID = &boardID
	}
	created := linkType{
		BoardID: body.BoardID, OutwardName: body.OutwardName, InwardName: body.InwardName,
		Symmetric: body.Symmetric, BlocksTarget: body.BlocksTarget,
	}
	if err := created.normalize(); err != nil {
		return err
	}
	err := s.inTxPlanned(r.Context(), linkTypePlan(created.BoardID), func(tx pgx.Tx) error {
		if err := s.requireAdminForGlobal(r, tx, me, created.BoardID); err != nil {
			return err
		}
		err := tx.QueryRow(r.Context(),
			`INSERT INTO link_types (board_id, outward_name, inward_name, is_symmetric, blocks_target)
			 VALUES ($1, $2, $3, $4, $5) RETURNING id`,
			created.BoardID, created.OutwardName, created.InwardName, created.Symmetric, created.BlocksTarget).Scan(&created.ID)
		if err != nil {
			return err
		}
		return notifyLinkTypeChange(r, tx, created.BoardID)
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, created)
	return nil
}

type patchLinkTypeRequest struct {
	OutwardName  *string `json:"outward_name"`
	InwardName   *string `json:"inward_name"`
	Symmetric    *bool   `json:"symmetric"`
	BlocksTarget *bool   `json:"blocks_target"`
}

func (s *Server) patchLinkType(w http.ResponseWriter, r *http.Request, me *user) error {
	typeID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	editable, err := s.requireLinkTypeEditor(r.Context(), me, typeID)
	if err != nil {
		return err
	}
	var body patchLinkTypeRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	var updated linkType
	err = s.inTxPlanned(r.Context(), linkTypePlan(editable.BoardID), func(tx pgx.Tx) error {
		if err := s.requireAdminForGlobal(r, tx, me, editable.BoardID); err != nil {
			return err
		}
		if err := lockCardLinks(r.Context(), tx); err != nil {
			return err
		}
		// Loaded under the lock: links cannot appear between the "in use" check and the update.
		current, err := loadLinkType(r.Context(), tx, typeID)
		if err != nil {
			return err
		}
		updated = current
		if body.OutwardName != nil {
			updated.OutwardName = *body.OutwardName
		}
		if body.InwardName != nil {
			updated.InwardName = *body.InwardName
		}
		if body.Symmetric != nil {
			updated.Symmetric = *body.Symmetric
		}
		if body.BlocksTarget != nil {
			updated.BlocksTarget = *body.BlocksTarget
		}
		if err := updated.normalize(); err != nil {
			return err
		}
		// Links keep the direction they were stored with, which only means something for the
		// flags they were created under.
		flagsChanged := updated.Symmetric != current.Symmetric || updated.BlocksTarget != current.BlocksTarget
		if flagsChanged && current.LinkCount > 0 {
			return newError(http.StatusConflict, "the flags of a type that is in use cannot change")
		}
		_, err = tx.Exec(r.Context(),
			`UPDATE link_types SET outward_name = $2, inward_name = $3, is_symmetric = $4, blocks_target = $5 WHERE id = $1`,
			typeID, updated.OutwardName, updated.InwardName, updated.Symmetric, updated.BlocksTarget)
		if err != nil {
			return err
		}
		return notifyLinkTypeChange(r, tx, updated.BoardID)
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, updated)
	return nil
}

// deleteLinkType deletes a type. One that is in use needs ?move_to=<other type> (its links move
// over) and is refused with 409 without it.
func (s *Server) deleteLinkType(w http.ResponseWriter, r *http.Request, me *user) error {
	typeID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	editable, err := s.requireLinkTypeEditor(r.Context(), me, typeID)
	if err != nil {
		return err
	}
	moveToID := r.URL.Query().Get("move_to")
	var deleted linkType
	err = s.inTxPlanned(r.Context(), linkTypePlan(editable.BoardID), func(tx pgx.Tx) error {
		if err := s.requireAdminForGlobal(r, tx, me, editable.BoardID); err != nil {
			return err
		}
		if err := lockCardLinks(r.Context(), tx); err != nil {
			return err
		}
		var err error
		if deleted, err = loadLinkType(r.Context(), tx, typeID); err != nil {
			return err
		}
		if deleted.LinkCount > 0 && moveToID == "" {
			return newError(http.StatusConflict, "the type is in use: pass move_to=<link type id> to move its links")
		}
		if moveToID != "" {
			target, err := moveTarget(r.Context(), tx, deleted, moveToID)
			if err != nil {
				return err
			}
			if err := moveLinks(r.Context(), tx, deleted.ID, target.ID); err != nil {
				return err
			}
		}
		if _, err = tx.Exec(r.Context(), `DELETE FROM link_types WHERE id = $1`, deleted.ID); err != nil {
			return err
		}
		return notifyLinkTypeChange(r, tx, deleted.BoardID)
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// moveTarget loads the type that takes over the links of from and checks that this is
// meaningful: same flags (so directions and the cycle rule still hold), and a type that is
// valid for every card the links connect (the links of a global type may span boards, so only
// a global type can take them).
func moveTarget(ctx context.Context, db querier, from linkType, targetID string) (linkType, error) {
	id, err := parseID(targetID)
	if err != nil {
		return linkType{}, badRequest("invalid move_to")
	}
	target, err := loadLinkType(ctx, db, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return target, badRequest("move_to is not a link type")
	}
	if err != nil {
		return target, err
	}
	switch {
	case target.ID == from.ID:
		return target, badRequest("move_to must be another type")
	case target.Symmetric != from.Symmetric || target.BlocksTarget != from.BlocksTarget:
		return target, badRequest("move_to must have the same symmetric and blocks_target flags")
	case target.BoardID != nil && (from.BoardID == nil || *target.BoardID != *from.BoardID):
		return target, badRequest("move_to must be a global type or a type of the same board")
	}
	return target, nil
}

// moveLinks re-types the links of one type; a link that would duplicate an existing link of the
// target type between the same cards is dropped instead.
func moveLinks(ctx context.Context, tx pgx.Tx, fromTypeID, toTypeID string) error {
	_, err := tx.Exec(ctx,
		`DELETE FROM card_links k WHERE k.link_type_id = $1 AND EXISTS (
		   SELECT 1 FROM card_links o WHERE o.link_type_id = $2
		     AND o.from_card_id = k.from_card_id AND o.to_card_id = k.to_card_id)`, fromTypeID, toTypeID)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE card_links SET link_type_id = $2 WHERE link_type_id = $1`, fromTypeID, toTypeID)
	return err
}

// linkTypePlan locks the board of a board type, before the link lock below may make the request
// wait for long: the plan checks the editor's access again there. The board of a type never
// changes, so it is known before the locks.
func linkTypePlan(boardID *string) txPlan {
	if boardID == nil {
		return txPlan{}
	}
	return txPlan{Boards: []string{*boardID}}
}

// requireAdminForGlobal re-checks inside the transaction that me is still an active instance
// admin when the type is global (boardID nil); a board type is checked by linkTypePlan.
func (s *Server) requireAdminForGlobal(r *http.Request, tx pgx.Tx, me *user, boardID *string) error {
	if boardID != nil {
		return nil
	}
	return s.requireActiveAdminTx(r, tx, me)
}

// lockCardLinks serialises everything that adds or re-types links, so that two requests cannot
// each pass the cycle check and together create a cycle. It lasts until the transaction ends.
//
// Lock order: the admin check (requireActiveAdminTx), then the boards involved (txPlan.Boards
// (team, board, list/card, see tx_plan.go; link creation takes its two boards in id order),
// then this lock. A type delete that moves links locks no board and can still meet a list or
// board delete on card_links rows in the opposite order: Postgres then aborts one of them
// (deadlock_detected), which writeError turns into 503 "busy, try again".
//
// The timeouts keep a stuck holder from stalling link changes everywhere: waiting for the lock
// or running a statement for longer than linkLockTimeout fails the request.
func lockCardLinks(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '`+linkLockTimeout+`'; SET LOCAL statement_timeout = '`+linkLockTimeout+`'`)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('card_links'))`)
	return err
}

// notifyLinkTypeChange tells the viewers that link names changed: the board of a board type,
// or every board for a global type, as badges and link lists show the names everywhere.
func notifyLinkTypeChange(r *http.Request, tx pgx.Tx, boardID *string) error {
	if boardID != nil {
		return notify(r, tx, event{BoardID: *boardID, Type: eventBoardUpdated})
	}
	_, err := tx.Exec(r.Context(),
		`SELECT pg_notify($1, json_build_object('board_id', id, 'type', $2::text, 'client_id', $3::text)::text)
		 FROM boards`, notifyChannel, string(eventBoardUpdated), clientID(r))
	return err
}
