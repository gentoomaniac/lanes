package db_test

import (
	"context"
	"strings"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/db"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

var colorShapesMigration = migrationVersion("color_shapes")

// TestColorShapesMigrationReplacesBadValuesAndThenRefusesThem seeds oversized colours as the
// release before allowed them, migrates and checks that they got safe defaults, valid ones stay and
// the database refuses new bad ones.
func TestColorShapesMigrationReplacesBadValuesAndThenRefusesThem(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewUnmigrated(t)
	if err := db.MigrateTo(ctx, pool, colorShapesMigration-1); err != nil {
		t.Fatal(err)
	}
	huge := strings.Repeat("x", 5000)
	var board, list, user string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email, name, password_hash, avatar_color) VALUES ('a@example.com', 'Ada', 'x', $1) RETURNING id`, huge).Scan(&user); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO boards (title, owner_user_id, background) VALUES ('B', $1, $2) RETURNING id`, user, "color:"+huge).Scan(&board); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO lists (board_id, title, position) VALUES ($1, 'L', 1) RETURNING id`, board).Scan(&list); err != nil {
		t.Fatal(err)
	}
	for _, color := range []string{huge, "red", "#A1b2c3"} {
		if _, err := pool.Exec(ctx, `INSERT INTO labels (board_id, color) VALUES ($1, $2)`, board, color); err != nil {
			t.Fatal(err)
		}
	}
	for _, cover := range []string{huge, "blue"} {
		if _, err := pool.Exec(ctx, `INSERT INTO cards (list_id, board_id, title, position, cover_color) VALUES ($1, $2, 'c', 1, $3)`, list, board, cover); err != nil {
			t.Fatal(err)
		}
	}

	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}

	var labels, covers, avatar, background string
	err := pool.QueryRow(ctx, `SELECT
		(SELECT string_agg(color, ' ' ORDER BY color) FROM labels),
		(SELECT string_agg(coalesce(cover_color, '-'), ' ' ORDER BY coalesce(cover_color, '-') COLLATE "C") FROM cards),
		(SELECT avatar_color FROM users WHERE id = $1),
		(SELECT background FROM boards WHERE id = $2)`, user, board).Scan(&labels, &covers, &avatar, &background)
	if err != nil {
		t.Fatal(err)
	}
	if labels != "#A1b2c3 gray red" || covers != "- blue" || avatar != "#5c5878" || background != "color:#5c5878" {
		t.Fatalf("after the migration: labels %q, covers %q, avatar %q, background %q", labels, covers, avatar, background)
	}
	for _, statement := range []string{
		`UPDATE labels SET color = repeat('x', 25)`,
		`UPDATE cards SET cover_color = 'url(x)'`,
		`UPDATE users SET avatar_color = ''`,
		`UPDATE boards SET background = 'gradient:' || repeat('x', 25)`,
		`UPDATE users SET color_theme = repeat('x', 41)`,
	} {
		if _, err := pool.Exec(ctx, statement); err == nil {
			t.Fatalf("the database accepted %s", statement)
		}
	}
}
