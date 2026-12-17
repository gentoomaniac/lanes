package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/db"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

var cardListEnteredMigration = migrationVersion("card_list_entered_at")

// TestCardListEnteredMigrationBackfillsWhenOpenCardsEnteredTheirList seeds cards the releases
// before the migration had, with the activity entries that put them into their list, and checks
// the time each gets; then it checks that the triggers and the rollback work.
func TestCardListEnteredMigrationBackfillsWhenOpenCardsEnteredTheirList(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewUnmigrated(t)
	if err := db.MigrateTo(ctx, pool, cardListEnteredMigration-1); err != nil {
		t.Fatal(err)
	}

	day := func(n int) time.Time { return time.Date(2026, 1, n, 12, 0, 0, 0, time.UTC) }
	user := insertUser(t, pool, "ada")
	board := insertID(t, pool, `INSERT INTO boards (title, owner_user_id, created_by) VALUES ('Board', $1, $1) RETURNING id`, user)
	first := insertID(t, pool, `INSERT INTO lists (board_id, title, position) VALUES ($1, 'First', 1) RETURNING id`, board)
	second := insertID(t, pool, `INSERT INTO lists (board_id, title, position) VALUES ($1, 'Second', 2) RETURNING id`, board)
	newCard := func(title string, archived bool) string {
		return insertID(t, pool,
			`INSERT INTO cards (list_id, board_id, number, title, position, archived, created_at)
			 VALUES ($1, $2, (SELECT count(*) + 1 FROM cards), $3, 1, $4, $5) RETURNING id`,
			first, board, title, archived, day(1))
	}
	activity := func(card, kind string, at time.Time, data string) {
		mustExec(t, pool, `INSERT INTO activity (board_id, card_id, user_id, kind, data, created_at) VALUES ($1, $2, $3, $4, $5::jsonb, $6)`,
			board, card, user, kind, data, at)
	}

	created := newCard("created", false)
	movedTwice := newCard("moved twice", false)
	activity(movedTwice, "card_moved", day(3), `{"to_list_id": "`+second+`"}`)
	activity(movedTwice, "card_moved", day(5), `{"to_list_id": "`+first+`"}`)
	activity(movedTwice, "card_moved", day(4), `{"to_list_id": "`+second+`"}`)
	restored := newCard("restored", false)
	activity(restored, "card_restored", day(6), `{}`)
	fromInbox := newCard("from the inbox", false)
	activity(fromInbox, "card_added_from_inbox", day(7), `{}`)
	movedAfterRestore := newCard("moved after a restore", false)
	activity(movedAfterRestore, "card_restored", day(8), `{}`)
	activity(movedAfterRestore, "card_moved", day(9), `{"to_list_id": "`+first+`"}`)
	restoredAfterMove := newCard("restored after a move", false)
	activity(restoredAfterMove, "card_moved", day(9), `{"to_list_id": "`+first+`"}`)
	activity(restoredAfterMove, "card_restored", day(10), `{}`)

	// A board that was restored: the latest restore in the audit log counts, an archive and an older
	// restore do not, and a card entered later than the restore keeps its own time.
	restoredBoard := insertID(t, pool, `INSERT INTO boards (title, owner_user_id, created_by) VALUES ('Restored', $1, $1) RETURNING id`, user)
	restoredList := insertID(t, pool, `INSERT INTO lists (board_id, title, position) VALUES ($1, 'List', 1) RETURNING id`, restoredBoard)
	cardOfRestoredBoard := func(title string, number int) string {
		return insertID(t, pool,
			`INSERT INTO cards (list_id, board_id, number, title, position, created_at) VALUES ($1, $2, $3, $4, 1, $5) RETURNING id`,
			restoredList, restoredBoard, number, title, day(1))
	}
	boardRestored := cardOfRestoredBoard("exposed by a board restore", 1)
	movedAfterBoardRestore := cardOfRestoredBoard("moved after a board restore", 2)
	activity2 := func(card, kind string, at time.Time, data string) {
		mustExec(t, pool, `INSERT INTO activity (board_id, card_id, user_id, kind, data, created_at) VALUES ($1, $2, $3, $4, $5::jsonb, $6)`,
			restoredBoard, card, user, kind, data, at)
	}
	activity2(movedAfterBoardRestore, "card_moved", day(14), `{"to_list_id": "`+restoredList+`"}`)
	for _, entry := range []struct {
		kind string
		at   time.Time
	}{{"board.restored", day(11)}, {"board.restored", day(2)}, {"board.archived", day(12)}} {
		mustExec(t, pool, `INSERT INTO audit_log (at, actor_kind, kind, target_type, target_id) VALUES ($1, 'person', $2, 'board', $3)`, entry.at, entry.kind, restoredBoard)
	}
	archived := newCard("archived", true)
	activity(archived, "card_restored", day(8), `{}`)

	if err := db.MigrateTo(ctx, pool, cardListEnteredMigration); err != nil {
		t.Fatal(err)
	}

	enteredAt := func(card string) time.Time {
		var at time.Time
		if err := pool.QueryRow(ctx, `SELECT list_entered_at FROM cards WHERE id = $1`, card).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	for _, want := range []struct {
		name string
		card string
		at   time.Time
	}{
		{"a card created in its list", created, day(1)},
		{"a card that was moved into its list last", movedTwice, day(5)},
		{"a restored card", restored, day(6)},
		{"a card from an inbox", fromInbox, day(7)},
		{"a card moved after its restore", movedAfterRestore, day(9)},
		{"a card restored after its move", restoredAfterMove, day(10)},
		{"a card that a board restore showed again", boardRestored, day(11)},
		{"a card moved after the board restore", movedAfterBoardRestore, day(14)},
	} {
		if got := enteredAt(want.card); !got.Equal(want.at) {
			t.Errorf("%s entered at %v, want %v", want.name, got, want.at)
		}
	}
	if got := enteredAt(archived); time.Since(got) > time.Hour {
		t.Errorf("an archived card is not backfilled, it starts when it is restored: %v", got)
	}

	// The triggers work on the migrated rows.
	mustExec(t, pool, `UPDATE cards SET position = 2, archived = false, list_id = list_id WHERE id = $1`, created)
	if got := enteredAt(created); !got.Equal(day(1)) {
		t.Errorf("a write that changes no list or state keeps the time: %v", got)
	}
	mustExec(t, pool, `UPDATE cards SET list_id = $2 WHERE id = $1`, created, second)
	if got := enteredAt(created); time.Since(got) > time.Hour {
		t.Errorf("moving to another list restarts the clock: %v", got)
	}

	if err := db.RollbackTo(ctx, pool, cardListEnteredMigration-1); err != nil {
		t.Fatalf("rollback: %v", err)
	}
}
