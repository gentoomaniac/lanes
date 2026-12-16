package api

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

const allTeamsQuery = `SELECT id FROM teams`

// A plan made from rows that changed before the locks were taken is made again, and the second
// plan reads what the transaction then checks.
func TestReplannedTransactionPlansAgainWhenWhatItReadChanged(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}
	ctx := t.Context()

	plans, runs := 0, 0
	var planned []string
	plan := func() (txPlan, error) {
		plans++
		var err error
		if planned, err = queryIDs(ctx, pool, allTeamsQuery); err != nil {
			return txPlan{}, err
		}
		if plans == 1 {
			// A team appears between the read and the locks.
			_, err = pool.Exec(ctx, `INSERT INTO teams (name) VALUES ('late')`)
		}
		return txPlan{}, err
	}
	err := s.inTxReplanned(ctx, plan, func(tx pgx.Tx) error {
		runs++
		return requireSameIDs(ctx, tx, planned, allTeamsQuery)
	})
	if err != nil || plans != 2 || runs != 2 {
		t.Errorf("error %v after %d plans and %d runs, want success on the second", err, plans, runs)
	}
}

// A board that was read for the plan and is gone when it is locked is a stale plan, not a 404.
func TestReplannedTransactionTreatsAVanishedBoardAsStale(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}
	ctx := t.Context()
	var userID, boardID string
	mustScan(t, pool, `INSERT INTO users (email, name, password_hash) VALUES ('a@example.com', 'A', 'x') RETURNING id`, &userID)
	mustScan(t, pool, `INSERT INTO boards (title, owner_user_id, created_by) VALUES ('b', '`+userID+`', '`+userID+`') RETURNING id`, &boardID)

	plans := 0
	plan := func() (txPlan, error) {
		plans++
		boards, err := queryIDs(ctx, pool, `SELECT id FROM boards`)
		if plans == 1 {
			_, err = pool.Exec(ctx, `DELETE FROM boards WHERE id = $1`, boardID)
		}
		return txPlan{}.readBoards(boards...), err
	}
	err := s.inTxReplanned(ctx, plan, func(pgx.Tx) error { return nil })
	if err != nil || plans != 2 {
		t.Errorf("error %v after %d plans, want success on the second", err, plans)
	}

	// The same board asked for by a request is a 404.
	err = s.inBoardTx(ctx, boardID, func(pgx.Tx) error { return nil })
	if !errors.Is(err, errNotFound) {
		t.Errorf("a request for a missing board: error %v, want not found", err)
	}
}

func TestReplannedTransactionGivesUpAfterThreeStalePlans(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}

	plans := 0
	err := s.inTxReplanned(t.Context(),
		func() (txPlan, error) { plans++; return txPlan{}, nil },
		func(pgx.Tx) error { return errPlanStale })
	if !errors.Is(err, errPlanStale) || plans != maxTxAttempts {
		t.Errorf("error %v after %d plans, want the stale plan after %d", err, plans, maxTxAttempts)
	}
}
