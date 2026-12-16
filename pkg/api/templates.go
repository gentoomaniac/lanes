package api

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// Boards and cards are made from templates by copying rows; see "Templates" in docs/design.md.

// idPairs are the ids of copied rows: Old[i] was copied to New[i]. Both are sent as arrays, so
// that one statement copies every row that refers to them.
type idPairs struct{ Old, New []string }

// copyRows runs a statement that inserts copies of rows with new ids and returns the pairs of
// old and new id, in one round trip: the SELECT of the statement's last CTE.
func copyRows(ctx context.Context, tx pgx.Tx, query string, args ...any) (idPairs, error) {
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return idPairs{}, err
	}
	var pairs idPairs
	for rows.Next() {
		var oldID, newID string
		if err := rows.Scan(&oldID, &newID); err != nil {
			return idPairs{}, err
		}
		pairs.Old = append(pairs.Old, oldID)
		pairs.New = append(pairs.New, newID)
	}
	return pairs, rows.Err()
}

// copyChecklists copies the checklists of the cards with their items, all items unchecked, to
// the cards they were copied to.
func copyChecklists(ctx context.Context, tx pgx.Tx, cards idPairs) error {
	checklists, err := copyRows(ctx, tx,
		`WITH src AS (
		   SELECT cl.id AS old_id, gen_random_uuid() AS new_id, m.new_id AS card_id, cl.title, cl.position
		   FROM checklists cl JOIN unnest($1::uuid[], $2::uuid[]) AS m(old_id, new_id) ON m.old_id = cl.card_id
		 ), ins AS (
		   INSERT INTO checklists (id, card_id, title, position) SELECT new_id, card_id, title, position FROM src
		 )
		 SELECT old_id, new_id FROM src`, cards.Old, cards.New)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx,
		`INSERT INTO checklist_items (checklist_id, text, position)
		 SELECT m.new_id, ci.text, ci.position
		 FROM checklist_items ci JOIN unnest($1::uuid[], $2::uuid[]) AS m(old_id, new_id) ON m.old_id = ci.checklist_id`,
		checklists.Old, checklists.New)
	return err
}

// copyTemplateCard makes a card at the end of the list from a template card of the same board:
// its title (unless one is given), description, cover colour, labels and unchecked checklists.
// Members, comments, attachments and dates are not copied. It answers 400 for a card that is no
// open template of the board.
func copyTemplateCard(ctx context.Context, tx pgx.Tx, boardID, listID, templateID, title, creatorID string) (cardID, copiedTitle string, err error) {
	var templateTitle, description string
	var coverColor *string
	err = tx.QueryRow(ctx,
		`SELECT c.title, c.description, c.cover_color FROM cards c JOIN lists l ON l.id = c.list_id
		 WHERE c.id = $1 AND c.board_id = $2 AND c.is_template AND NOT c.archived AND NOT l.archived`,
		templateID, boardID).Scan(&templateTitle, &description, &coverColor)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", badRequest("template_id must be a template card of this board")
	}
	if err != nil {
		return "", "", err
	}
	if title == "" {
		title = templateTitle
	}
	position, err := nextPosition(ctx, tx, "cards", "list_id", listID)
	if err != nil {
		return "", "", err
	}
	err = tx.QueryRow(ctx,
		`INSERT INTO cards (list_id, board_id, title, description, cover_color, position, created_by)
		 VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`,
		listID, boardID, title, description, coverColor, position, creatorID).Scan(&cardID)
	if err != nil {
		return "", "", err
	}
	_, err = tx.Exec(ctx, `INSERT INTO card_labels (card_id, label_id) SELECT $2, label_id FROM card_labels WHERE card_id = $1`,
		templateID, cardID)
	if err != nil {
		return "", "", err
	}
	return cardID, title, copyChecklists(ctx, tx, idPairs{Old: []string{templateID}, New: []string{cardID}})
}
