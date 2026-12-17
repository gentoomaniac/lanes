package api

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

// cleanupBoard is a board with a list whose clean-up was saved by ada, and one card past its days.
type cleanupBoard struct {
	s              *Server
	boardID        string
	ada, bob, card string
}

func newCleanupBoard(t *testing.T) cleanupBoard {
	t.Helper()
	pool := dbtest.New(t)
	user := func(name string) string {
		return insertReturningID(t, pool, `INSERT INTO users (email, name, password_hash) VALUES ($1 || '@example.com', $1, 'x') RETURNING id`, name)
	}
	c := cleanupBoard{s: &Server{db: pool}, ada: user("ada"), bob: user("bob")}
	c.boardID = insertReturningID(t, pool, `INSERT INTO boards (title, owner_user_id, created_by) VALUES ('b', $1, $1) RETURNING id`, c.ada)
	mustExec(t, pool, `INSERT INTO board_members (board_id, user_id, role) VALUES ($1, $2, 'editor')`, c.boardID, c.bob)
	listID := insertReturningID(t, pool, `INSERT INTO lists (board_id, title, position) VALUES ($1, 'l', 1) RETURNING id`, c.boardID)
	mustExec(t, pool, `INSERT INTO list_cleanups (list_id, created_by, updated_by, condition, days, action) VALUES ($1, $2, $2, 'in_list', 30, 'archive')`, listID, c.ada)
	c.card = insertReturningID(t, pool,
		`INSERT INTO cards (list_id, board_id, number, title, position, list_entered_at)
		 VALUES ($1, $2, 1, 'c', 1, now() - interval '31 days') RETURNING id`, listID, c.boardID)
	return c
}

// The plan locks the setters of all the clean-ups of the board, and a setter who changes between
// the plan and the locks makes the transaction plan again.
func TestTheCleanupPlanLocksTheSettersAndNoticesAChange(t *testing.T) {
	t.Parallel()
	c := newCleanupBoard(t)
	plan, requireSameSetters := c.s.listCleanupPlan(t.Context(), c.boardID)
	planned, err := plan()
	if err != nil {
		t.Fatal(err)
	}
	if planned.Users[c.ada] != lockShare || len(planned.Users) != 1 || !slices.Equal(planned.Boards, []string{c.boardID}) || !planned.boardsMayVanish {
		t.Fatalf("the plan: users %v, boards %v", planned.Users, planned.Boards)
	}

	mustExec(t, c.s.db, `UPDATE list_cleanups SET updated_by = $1`, c.bob)
	checkSetters := func(tx pgx.Tx) error {
		_, err := requireSameSetters(tx)
		return err
	}
	if err := c.s.inTxPlanned(t.Context(), planned, checkSetters); !errors.Is(err, errPlanStale) {
		t.Fatalf("a setter that changed since the plan: %v, want a stale plan", err)
	}
	archived, err := c.s.cleanUpListBoard(t.Context(), c.boardID)
	if err != nil || archived != 1 {
		t.Fatalf("planning again archives the card as the new setter: %d, %v", archived, err)
	}
	var actor string
	mustScan(t, c.s.db, `SELECT user_id FROM activity WHERE kind = 'card_archived'`, &actor)
	if actor != c.bob {
		t.Fatalf("archived as %s, want the new setter", actor)
	}
}

// A clean-up that is saved after the plan of a board that had none is seen under the board lock,
// where it makes the plan stale, so it never runs without its setter locked.
func TestACleanupSavedAfterThePlanOfABoardWithoutOneIsPlannedAgain(t *testing.T) {
	t.Parallel()
	c := newCleanupBoard(t)
	mustExec(t, c.s.db, `DELETE FROM list_cleanups`)
	plan, requireSameSetters := c.s.listCleanupPlan(t.Context(), c.boardID)
	planned, err := plan()
	if err != nil {
		t.Fatal(err)
	}
	if len(planned.Users) != 0 || !slices.Equal(planned.Boards, []string{c.boardID}) {
		t.Fatalf("the board is locked although it has no clean-up: users %v, boards %v", planned.Users, planned.Boards)
	}
	hasCleanups := true
	err = c.s.inTxPlanned(t.Context(), planned, func(tx pgx.Tx) error {
		var err error
		hasCleanups, err = requireSameSetters(tx)
		return err
	})
	if err != nil || hasCleanups {
		t.Fatalf("a board without a clean-up has nothing to do: %v, %v", hasCleanups, err)
	}

	mustExec(t, c.s.db, `INSERT INTO list_cleanups (list_id, created_by, updated_by, condition, days, action) SELECT id, $1, $1, 'in_list', 30, 'archive' FROM lists`, c.bob)
	err = c.s.inTxPlanned(t.Context(), planned, func(tx pgx.Tx) error {
		_, err := requireSameSetters(tx)
		return err
	})
	if !errors.Is(err, errPlanStale) {
		t.Fatalf("a clean-up saved after the plan: %v, want a stale plan", err)
	}
	if archived, err := c.s.cleanUpListBoard(t.Context(), c.boardID); err != nil || archived != 1 {
		t.Fatalf("planned again, with the setter locked: %d, %v", archived, err)
	}
}

func TestACleanupOfABoardThatVanishedIsNothingToDo(t *testing.T) {
	t.Parallel()
	c := newCleanupBoard(t)
	mustExec(t, c.s.db, `DELETE FROM boards WHERE id = $1`, c.boardID)
	if archived, err := c.s.cleanUpListBoard(t.Context(), c.boardID); err != nil || archived != 0 {
		t.Fatalf("a board that is gone: %d, %v", archived, err)
	}
}

// A board that somebody else holds locked ends the wait with the context, and archives nothing.
func TestTheLockWaitOfABoardEndsWithItsContext(t *testing.T) {
	t.Parallel()
	c := newCleanupBoard(t)
	holder, err := c.s.db.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback(t.Context()) //nolint:errcheck // the test is over
	if _, err := holder.Exec(t.Context(), `SELECT 1 FROM boards WHERE id = $1 FOR UPDATE`, c.boardID); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if _, err := c.s.cleanUpListBoard(ctx, c.boardID); err == nil {
		t.Fatal("the transaction got the board that was held")
	}
	var archived bool
	mustScan(t, c.s.db, `SELECT archived FROM cards`, &archived)
	if archived {
		t.Fatal("the card is archived although the board was held")
	}
}
