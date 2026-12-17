package api

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// isInboxBoard says whether the board is a personal inbox (see "Personal inbox" in
// docs/design.md). It reads a fact about the board and decides no access.
func isInboxBoard(ctx context.Context, db querier, boardID string) (bool, error) {
	var isInbox bool
	err := db.QueryRow(ctx, `SELECT kind = 'inbox' FROM boards WHERE id = $1`, boardID).Scan(&isInbox)
	return isInbox, err
}

// requireOrdinaryBoard is the guard of the routes that do not ask the access function (the admin
// panel and the deletion of a board): an inbox is a board for nobody, an admin included, so it
// answers 404 as for a board that does not exist.
func requireOrdinaryBoard(ctx context.Context, tx pgx.Tx, boardID string) error {
	var isOrdinary bool
	err := tx.QueryRow(ctx, `SELECT kind = 'board' FROM boards WHERE id = $1`, boardID).Scan(&isOrdinary)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !isOrdinary) {
		return errNotFound
	}
	return err
}
