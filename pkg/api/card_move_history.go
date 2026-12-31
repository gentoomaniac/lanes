package api

import (
	"context"
	"encoding/json"
	"strconv"
)

// What a reader sees of the history of a card move (see "Moving cards between boards" in
// docs/design.md). A move writes two activity rows, because two boards read them:
//
//   - card_moved_board, on the board the card went to (and so on the card's own feed): the
//     reference and board it came from and went to, the lists, and what the move dropped.
//   - card_left_board, on the board the card left: its number and a snapshot of its title.
//
// The rows hold ids and numbers only. What a reader sees is decided when the row is read, by
// redactMoveData: a board is named only to someone who can read it, so a member of the old board
// learns that the card left, never where it went, and a member of the new board never learns
// where it came from unless they read that board too.

// cardReadableSQL is true when the user can read the board the card is on now. The title, the
// reference and the board of a card are shown to a reader only then: a row of the history can
// outlive the card's stay on the board it was written for. card is the alias of the cards table,
// user an SQL expression (null for a logged-out visitor).
func cardReadableSQL(card, user string) string {
	return boardRoleAtLeastSQL(card+".board_id", user, roleReader)
}

// moveEntry is an entry of a feed or a notification, as redactMoveData takes it: the kind, the
// board of its row and its data, rewritten in place when it is one of the two move kinds.
type moveEntry struct {
	kind    string
	boardID string
	data    *json.RawMessage
}

// movedBoardSides name the keys of card_moved_board's data that belong to one of the boards.
var movedBoardSides = []struct{ prefix, listKey string }{{"from", "from_list_id"}, {"to", "list_id"}}

// redactMoveData rewrites the data of the move entries for the reader (empty: logged out). A
// board the reader cannot read loses its id, number and list and the entry says "another board";
// one they can read gets its current slug, title and reference. The links a move dropped name
// the other card by reference to readers of that card and not at all to others. Entries of other
// kinds are left alone.
func redactMoveData(ctx context.Context, db querier, readerID string, entries []moveEntry) error {
	type moveData struct {
		entry moveEntry
		data  map[string]any
	}
	var moves []moveData
	var boardIDs, cardIDs []string
	for _, entry := range entries {
		if entry.kind != string(activityCardMovedBoard) && entry.kind != string(activityCardLeftBoard) {
			continue
		}
		data := map[string]any{}
		if entry.data != nil {
			_ = json.Unmarshal(*entry.data, &data) // data of another shape reads as no data
		}
		moves = append(moves, moveData{entry, data})
		boardIDs = appendID(boardIDs, entry.boardID)
		for _, key := range []string{"from_board_id", "to_board_id"} {
			id, _ := data[key].(string)
			boardIDs = appendID(boardIDs, id)
		}
		links, _ := data["links_dropped"].([]any)
		for _, link := range links {
			fields, _ := link.(map[string]any)
			id, _ := fields["other_card_id"].(string)
			cardIDs = appendID(cardIDs, id)
		}
	}
	if len(moves) == 0 {
		return nil
	}

	readable, err := readableBoardNames(ctx, db, readerID, boardIDs)
	if err != nil {
		return err
	}
	cards, err := readableCardRefs(ctx, db, viewerOrNil(readerID), cardIDs)
	if err != nil {
		return err
	}
	refOf := func(boardID string, number any) string {
		board, isReadable := readable[boardID]
		count, isNumber := number.(float64)
		if !isReadable || !isNumber || board.slug == "" {
			return ""
		}
		return board.slug + "-" + strconv.Itoa(int(count))
	}
	for _, move := range moves {
		data := move.data
		if move.entry.kind == string(activityCardLeftBoard) {
			if ref := refOf(move.entry.boardID, data["number"]); ref != "" {
				data["ref"] = ref
			}
			nameBoardOrForget(data, "to", readable, nil)
		} else {
			for _, side := range movedBoardSides {
				nameBoardOrForget(data, side.prefix, readable, []string{side.prefix + "_number", side.listKey})
				if id, isReadable := data[side.prefix+"_board_id"].(string); isReadable {
					if ref := refOf(id, data[side.prefix+"_number"]); ref != "" {
						data[side.prefix+"_ref"] = ref
					}
				}
			}
			links, _ := data["links_dropped"].([]any)
			for _, link := range links {
				fields, isObject := link.(map[string]any)
				if !isObject {
					continue
				}
				if id, isID := fields["other_card_id"].(string); isID {
					if card, isReadable := cards[id]; isReadable {
						fields["ref"] = card.Ref
					}
				}
				delete(fields, "other_card_id")
			}
		}
		encoded, err := json.Marshal(data)
		if err != nil {
			return err
		}
		*move.entry.data = encoded
	}
	return nil
}

// appendID adds the id to the ids unless it is not an id: data that was written by hand or by
// another version must not make a query fail.
func appendID(ids []string, id string) []string {
	if _, err := parseID(id); err != nil {
		return ids
	}
	return append(ids, id)
}

// boardName is what a reader may know of a board: its current slug and title.
type boardName struct{ slug, title string }

// readableBoardNames returns the boards among boardIDs that the reader can read, by id.
func readableBoardNames(ctx context.Context, db querier, readerID string, boardIDs []string) (map[string]boardName, error) {
	readable := map[string]boardName{}
	rows, err := db.Query(ctx,
		`SELECT b.id, b.title, `+currentSlugSQL+` FROM boards b
		 WHERE b.id = ANY($2::uuid[]) AND `+boardRoleAtLeastSQL("b.id", "$1::uuid", roleReader), viewerOrNil(readerID), boardIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var name boardName
		if err := rows.Scan(&id, &name.title, &name.slug); err != nil {
			return nil, err
		}
		readable[id] = name
	}
	return readable, rows.Err()
}

// nameBoardOrForget gives the board data[prefix+"_board_id"] its current slug and title when the
// reader can read it, and otherwise removes the board's id and the other keys that only make
// sense with it.
func nameBoardOrForget(data map[string]any, prefix string, readable map[string]boardName, otherKeys []string) {
	id, _ := data[prefix+"_board_id"].(string)
	if board, isReadable := readable[id]; isReadable {
		data[prefix+"_slug"] = board.slug
		data[prefix+"_board_title"] = board.title
		return
	}
	delete(data, prefix+"_board_id")
	for _, key := range otherKeys {
		delete(data, key)
	}
}
