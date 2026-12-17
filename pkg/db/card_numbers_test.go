package db_test

import (
	"context"
	"slices"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/db"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

var cardNumbersMigration = migrationVersion("card_numbers_board_slugs")

// TestCardNumbersMigrationNumbersExistingBoardsAndCards seeds boards and cards of the release
// before card numbers, migrates and checks the slugs (initials, a digit for a taken one, the
// fallbacks for odd titles) and the numbers (per board, in creation order, counter behind them),
// then rolls back.
func TestCardNumbersMigrationNumbersExistingBoardsAndCards(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewUnmigrated(t)
	if err := db.MigrateTo(ctx, pool, cardNumbersMigration-1); err != nil {
		t.Fatal(err)
	}

	var owner string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email, name, password_hash) VALUES ('ada@example.com', 'ada', 'x') RETURNING id`).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	titles := []string{"Lanes Tasks", "Lemon Tea", "Ünï", "日本語", "x", "Planning", "Roadmap 2027 for the next quarter of the year"}
	boardIDs := map[string]string{}
	for i, title := range titles {
		var boardID string
		err := pool.QueryRow(ctx,
			`INSERT INTO boards (title, owner_user_id, created_by, created_at) VALUES ($1, $2, $2, now() + make_interval(secs => $3)) RETURNING id`,
			title, owner, i).Scan(&boardID)
		if err != nil {
			t.Fatal(err)
		}
		boardIDs[title] = boardID
	}
	var list string
	if err := pool.QueryRow(ctx, `INSERT INTO lists (board_id, title, position) VALUES ($1, 'Todo', 1) RETURNING id`, boardIDs["Planning"]).Scan(&list); err != nil {
		t.Fatal(err)
	}
	for i, title := range []string{"second", "first", "third"} {
		mustExec(t, pool, `INSERT INTO cards (list_id, board_id, title, position, created_at) VALUES ($1, $2, $3, 1, now() + make_interval(secs => $4))`,
			list, boardIDs["Planning"], title, []int{2, 1, 3}[i])
	}

	if err := db.MigrateTo(ctx, pool, cardNumbersMigration); err != nil {
		t.Fatal(err)
	}

	wantSlugs := map[string]string{
		"Lanes Tasks": "LT", "Lemon Tea": "LT1", "Ünï": "N1", "日本語": "B1", "x": "X1", "Planning": "PL",
		"Roadmap 2027 for the next quarter of the year": "RFTNQ",
	}
	for title, want := range wantSlugs {
		var slug string
		err := pool.QueryRow(ctx, `SELECT slug FROM board_slugs WHERE board_id = $1 AND is_current`, boardIDs[title]).Scan(&slug)
		if err != nil || slug != want {
			t.Errorf("slug of %q: %q, %v; want %q", title, slug, err, want)
		}
	}

	rows, err := pool.Query(ctx, `SELECT title, number FROM cards ORDER BY number`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var order []string
	for rows.Next() {
		var title string
		var number int
		if err := rows.Scan(&title, &number); err != nil {
			t.Fatal(err)
		}
		order = append(order, title)
	}
	if !slices.Equal(order, []string{"first", "second", "third"}) {
		t.Errorf("numbered by creation time: %v", order)
	}
	var planningCounter, emptyCounter int
	pool.QueryRow(ctx, `SELECT next_card_number FROM boards WHERE id = $1`, boardIDs["Planning"]).Scan(&planningCounter)
	pool.QueryRow(ctx, `SELECT next_card_number FROM boards WHERE id = $1`, boardIDs["x"]).Scan(&emptyCounter)
	if planningCounter != 4 || emptyCounter != 1 {
		t.Errorf("counters: %d and %d, want 4 and 1", planningCounter, emptyCounter)
	}

	if err := db.MigrateTo(ctx, pool, cardNumbersMigration-1); err != nil {
		t.Fatalf("rollback: %v", err)
	}
}
