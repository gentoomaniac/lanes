package db_test

import (
	"context"
	"strings"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/db"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

// TestRollbackLabelsABoardWithoutCreator: a team board whose creator and all members are gone
// has nobody to be labelled with as the old owner_id. The rollback uses the oldest active
// instance admin, who gets no access from it, and stops with a clear message when there is none.
func TestRollbackLabelsABoardWithoutCreator(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.New(t)

	var maker, admin, team, board string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email, name, password_hash) VALUES ('maker@example.com', 'maker', 'x') RETURNING id`).Scan(&maker); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO teams (name) VALUES ('Crew') RETURNING id`).Scan(&team); err != nil {
		t.Fatal(err)
	}
	mustExec(t, pool, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'owner')`, team, maker)
	if err := pool.QueryRow(ctx, `INSERT INTO boards (title, owner_team_id, created_by) VALUES ('Orphan', $1, $2) RETURNING id`, team, maker).Scan(&board); err != nil {
		t.Fatal(err)
	}
	// The creator, who was the team's only member, is deleted: the board stays, unlabelled.
	mustExec(t, pool, `DELETE FROM users WHERE id = $1`, maker)

	err := db.RollbackTo(ctx, pool, boardOwnershipMigration-1)
	if err == nil || !strings.Contains(err.Error(), `the board "Orphan"`) {
		t.Fatalf("rollback without anybody to label the board with: %v", err)
	}

	if err := pool.QueryRow(ctx, `INSERT INTO users (email, name, password_hash, is_admin) VALUES ('admin@example.com', 'admin', 'x', true) RETURNING id`).Scan(&admin); err != nil {
		t.Fatal(err)
	}
	if err := db.RollbackTo(ctx, pool, boardOwnershipMigration-1); err != nil {
		t.Fatalf("rollback with an instance admin: %v", err)
	}
	var owner string
	var rows int
	if err := pool.QueryRow(ctx, `SELECT owner_id FROM boards WHERE id = $1`, board).Scan(&owner); err != nil || owner != admin {
		t.Errorf("the board is labelled with %q, want the instance admin %q (%v)", owner, admin, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM board_members WHERE board_id = $1`, board).Scan(&rows); err != nil || rows != 0 {
		t.Errorf("the label gave %d people access (%v)", rows, err)
	}
}
