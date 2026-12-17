package db_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gentoomaniac/lanes/pkg/db"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

var personalInboxMigration = migrationVersion("personal_inbox")

func insertID(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&id); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return id
}

func insertUser(t *testing.T, pool *pgxpool.Pool, name string) string {
	t.Helper()
	return insertID(t, pool, `INSERT INTO users (email, name, password_hash) VALUES ($1, $2, 'x') RETURNING id`, name+"@example.com", name)
}

func insertInbox(t *testing.T, pool *pgxpool.Pool, owner string) string {
	t.Helper()
	return insertID(t, pool,
		`INSERT INTO boards (kind, title, owner_user_id, created_by, link_previews_enabled)
		 VALUES ('inbox', 'Inbox', $1, $1, false) RETURNING id`, owner)
}

func accessLevel(t *testing.T, pool *pgxpool.Pool, function, board string, user *string) int {
	t.Helper()
	var level int
	if err := pool.QueryRow(context.Background(), fmt.Sprintf(`SELECT %s($1, $2)`, function), board, user).Scan(&level); err != nil {
		t.Fatal(err)
	}
	return level
}

// TestInboxMigrationKeepsTheAccessOfBoards compares board_access_level before and after the
// migration for every board and user (and a logged-out visitor) of a database with every
// kind of access.
func TestInboxMigrationKeepsTheAccessOfBoards(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewUnmigrated(t)
	if err := db.MigrateTo(ctx, pool, personalInboxMigration-1); err != nil {
		t.Fatal(err)
	}

	users := map[string]*string{"visitor": nil}
	for _, name := range []string{"ada", "bob", "cy", "dee", "eve"} {
		id := insertUser(t, pool, name)
		users[name] = &id
	}
	team := insertID(t, pool, `INSERT INTO teams (name) VALUES ('Crew') RETURNING id`)
	mustExec(t, pool, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'owner'), ($1, $3, 'member')`, team, *users["ada"], *users["bob"])

	var boards []string
	for _, b := range []struct{ owner, team, visibility string }{
		{"ada", "", "members"}, {"ada", "", "instance"}, {"cy", "", "world"}, {"", team, "members"}, {"", team, "world"},
	} {
		if b.team == "" {
			boards = append(boards, insertID(t, pool,
				`INSERT INTO boards (title, owner_user_id, created_by, visibility) VALUES ('b', $1, $1, $2) RETURNING id`, *users[b.owner], b.visibility))
		} else {
			boards = append(boards, insertID(t, pool,
				`INSERT INTO boards (title, owner_team_id, visibility) VALUES ('t', $1, $2) RETURNING id`, b.team, b.visibility))
		}
	}
	mustExec(t, pool, `INSERT INTO board_members (board_id, user_id, role) VALUES ($1, $2, 'editor'), ($1, $3, 'viewer')`, boards[0], *users["cy"], *users["dee"])
	mustExec(t, pool, `INSERT INTO board_member_teams (board_id, team_id, role) VALUES ($1, $2, 'viewer')`, boards[2], team)

	type key struct{ board, user string }
	before := map[key]int{}
	for _, board := range boards {
		for name, user := range users {
			before[key{board, name}] = accessLevel(t, pool, "board_access_level", board, user)
		}
	}

	if err := db.MigrateTo(ctx, pool, personalInboxMigration); err != nil {
		t.Fatal(err)
	}
	for k, want := range before {
		if got := accessLevel(t, pool, "board_access_level", k.board, users[k.user]); got != want {
			t.Errorf("board %s, user %s: level %d after the migration, %d before", k.board, k.user, got, want)
		}
	}
}

func TestInboxIsClosedToEverybodyButItsOwnerAtTheDoor(t *testing.T) {
	pool := dbtest.New(t)
	owner, other := insertUser(t, pool, "ada"), insertUser(t, pool, "bob")
	admin := insertID(t, pool, `INSERT INTO users (email, name, password_hash, is_admin) VALUES ('root@example.com', 'root', 'x', true) RETURNING id`)
	inbox := insertInbox(t, pool, owner)

	for name, user := range map[string]*string{"owner": &owner, "other": &other, "admin": &admin, "visitor": nil} {
		if got := accessLevel(t, pool, "board_access_level", inbox, user); got != 0 {
			t.Errorf("%s: board_access_level %d on an inbox, want 0", name, got)
		}
	}
	for name, c := range map[string]struct {
		user *string
		want int
	}{"owner": {&owner, 3}, "other": {&other, 0}, "admin": {&admin, 0}, "visitor": {nil, 0}} {
		if got := accessLevel(t, pool, "inbox_access_level", inbox, c.user); got != c.want {
			t.Errorf("%s: inbox_access_level %d, want %d", name, got, c.want)
		}
	}

	board := insertID(t, pool, `INSERT INTO boards (title, owner_user_id, created_by) VALUES ('b', $1, $1) RETURNING id`, owner)
	if got := accessLevel(t, pool, "inbox_access_level", board, &owner); got != 0 {
		t.Errorf("inbox_access_level %d on an ordinary board, want 0", got)
	}
}

// TestRollingBackRefusesWhileAnInboxExists: the rollback would make inboxes ordinary boards that
// the database no longer keeps private, so it stops until there are none.
func TestRollingBackRefusesWhileAnInboxExists(t *testing.T) {
	pool := dbtest.New(t)
	owner := insertUser(t, pool, "ada")
	inbox := insertInbox(t, pool, owner)
	if err := db.RollbackTo(context.Background(), pool, personalInboxMigration-1); err == nil {
		t.Fatal("the rollback went on with an inbox")
	}
	if got := accessLevel(t, pool, "inbox_access_level", inbox, &owner); got != 3 {
		t.Errorf("the inbox after the refused rollback: level %d, want 3", got)
	}
	mustExec(t, pool, `DELETE FROM boards WHERE id = $1`, inbox)
	if err := db.RollbackTo(context.Background(), pool, personalInboxMigration-1); err != nil {
		t.Errorf("the rollback without an inbox: %v", err)
	}
}

func TestInboxHasNoChatChannel(t *testing.T) {
	pool := dbtest.New(t)
	owner := insertUser(t, pool, "ada")
	inbox := insertInbox(t, pool, owner)
	board := insertID(t, pool, `INSERT INTO boards (title, owner_user_id, created_by) VALUES ('b', $1, $1) RETURNING id`, owner)

	for board, want := range map[string]int{inbox: 0, board: 1} {
		var channels int
		if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM chat_channels WHERE board_id = $1`, board).Scan(&channels); err != nil {
			t.Fatal(err)
		}
		if channels != want {
			t.Errorf("board %s has %d chat channels, want %d", board, channels, want)
		}
	}
}

// TestDatabaseRefusesASharedInbox: the shapes that would make an inbox readable by somebody else
// fail in the database, whatever the Go code does.
func TestDatabaseRefusesASharedInbox(t *testing.T) {
	pool := dbtest.New(t)
	owner, other := insertUser(t, pool, "ada"), insertUser(t, pool, "bob")
	team := insertID(t, pool, `INSERT INTO teams (name) VALUES ('Crew') RETURNING id`)
	bot := insertID(t, pool,
		`INSERT INTO users (email, name, password_hash, is_bot, bot_owner_user_id) VALUES ('bot@example.com', 'bot', 'x', true, $1) RETURNING id`, owner)
	inbox := insertInbox(t, pool, owner)
	board := insertID(t, pool, `INSERT INTO boards (title, owner_user_id, created_by) VALUES ('b', $1, $1) RETURNING id`, owner)

	for name, c := range map[string]struct {
		sql  string
		args []any
	}{
		"member":              {`INSERT INTO board_members (board_id, user_id, role) VALUES ($1, $2, 'editor')`, []any{inbox, other}},
		"team member":         {`INSERT INTO board_member_teams (board_id, team_id, role) VALUES ($1, $2, 'viewer')`, []any{inbox, team}},
		"visibility":          {`UPDATE boards SET visibility = 'world' WHERE id = $1`, []any{inbox}},
		"owner":               {`UPDATE boards SET owner_user_id = $2 WHERE id = $1`, []any{inbox, other}},
		"owner team":          {`UPDATE boards SET owner_user_id = NULL, owner_team_id = $2 WHERE id = $1`, []any{inbox, team}},
		"template":            {`UPDATE boards SET is_template = true WHERE id = $1`, []any{inbox}},
		"link previews":       {`UPDATE boards SET link_previews_enabled = true WHERE id = $1`, []any{inbox}},
		"activity of editors": {`UPDATE boards SET activity_editors = false WHERE id = $1`, []any{inbox}},
		"kind of an inbox":    {`UPDATE boards SET kind = 'board' WHERE id = $1`, []any{inbox}},
		"kind of a board":     {`UPDATE boards SET kind = 'inbox', link_previews_enabled = false WHERE id = $1`, []any{board}},
		"second inbox":        {`INSERT INTO boards (kind, title, owner_user_id, link_previews_enabled) VALUES ('inbox', 'Inbox', $1, false)`, []any{owner}},
		"bot owner":           {`INSERT INTO boards (kind, title, owner_user_id, link_previews_enabled) VALUES ('inbox', 'Inbox', $1, false)`, []any{bot}},
		"shared at creation":  {`INSERT INTO boards (kind, title, owner_user_id, link_previews_enabled, visibility) VALUES ('inbox', 'Inbox', $1, false, 'instance')`, []any{other}},
		"team inbox":          {`INSERT INTO boards (kind, title, owner_team_id, link_previews_enabled) VALUES ('inbox', 'Inbox', $1, false)`, []any{team}},
		"unknown kind":        {`INSERT INTO boards (kind, title, owner_user_id) VALUES ('shared', 'x', $1)`, []any{owner}},
	} {
		if _, err := pool.Exec(context.Background(), c.sql, c.args...); err == nil {
			t.Errorf("%s: %s was accepted", name, c.sql)
		}
	}
}
