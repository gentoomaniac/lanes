package db_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

// A SQL function of this shape is not inlined and is planned again at every call site of every
// statement, which cost the event streams a millisecond per access check (migration 74).
func TestBoardAccessLevelKeepsItsPlan(t *testing.T) {
	pool := dbtest.New(t)

	var language string
	err := pool.QueryRow(context.Background(),
		`SELECT l.lanname FROM pg_proc p JOIN pg_language l ON l.oid = p.prolang WHERE p.proname = 'board_access_level'`).Scan(&language)
	if err != nil || language != "plpgsql" {
		t.Fatalf("board_access_level is %q (err %v), want plpgsql", language, err)
	}
}

// boardLevels runs a query of (board id, level) rows into a map.
func boardLevels(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) map[string]int {
	t.Helper()
	rows, err := pool.Query(context.Background(), sql, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	levels := map[string]int{}
	for rows.Next() {
		var id string
		var level int
		if err := rows.Scan(&id, &level); err != nil {
			t.Fatal(err)
		}
		if _, twice := levels[id]; twice {
			t.Errorf("board %s listed twice", id)
		}
		levels[id] = level
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return levels
}

// TestAccessibleBoardsAnswersWhatBoardAccessLevelAnswers builds every source of access (owner,
// owning team with each team role, explicit editor and viewer, member team with both roles,
// instance and world visibility, several sources on one board) on boards of every kind and
// state, and checks for each user (a bot, a deactivated account, an instance admin and a
// logged-out visitor included) and each minimum level that accessible_boards returns exactly
// the boards and levels that board_access_level gives when it is asked of every board.
func TestAccessibleBoardsAnswersWhatBoardAccessLevelAnswers(t *testing.T) {
	pool := dbtest.New(t)

	users := map[string]*string{"visitor": nil}
	for _, name := range []string{"ada", "bob", "cy", "dee", "eve", "fay", "gus", "nobody"} {
		id := insertUser(t, pool, name)
		users[name] = &id
	}
	addUser := func(name, column string) {
		id := insertID(t, pool, `INSERT INTO users (email, name, password_hash, `+column+`) VALUES ($1, $2, 'x', true) RETURNING id`, name+"@example.com", name)
		users[name] = &id
	}
	// A bot belongs to a person and cannot own a board or lead a team, only be a member.
	bot := insertID(t, pool, `INSERT INTO users (email, name, password_hash, is_bot, bot_owner_user_id) VALUES ('bot@example.com', 'bot', 'x', true, $1) RETURNING id`, *users["ada"])
	users["bot"] = &bot
	addUser("gone", "deactivated")
	addUser("root", "is_admin")

	crew := insertID(t, pool, `INSERT INTO teams (name) VALUES ('Crew') RETURNING id`)
	guests := insertID(t, pool, `INSERT INTO teams (name) VALUES ('Guests') RETURNING id`)
	mustExec(t, pool, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'owner'), ($1, $3, 'admin'), ($1, $4, 'member'), ($1, $5, 'member')`,
		crew, *users["ada"], *users["bob"], *users["cy"], *users["bot"])
	mustExec(t, pool, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'member'), ($1, $3, 'member'), ($1, $4, 'admin')`,
		guests, *users["cy"], *users["dee"], *users["gone"])

	personal := func(owner, visibility string) string {
		return insertID(t, pool, `INSERT INTO boards (title, owner_user_id, created_by, visibility) VALUES ('b', $1, $1, $2) RETURNING id`, *users[owner], visibility)
	}
	teamBoard := func(team, visibility string) string {
		return insertID(t, pool, `INSERT INTO boards (title, owner_team_id, visibility) VALUES ('t', $1, $2) RETURNING id`, team, visibility)
	}
	for _, visibility := range []string{"members", "instance", "world"} {
		personal("ada", visibility)
		teamBoard(crew, visibility)
	}
	archived := personal("eve", "instance")
	mustExec(t, pool, `UPDATE boards SET archived = true WHERE id = $1`, archived)
	template := personal("eve", "world")
	mustExec(t, pool, `UPDATE boards SET is_template = true WHERE id = $1`, template)
	personal("gone", "instance")
	insertInbox(t, pool, *users["ada"])
	insertInbox(t, pool, *users["bob"])

	direct := personal("fay", "members")
	mustExec(t, pool, `INSERT INTO board_members (board_id, user_id, role) VALUES ($1, $2, 'editor'), ($1, $3, 'viewer'), ($1, $4, 'viewer'), ($1, $5, 'editor')`,
		direct, *users["dee"], *users["eve"], *users["bot"], *users["gone"])
	viaTeams := personal("gus", "instance")
	mustExec(t, pool, `INSERT INTO board_member_teams (board_id, team_id, role) VALUES ($1, $2, 'viewer'), ($1, $3, 'editor')`, viaTeams, crew, guests)
	mixed := teamBoard(guests, "world")
	mustExec(t, pool, `INSERT INTO board_members (board_id, user_id, role) VALUES ($1, $2, 'viewer'), ($1, $3, 'editor')`, mixed, *users["cy"], *users["ada"])
	mustExec(t, pool, `INSERT INTO board_member_teams (board_id, team_id, role) VALUES ($1, $2, 'viewer')`, mixed, crew)

	seen := map[int]bool{}
	for name, user := range users {
		for minLevel := 1; minLevel <= 4; minLevel++ {
			want := boardLevels(t, pool, `SELECT id::text, board_access_level(id, $1) FROM boards WHERE board_access_level(id, $1) >= $2`, user, minLevel)
			got := boardLevels(t, pool, `SELECT board_id::text, level FROM accessible_boards($1, $2)`, user, minLevel)
			if len(got) != len(want) {
				t.Errorf("user %s, level %d: %d boards, want %d", name, minLevel, len(got), len(want))
			}
			for id, level := range want {
				seen[level] = true
				if got[id] != level {
					t.Errorf("user %s, level %d, board %s: level %d, want %d", name, minLevel, id, got[id], level)
				}
			}
		}
	}
	for _, level := range []int{1, 2, 3, 4} {
		if !seen[level] {
			t.Errorf("the fixture never gives level %d, so the comparison does not cover it", level)
		}
	}
}
