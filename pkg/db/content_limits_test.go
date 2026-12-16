package db_test

import (
	"context"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/db"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

var contentLimitsMigration = migrationVersion("content_limits")

// TestContentLimitsCutLongValuesAndThenRefuseThem: a board stored before the limits existed
// keeps its other data and gets its over-long text cut; afterwards the database refuses new ones.
func TestContentLimitsCutLongValuesAndThenRefuseThem(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.New(t)
	if err := db.RollbackTo(ctx, pool, contentLimitsMigration-1); err != nil {
		t.Fatal(err)
	}

	var team, board, list, card string
	if err := pool.QueryRow(ctx, `INSERT INTO teams (name) VALUES ('Crew') RETURNING id`).Scan(&team); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO boards (title, owner_team_id) VALUES (repeat('é', 600), $1) RETURNING id`, team).Scan(&board); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO lists (board_id, title, position) VALUES ($1, 'List', 1) RETURNING id`, board).Scan(&list); err != nil {
		t.Fatal(err)
	}
	err := pool.QueryRow(ctx,
		`INSERT INTO cards (list_id, board_id, title, description, position) VALUES ($1, $2, repeat('x', 600), repeat('y', 70000), 1) RETURNING id`,
		list, board).Scan(&card)
	if err != nil {
		t.Fatal(err)
	}

	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}

	var boardTitle, cardTitle, description string
	err = pool.QueryRow(ctx, `SELECT b.title, c.title, c.description FROM boards b JOIN cards c ON c.board_id = b.id WHERE c.id = $1`, card).
		Scan(&boardTitle, &cardTitle, &description)
	if err != nil {
		t.Fatal(err)
	}
	if len([]rune(boardTitle)) != 512 || len(cardTitle) != 512 || len(description) != 65536 {
		t.Fatalf("lengths after the migration: %d, %d, %d", len([]rune(boardTitle)), len(cardTitle), len(description))
	}
	if _, err := pool.Exec(ctx, `UPDATE cards SET title = repeat('x', 513) WHERE id = $1`, card); err == nil {
		t.Fatal("the database accepted a title over the limit")
	}
}
