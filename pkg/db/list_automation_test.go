package db_test

import (
	"context"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gentoomaniac/lanes/pkg/db"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

var automationPlacementMigration = migrationVersion("automation_placement")

// seededAutomation names the rows of seedAutomation.
type seededAutomation struct{ userID, listID, targetID, labelID string }

// seedAutomation makes a board with a list that has a rule of a label, a copy and a move action,
// as the releases before the migration under test stored them.
func seedAutomation(t *testing.T, pool *pgxpool.Pool) seededAutomation {
	t.Helper()
	ctx := context.Background()
	var seeded seededAutomation
	var boardID string
	scan := func(into *string, sql string, args ...any) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql, args...).Scan(into); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	scan(&seeded.userID, `INSERT INTO users (email, name, password_hash) VALUES ('ada@example.com', 'ada', 'x') RETURNING id`)
	scan(&boardID, `INSERT INTO boards (title, owner_user_id, created_by) VALUES ('Board', $1, $1) RETURNING id`, seeded.userID)
	scan(&seeded.listID, `INSERT INTO lists (board_id, title, position) VALUES ($1, 'Todo', 1) RETURNING id`, boardID)
	scan(&seeded.targetID, `INSERT INTO lists (board_id, title, position) VALUES ($1, 'Done', 2) RETURNING id`, boardID)
	scan(&seeded.labelID, `INSERT INTO labels (board_id, name, color) VALUES ($1, 'Urgent', 'red') RETURNING id`, boardID)
	mustExec(t, pool, `INSERT INTO list_automations (list_id, set_by) VALUES ($1, $2)`, seeded.listID, seeded.userID)
	mustExec(t, pool, `INSERT INTO list_automation_actions (list_id, position, kind, label_id) VALUES ($1, 1, 'add_label', $2)`, seeded.listID, seeded.labelID)
	mustExec(t, pool, `INSERT INTO list_automation_actions (list_id, position, kind, target_list_id) VALUES ($1, 2, 'copy', $2), ($1, 3, 'move', $2)`, seeded.listID, seeded.targetID)
	return seeded
}

// TestAutomationPlacementMigrationGivesMovesAndCopiesTheBottom seeds actions of the release
// before placement, migrates, checks that moves and copies went to the bottom as they did and
// that the CHECK refuses the combinations it names, then rolls back.
func TestAutomationPlacementMigrationGivesMovesAndCopiesTheBottom(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewUnmigrated(t)
	if err := db.MigrateTo(ctx, pool, automationPlacementMigration-1); err != nil {
		t.Fatal(err)
	}
	seeded := seedAutomation(t, pool)

	if err := db.MigrateTo(ctx, pool, automationPlacementMigration); err != nil {
		t.Fatal(err)
	}
	rows, err := pool.Query(ctx, `SELECT kind || ' ' || coalesce(placement, '-') FROM list_automation_actions ORDER BY position`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var action string
		if err := rows.Scan(&action); err != nil {
			t.Fatal(err)
		}
		got = append(got, action)
	}
	if want := []string{"add_label -", "copy bottom", "move bottom"}; !slices.Equal(got, want) {
		t.Errorf("placements: %v, want %v", got, want)
	}

	refused := []struct {
		name, sql string
		args      []any
	}{
		{"a move without placement", `INSERT INTO list_automation_actions (list_id, position, kind, target_list_id) VALUES ($1, 9, 'move', $2)`, []any{seeded.listID, seeded.targetID}},
		{"a label with placement", `INSERT INTO list_automation_actions (list_id, position, kind, label_id, placement) VALUES ($1, 9, 'add_label', $2, 'top')`, []any{seeded.listID, seeded.labelID}},
		{"a bad placement", `INSERT INTO list_automation_actions (list_id, position, kind, target_list_id, placement) VALUES ($1, 9, 'copy', $2, 'middle')`, []any{seeded.listID, seeded.targetID}},
	}
	for _, c := range refused {
		if _, err := pool.Exec(ctx, c.sql, c.args...); err == nil {
			t.Errorf("the database accepted %s", c.name)
		}
	}
	mustExec(t, pool, `INSERT INTO list_automation_actions (list_id, position, kind, target_list_id, placement) VALUES ($1, 9, 'copy', $2, 'top')`, seeded.listID, seeded.targetID)

	if err := db.MigrateTo(ctx, pool, automationPlacementMigration-1); err != nil {
		t.Fatalf("rollback: %v", err)
	}
}
