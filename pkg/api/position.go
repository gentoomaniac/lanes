package api

import (
	"context"

	"github.com/jackc/pgx/v5"
)

const (
	// positionStep is the spacing for appended items and for renumbering.
	positionStep = 1024.0
	// minPositionGap is the smallest gap between neighbours we accept before respacing the
	// whole sibling group; doubles run out of precision long after, but ties would be fatal.
	minPositionGap = 1e-6
)

type positionedRow struct {
	id       string
	position float64
}

// The lock order of every transaction, so that none can wait for another that waits for it:
//
//	users (all of them in one statement, in id order) -> teams (id order) -> boards (id order)
//	-> lists and cards -> background photo rows -> the owner's photo library (advisory) -> the files
//	of photos (advisory, in key order; see lockLibrary and lockFiles). A photo row may be
//	share-locked after the library lock but never after a file lock: a deleter holds the row and
//	then waits for the file.
//
// A change that needs a user, team or board lock takes it in this order; a request that finds
// it needs an earlier kind after a later one (the owner of a board is only known by reading it)
// reads first without a lock, locks in order, and validates what it read under the locks.

// lockBoard serialises concurrent moves and membership changes on one board until the
// transaction ends. Lock order everywhere: see above (teams, then board, then lists and cards).
// Take the board lock before any insert under a list, because the insert's foreign key locks
// would otherwise lock the list before the board.
//
// It also repeats, under the lock, the write access this request was granted on the board, so
// that every mutation that locks its board is checked at the moment it changes something.
func lockBoard(ctx context.Context, tx pgx.Tx, boardID string) error {
	if err := lockRow(ctx, tx, `SELECT 1 FROM boards WHERE id = $1 FOR UPDATE`, boardID); err != nil {
		return err
	}
	return recheckAccess(ctx, tx, boardID)
}

// inBoardTx runs fn in a transaction that holds the board lock and has re-checked the access of
// the request.
func (s *Server) inBoardTx(ctx context.Context, boardID string, fn func(tx pgx.Tx) error) error {
	return s.inBoardTxWithUsers(ctx, boardID, nil, fn)
}

// inBoardTxWithUsers is inBoardTx for a change that writes rows referencing several users (the
// actor and somebody else): they are locked first, see inTxLockingUsers.
func (s *Server) inBoardTxWithUsers(ctx context.Context, boardID string, userIDs []string, fn func(tx pgx.Tx) error) error {
	locks := make(userLocks, len(userIDs))
	for _, id := range userIDs {
		locks[id] = lockKeyShare
	}
	return s.inBoardTxWithLocks(ctx, boardID, locks, fn)
}

// inBoardTxWithLocks is inBoardTxWithUsers with a lock mode per user: whoever is put somewhere
// (a member of a board or a card) is locked FOR SHARE, which the deletion of a bot waits for.
func (s *Server) inBoardTxWithLocks(ctx context.Context, boardID string, locks userLocks, fn func(tx pgx.Tx) error) error {
	return s.inTxWithLocks(ctx, locks, func(tx pgx.Tx) error {
		if err := lockBoard(ctx, tx, boardID); err != nil {
			return err
		}
		return fn(tx)
	})
}

// lockRow runs a locking query for one row; a row that is gone (deleted since the caller looked)
// is a 404.
func lockRow(ctx context.Context, tx pgx.Tx, query, id string) error {
	tag, err := tx.Exec(ctx, query, id)
	if err == nil && tag.RowsAffected() == 0 {
		return errNotFound
	}
	return err
}

// lockTeam keeps a team from being deleted while a board is created in it or moved into it;
// deleteTeam takes the exclusive lock on the team row.
func lockTeam(ctx context.Context, tx pgx.Tx, teamID string) error {
	return lockRow(ctx, tx, `SELECT 1 FROM teams WHERE id = $1 FOR SHARE`, teamID)
}

// moveTo puts the row id of table at index among its siblings (the non-archived rows whose
// parentColumn equals parentID) and makes parentID its parent. The index is clamped to the
// valid range. Positions are midpoints between the neighbours; when that gap gets too small
// all siblings are respaced and renumbered is true.
//
// table and parentColumn are code constants, never user input.
func moveTo(ctx context.Context, tx pgx.Tx, table, parentColumn, parentID, id string, index int) (position float64, renumbered bool, err error) {
	rows, err := tx.Query(ctx,
		`SELECT id, position FROM `+table+` WHERE `+parentColumn+` = $1 AND id <> $2 AND NOT archived ORDER BY position, id`,
		parentID, id)
	if err != nil {
		return 0, false, err
	}
	siblings, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (positionedRow, error) {
		var p positionedRow
		err := row.Scan(&p.id, &p.position)
		return p, err
	})
	if err != nil {
		return 0, false, err
	}
	index = min(max(index, 0), len(siblings))

	switch {
	case len(siblings) == 0:
		position = positionStep
	case index == 0:
		position = siblings[0].position - positionStep
	case index == len(siblings):
		position = siblings[index-1].position + positionStep
	default:
		before, after := siblings[index-1].position, siblings[index].position
		position = (before + after) / 2
		renumbered = after-before < minPositionGap
	}

	if renumbered {
		position = float64(index+1) * positionStep
		if err := renumberSiblings(ctx, tx, table, siblings, index); err != nil {
			return 0, false, err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE `+table+` SET `+parentColumn+` = $2, position = $3 WHERE id = $1`, id, parentID, position)
	return position, renumbered, err
}

// renumberSiblings respaces the siblings evenly, leaving a hole at gapIndex for the moved row.
func renumberSiblings(ctx context.Context, tx pgx.Tx, table string, siblings []positionedRow, gapIndex int) error {
	ids := make([]string, len(siblings))
	positions := make([]float64, len(siblings))
	for i, sibling := range siblings {
		slot := i
		if i >= gapIndex {
			slot++
		}
		ids[i] = sibling.id
		positions[i] = float64(slot+1) * positionStep
	}
	_, err := tx.Exec(ctx,
		`UPDATE `+table+` t SET position = n.position
		 FROM unnest($1::uuid[], $2::float8[]) AS n(id, position) WHERE t.id = n.id`, ids, positions)
	return err
}

// nextPosition is the position after the last row (archived ones included) of a parent. Inside
// a transaction that holds a lock, pass the transaction: a pool query can wait for a free
// connection while all of them wait for the lock.
func nextPosition(ctx context.Context, q rowQuerier, table, parentColumn, parentID string) (float64, error) {
	var position float64
	err := q.QueryRow(ctx,
		`SELECT coalesce(max(position), 0) + $2 FROM `+table+` WHERE `+parentColumn+` = $1`,
		parentID, positionStep).Scan(&position)
	return position, err
}
