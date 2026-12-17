package db_test

import (
	"context"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/db"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

var automationNeedsReviewMigration = migrationVersion("automation_needs_review")

// TestAutomationNeedsReviewMigrationFlagsOnlyPausedRowsOfTeamBoards checks that what is paused when
// automation becomes the team's stays paused: team-board rows whose last saver is deactivated or no
// editor are flagged, those of active editors are not, and personal boards are not touched (they
// are paused by the same test at run time).
func TestAutomationNeedsReviewMigrationFlagsOnlyPausedRowsOfTeamBoards(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewUnmigrated(t)
	if err := db.MigrateTo(ctx, pool, automationNeedsReviewMigration-1); err != nil {
		t.Fatal(err)
	}
	owner := insertUser(t, pool, "owner")
	editor := insertUser(t, pool, "editor")
	viewer := insertUser(t, pool, "viewer")
	gone := insertUser(t, pool, "gone")
	teamMember := insertUser(t, pool, "teammember")
	mustExec(t, pool, `UPDATE users SET deactivated = true WHERE id = $1`, gone)
	team := insertID(t, pool, `INSERT INTO teams (name) VALUES ('Crew') RETURNING id`)
	mustExec(t, pool, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'owner'), ($1, $3, 'member')`, team, owner, teamMember)
	teamBoard := insertID(t, pool, `INSERT INTO boards (title, owner_team_id, created_by) VALUES ('Team', $1, $2) RETURNING id`, team, owner)
	personalBoard := insertID(t, pool, `INSERT INTO boards (title, owner_user_id, created_by) VALUES ('Mine', $1, $1) RETURNING id`, owner)
	mustExec(t, pool, `INSERT INTO board_members (board_id, user_id, role) VALUES ($1, $2, 'editor'), ($1, $3, 'viewer'), ($4, $2, 'editor'), ($4, $3, 'viewer')`,
		teamBoard, editor, viewer, personalBoard)

	// One list per author, on each board, with a rule and a clean-up of that author.
	flagged := map[string]bool{}
	seed := func(board, name, author string, wantFlagged bool) {
		list := insertID(t, pool, `INSERT INTO lists (board_id, title, position) VALUES ($1, $2, (SELECT count(*) FROM lists WHERE board_id = $1)) RETURNING id`, board, name)
		mustExec(t, pool, `INSERT INTO list_automations (list_id, position, created_by, updated_by) VALUES ($1, 0, $2, $2)`, list, author)
		mustExec(t, pool, `INSERT INTO list_cleanups (list_id, created_by, updated_by, condition, days, action) VALUES ($1, $2, $2, 'in_list', 30, 'archive')`, list, author)
		flagged[list] = wantFlagged
	}
	seed(teamBoard, "editor", editor, false)
	seed(teamBoard, "team member", teamMember, false)
	seed(teamBoard, "viewer", viewer, true)
	seed(teamBoard, "deactivated", gone, true)
	seed(teamBoard, "no longer on the board", insertUser(t, pool, "stranger"), true)
	seed(personalBoard, "personal viewer", viewer, false)
	seed(personalBoard, "personal deactivated", gone, false)

	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	for list, want := range flagged {
		for _, table := range []string{"list_automations", "list_cleanups"} {
			var got bool
			if err := pool.QueryRow(ctx, `SELECT needs_review FROM `+table+` WHERE list_id = $1`, list).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != want {
				var title string
				_ = pool.QueryRow(ctx, `SELECT title FROM lists WHERE id = $1`, list).Scan(&title)
				t.Errorf("%s of %q: needs_review %v, want %v", table, title, got, want)
			}
		}
	}

	if err := db.RollbackTo(ctx, pool, automationNeedsReviewMigration-1); err != nil {
		t.Fatalf("rollback: %v", err)
	}
}
