package db_test

import (
	"context"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/db"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

// TestBoardOwnershipRollbackKeepsEveryonesAccess builds boards in the new model, rolls the
// migration back, checks that nobody who had access to a board lost it in the old model (owners
// became admins, member teams' people got rows, team boards stay visible to their team), and
// migrates forward again to the same access levels.
func TestBoardOwnershipRollbackKeepsEveryonesAccess(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.New(t)

	user := map[string]string{}
	for _, name := range []string{"ada", "bob", "cy", "dee", "eve", "fay", "gus"} {
		var id string
		err := pool.QueryRow(ctx, `INSERT INTO users (email, name, password_hash) VALUES ($1, $2, 'x') RETURNING id`, name+"@example.com", name).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		user[name] = id
	}
	team := map[string]string{}
	for name, members := range map[string][][2]string{
		"crew":   {{"ada", "owner"}, {"bob", "member"}, {"gus", "admin"}},
		"guests": {{"dee", "member"}},
		"admins": {{"eve", "admin"}},
	} {
		var id string
		if err := pool.QueryRow(ctx, `INSERT INTO teams (name) VALUES ($1) RETURNING id`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		team[name] = id
		for _, m := range members {
			mustExec(t, pool, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, $3)`, id, user[m[0]], m[1])
		}
	}
	board := map[string]string{}
	for _, b := range []struct {
		name, ownerUser, ownerTeam, createdBy, visibility string
	}{
		{"personal", "ada", "", "ada", "members"},
		{"team", "", "crew", "fay", "members"}, // fay made it and has left the team
		{"transferred", "ada", "", "bob", "world"},
		{"admin team", "", "admins", "eve", "instance"},
	} {
		var ownerUser, ownerTeam *string
		if b.ownerUser != "" {
			ownerUser = ptr(user[b.ownerUser])
		}
		if b.ownerTeam != "" {
			ownerTeam = ptr(team[b.ownerTeam])
		}
		var id string
		err := pool.QueryRow(ctx,
			`INSERT INTO boards (title, owner_user_id, owner_team_id, created_by, visibility) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
			b.name, ownerUser, ownerTeam, user[b.createdBy], b.visibility).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		board[b.name] = id
	}
	for _, m := range []struct{ board, user, role string }{
		{"personal", "cy", "viewer"}, {"team", "eve", "editor"}, {"transferred", "bob", "editor"},
	} {
		mustExec(t, pool, `INSERT INTO board_members (board_id, user_id, role) VALUES ($1, $2, $3)`, board[m.board], user[m.user], m.role)
	}
	mustExec(t, pool, `INSERT INTO board_member_teams (board_id, team_id, role) VALUES ($1, $2, 'viewer'), ($3, $2, 'editor')`,
		board["team"], team["guests"], board["personal"])

	levels := func() map[string]int {
		got := map[string]int{}
		for b, boardID := range board {
			for u, userID := range user {
				var level int
				if err := pool.QueryRow(ctx, `SELECT board_access_level($1, $2)`, boardID, userID).Scan(&level); err != nil {
					t.Fatal(err)
				}
				got[b+"/"+u] = level
			}
		}
		return got
	}
	before := levels()

	// Deleting the creator of a team board keeps the board; the rollback labels it with a member.
	mustExec(t, pool, `DELETE FROM users WHERE id = $1`, user["fay"])
	var createdBy *string
	if err := pool.QueryRow(ctx, `SELECT created_by FROM boards WHERE id = $1`, board["team"]).Scan(&createdBy); err != nil || createdBy != nil {
		t.Fatalf("the team board after its creator was deleted: created_by %v, %v", createdBy, err)
	}

	if err := db.RollbackTo(ctx, pool, boardOwnershipMigration-1); err != nil {
		t.Fatalf("roll back: %v", err)
	}
	// The old rule: an explicit row, or on a team-visible board a team role (owners and admins
	// administer, members edit); public boards are read by everybody.
	for b, boardID := range board {
		for u, userID := range user {
			var role string
			err := pool.QueryRow(ctx,
				`SELECT coalesce(
				   (SELECT role FROM board_members WHERE board_id = $1 AND user_id = $2),
				   (SELECT CASE WHEN tm.role IN ('owner', 'admin') THEN 'admin' ELSE 'member' END
				    FROM boards b JOIN team_members tm ON tm.team_id = b.team_id AND tm.user_id = $2
				    WHERE b.id = $1 AND b.visibility = 'team'),
				   (SELECT 'observer' FROM boards WHERE id = $1 AND visibility = 'public'), '')`, boardID, userID).Scan(&role)
			if err != nil {
				t.Fatal(err)
			}
			switch level := before[b+"/"+u]; {
			case level >= 3 && role != "admin" && role != "member":
				t.Errorf("%s on %q was level %d and is %q after the rollback", u, b, level, role)
			case level >= 2 && role == "":
				t.Errorf("%s on %q was level %d and has no access after the rollback", u, b, level)
			case level == 4 && role == "observer":
				t.Errorf("%s owned %q and only reads it after the rollback", u, b)
			}
		}
	}
	// A creator who is not on the board gets nothing; a team admin who did not make it administers it.
	for _, c := range []struct{ user, role string }{{"fay", ""}, {"gus", "admin"}, {"bob", "member"}, {"ada", "admin"}} {
		var role string
		err := pool.QueryRow(ctx, `SELECT coalesce((SELECT role FROM board_members WHERE board_id = $1 AND user_id = $2), '')`,
			board["team"], user[c.user]).Scan(&role)
		if err != nil {
			t.Fatal(err)
		}
		// The old model derives the team's roles itself, so a row may be missing for those, but
		// never for somebody who needs one, and never present for the creator.
		if c.user == "fay" && role != "" {
			t.Errorf("the creator who left the team got the role %q on the team board", role)
		}
		if c.user == "gus" && role != c.role {
			t.Errorf("the team admin has the role %q on the team board, want %q", role, c.role)
		}
	}
	var adminRows int
	err := pool.QueryRow(ctx, `SELECT count(*) FROM board_members WHERE board_id = $1 AND user_id = $2 AND role = 'admin'`,
		board["personal"], user["ada"]).Scan(&adminRows)
	if err != nil || adminRows != 1 {
		t.Errorf("the owner of a personal board is not its admin after the rollback: %d rows (%v)", adminRows, err)
	}

	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate again: %v", err)
	}
	after := levels()
	for key, want := range before {
		// The old model has no instance visibility: that board became members-only.
		if want == 1 && key[:len("admin team")] == "admin team" {
			continue
		}
		if got := after[key]; got != want {
			t.Errorf("%s: level %d after rolling back and forward, was %d", key, got, want)
		}
	}
}

func ptr[T any](v T) *T { return &v }
