package api

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// droppedLink is a link of a board-local type that a card could not take along to another board,
// as the history of the move names it. Name and Direction are those of the moved card's end.
type droppedLink struct {
	Name        string `json:"name"`
	Direction   string `json:"direction"`
	OtherCardID string `json:"other_card_id"`
}

// convertBoardLocalLinks makes the links of the card that move with it valid on any board: a link
// whose type is local to the board the card leaves (its other end stays there, by the invariant
// of migration 00075) gets the global type that has the same names and flags, and is deleted
// when there is none, or when the card already has that link with the global type. It returns
// the deleted ones. Links of global types stay as they are. Call it in the transaction of the
// move, before the card's board changes: the trigger of migration 00075 refuses the move
// otherwise, and a local type on a link between two boards would make the type's board
// undeletable (card_links.link_type_id has no cascade).
//
// It takes lockCardLinks before it looks at the types: the flags of an unused global type can
// change under that lock only (patchLinkType), and the board locks of the plan do not serialise
// that, so the match cannot go stale before the update.
func convertBoardLocalLinks(ctx context.Context, tx pgx.Tx, cardID, sourceBoardID string) ([]droppedLink, error) {
	if err := lockCardLinks(ctx, tx); err != nil {
		return nil, err
	}
	type localLink struct {
		id, from, to, outwardName, inwardName string
		globalTypeID                          *string
	}
	rows, err := tx.Query(ctx,
		`SELECT k.id, k.from_card_id, k.to_card_id, t.outward_name, t.inward_name,
		        (SELECT g.id FROM link_types g
		          WHERE g.board_id IS NULL AND g.outward_name = t.outward_name AND g.inward_name = t.inward_name
		            AND g.is_symmetric = t.is_symmetric AND g.blocks_target = t.blocks_target
		          ORDER BY g.created_at, g.id LIMIT 1)
		 FROM card_links k JOIN link_types t ON t.id = k.link_type_id
		 WHERE t.board_id = $2 AND $1 IN (k.from_card_id, k.to_card_id)
		 ORDER BY k.id`, cardID, sourceBoardID)
	if err != nil {
		return nil, err
	}
	links, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (localLink, error) {
		var l localLink
		err := row.Scan(&l.id, &l.from, &l.to, &l.outwardName, &l.inwardName, &l.globalTypeID)
		return l, err
	})
	if err != nil {
		return nil, err
	}

	var dropped []droppedLink
	for _, l := range links {
		isDuplicate := false
		if l.globalTypeID != nil {
			err := tx.QueryRow(ctx,
				`SELECT EXISTS (SELECT 1 FROM card_links WHERE from_card_id = $1 AND to_card_id = $2 AND link_type_id = $3)`,
				l.from, l.to, *l.globalTypeID).Scan(&isDuplicate)
			if err != nil {
				return nil, err
			}
		}
		if l.globalTypeID != nil && !isDuplicate {
			if _, err := tx.Exec(ctx, `UPDATE card_links SET link_type_id = $2 WHERE id = $1`, l.id, *l.globalTypeID); err != nil {
				return nil, err
			}
			continue
		}
		if _, err := tx.Exec(ctx, `DELETE FROM card_links WHERE id = $1`, l.id); err != nil {
			return nil, err
		}
		gone := droppedLink{Name: l.outwardName, Direction: "outward", OtherCardID: l.to}
		if l.to == cardID {
			gone = droppedLink{Name: l.inwardName, Direction: "inward", OtherCardID: l.from}
		}
		dropped = append(dropped, gone)
	}
	return dropped, nil
}
