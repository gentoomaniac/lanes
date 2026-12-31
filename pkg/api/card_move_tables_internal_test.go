package api

import (
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

// tablesWithABoard says, for every table with a board_id column, what a move of a card between
// boards does about its rows: the table is the card or one of the card's own rows, which the move
// updates (or the card's rows hang on the card id and need nothing), or it is not about one card.
// A new table with a board_id fails the test below until it is named here: does its history
// belong to the board or to the card?
var tablesWithABoard = map[string]string{
	"activity":             "moved: UPDATE ... SET board_id for the card's rows, except card_left_board, which stay on the board the card left",
	"attachments":          "moved: UPDATE ... SET board_id, as for a card moved out of the inbox",
	"cards":                "the card itself",
	"card_number_aliases":  "written by the move: the old number of the card on the board it left",
	"board_slugs":          "the board's own",
	"board_members":        "the board's own",
	"board_member_teams":   "the board's own",
	"board_stars":          "the board's own",
	"board_visits":         "the board's own",
	"chat_channels":        "the board's own chat, not card history",
	"daily_summary_boards": "a user's choice of boards",
	"labels":               "the board's own: the card gets the target's labels by name",
	"link_previews":        "a per-board cache of URLs, not card history; the previews are queued again after the commit",
	"link_types":           "the board's own: links of a local type are converted or dropped before the move",
	"lists":                "the board's own",
	"trello_objects":       "the ids of an import of the board, not card history",
}

func TestEveryTableWithABoardIsNamedByTheCardMove(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	rows, err := pool.Query(t.Context(),
		`SELECT table_name FROM information_schema.columns
		 WHERE table_schema = 'public' AND column_name = 'board_id' AND table_name IN (SELECT table_name FROM information_schema.tables WHERE table_type = 'BASE TABLE')
		 ORDER BY table_name`)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		if _, isNamed := tablesWithABoard[table]; !isNamed {
			t.Errorf("table %s has a board_id: say in tablesWithABoard what a move of a card between boards does with its rows", table)
		}
	}
	for table := range tablesWithABoard {
		if !slices.Contains(tables, table) {
			t.Errorf("tablesWithABoard names %s, which has no board_id column", table)
		}
	}
}
