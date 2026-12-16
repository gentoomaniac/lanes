package db_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gentoomaniac/lanes/pkg/db"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

var boardOwnershipMigration = migrationVersion("board_ownership")

func mustExec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func mustScan(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) []any {
	t.Helper()
	var out [3]any
	err := pool.QueryRow(context.Background(), sql, args...).Scan(&out[0], &out[1], &out[2])
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return out[:]
}

// TestBoardOwnershipMigrationConvertsOldBoards seeds a database as the release before board
// ownership left it, applies the migration and checks owners, visibilities and roles.
func TestBoardOwnershipMigrationConvertsOldBoards(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewUnmigrated(t)
	if err := db.MigrateTo(ctx, pool, boardOwnershipMigration-1); err != nil {
		t.Fatal(err)
	}

	user := map[string]string{}
	for _, name := range []string{"ada", "bob", "cy", "dee"} {
		var id string
		err := pool.QueryRow(ctx,
			`INSERT INTO users (email, name, password_hash) VALUES ($1, $2, 'x') RETURNING id`, name+"@example.com", name).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		user[name] = id
	}
	var team string
	if err := pool.QueryRow(ctx, `INSERT INTO teams (name) VALUES ('Crew') RETURNING id`).Scan(&team); err != nil {
		t.Fatal(err)
	}
	mustExec(t, pool, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'owner'), ($1, $3, 'member')`, team, user["ada"], user["bob"])

	board := map[string]string{}
	for _, b := range []struct {
		name       string
		team       *string
		owner      string
		visibility string
	}{
		{"personal", nil, "ada", "private"},
		{"team visible", &team, "ada", "team"},
		{"team private", &team, "bob", "private"},
		{"public", nil, "cy", "public"},
	} {
		var id string
		err := pool.QueryRow(ctx,
			`INSERT INTO boards (title, team_id, owner_id, visibility) VALUES ($1, $2, $3, $4) RETURNING id`,
			b.name, b.team, user[b.owner], b.visibility).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		board[b.name] = id
	}
	for _, m := range []struct{ board, user, role string }{
		{"personal", "ada", "admin"},
		{"personal", "bob", "observer"},
		{"personal", "cy", "member"},
		{"team visible", "ada", "admin"},
		{"team visible", "dee", "member"},
		{"public", "cy", "admin"},
	} {
		mustExec(t, pool, `INSERT INTO board_members (board_id, user_id, role) VALUES ($1, $2, $3)`, board[m.board], user[m.user], m.role)
	}

	if err := db.MigrateTo(ctx, pool, boardOwnershipMigration); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	for name, want := range map[string]struct {
		ownerUser, ownerTeam, createdBy, visibility string
	}{
		"personal":     {user["ada"], "", user["ada"], "members"},
		"team visible": {"", team, user["ada"], "members"},
		"team private": {"", team, user["bob"], "members"},
		"public":       {user["cy"], "", user["cy"], "world"},
	} {
		got := mustScan(t, pool,
			`SELECT coalesce(owner_user_id::text, ''), coalesce(owner_team_id::text, ''), created_by::text || ' ' || visibility
			 FROM boards WHERE id = $1`, board[name])
		if got[0] != want.ownerUser || got[1] != want.ownerTeam || got[2] != want.createdBy+" "+want.visibility {
			t.Errorf("board %q: owner user %v, owner team %v, creator and visibility %v; want %+v", name, got[0], got[1], got[2], want)
		}
	}

	roles := map[string]string{}
	rows, err := pool.Query(ctx, `SELECT board_id::text || user_id::text, role FROM board_members`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var key, role string
		if err := rows.Scan(&key, &role); err != nil {
			t.Fatal(err)
		}
		roles[key] = role
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	wantRoles := map[string]string{
		// The owner of a personal board has no row any more; admin and member became editor, observer viewer.
		board["personal"] + user["bob"]:     "viewer",
		board["personal"] + user["cy"]:      "editor",
		board["team visible"] + user["ada"]: "editor",
		board["team visible"] + user["dee"]: "editor",
		board["public"] + user["cy"]:        "",
		board["personal"] + user["ada"]:     "",
	}
	for key, want := range wantRoles {
		if roles[key] != want {
			t.Errorf("member row %s: %q, want %q", key, roles[key], want)
		}
	}
	if len(roles) != 4 {
		t.Errorf("%d member rows, want 4: %v", len(roles), roles)
	}

	// What the old rules allowed, the access function still allows.
	for _, c := range []struct {
		board, user string
		want        int
	}{
		{"personal", "ada", 4},
		{"personal", "bob", 2},
		{"personal", "cy", 3},
		{"personal", "dee", 0},
		{"team visible", "ada", 4},
		{"team visible", "bob", 3},
		{"team visible", "dee", 3},
		{"team visible", "cy", 0},
		{"team private", "ada", 4},
		{"team private", "bob", 3},
		{"public", "cy", 4},
		{"public", "dee", 1},
	} {
		var level int
		if err := pool.QueryRow(ctx, `SELECT board_access_level($1, $2)`, board[c.board], user[c.user]).Scan(&level); err != nil {
			t.Fatal(err)
		}
		if level != c.want {
			t.Errorf("%s on %q: level %d, want %d", c.user, c.board, level, c.want)
		}
	}
}
