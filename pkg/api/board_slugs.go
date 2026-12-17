package api

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Board slugs and card numbers: see "Card numbers and board slugs" in docs/design.md.

// currentSlugSQL is the board's slug as a column of a query on boards b; a board made by a
// test's bare INSERT has none.
const currentSlugSQL = `coalesce((SELECT slug FROM board_slugs WHERE board_id = b.id AND is_current), '')`

// cardRefSQL is the card's reference, LT-42, as a column of a query on cards c.
const cardRefSQL = `coalesce((SELECT slug || '-' || c.number FROM board_slugs WHERE board_id = c.board_id AND is_current), '')`

// claimBoardSlug gives the new board the first free slug of its title's suggestion; see
// claim_board_slug in migration 00046 for why the database does it.
func claimBoardSlug(ctx context.Context, tx pgx.Tx, boardID, title string) error {
	_, err := tx.Exec(ctx, `SELECT claim_board_slug($1::uuid, $2::text)`, boardID, title)
	return err
}

// takeCardNumber returns the next number of the board's cards. The caller holds the board lock,
// so numbers are handed out one by one, and they are never reused, also not after a hard delete.
func takeCardNumber(ctx context.Context, tx pgx.Tx, boardID string) (int, error) {
	var number int
	err := tx.QueryRow(ctx,
		`UPDATE boards SET next_card_number = next_card_number + 1 WHERE id = $1 RETURNING next_card_number - 1`,
		boardID).Scan(&number)
	return number, err
}
