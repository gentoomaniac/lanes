package db_test

import (
	"context"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gentoomaniac/lanes/pkg/db"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

var (
	automationPlacementMigration = migrationVersion("automation_placement")
	automationRulesMigration     = migrationVersion("automation_rules")
)

// seededAutomation names the rows of seedAutomation.
type seededAutomation struct{ userID, listID, targetID, labelID string }

// seedAutomation makes a board with a list that has a rule of a label, a copy and a move action,
// as the releases before the migration under test stored them: with placements from the
// migration of the placement on, which is the only difference.
func seedAutomation(t *testing.T, pool *pgxpool.Pool, hasPlacement bool) seededAutomation {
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
	if hasPlacement {
		mustExec(t, pool, `INSERT INTO list_automation_actions (list_id, position, kind, target_list_id, placement) VALUES ($1, 2, 'copy', $2, 'top'), ($1, 3, 'move', $2, 'bottom')`, seeded.listID, seeded.targetID)
	} else {
		mustExec(t, pool, `INSERT INTO list_automation_actions (list_id, position, kind, target_list_id) VALUES ($1, 2, 'copy', $2), ($1, 3, 'move', $2)`, seeded.listID, seeded.targetID)
	}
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
	seeded := seedAutomation(t, pool, false)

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

	if err := db.RollbackTo(ctx, pool, automationPlacementMigration-1); err != nil {
		t.Fatalf("rollback: %v", err)
	}
}

// TestAutomationRulesMigrationMakesTheRuleOfAListItsFirstAndKeepsOneOnRollback seeds a rule as the
// release with one rule per list stored it, migrates, adds rules, then rolls back and checks
// that the list keeps its first rule by position that has actions.
func TestAutomationRulesMigrationMakesTheRuleOfAListItsFirstAndKeepsOneOnRollback(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewUnmigrated(t)
	if err := db.MigrateTo(ctx, pool, automationRulesMigration-1); err != nil {
		t.Fatal(err)
	}
	seeded := seedAutomation(t, pool, true)

	if err := db.MigrateTo(ctx, pool, automationRulesMigration); err != nil {
		t.Fatal(err)
	}
	var ruleID string
	var position int
	if err := pool.QueryRow(ctx, `SELECT id, position FROM list_automations WHERE list_id = $1`, seeded.listID).Scan(&ruleID, &position); err != nil || position != 0 {
		t.Fatalf("the rule became the list's first: %q at %d, %v", ruleID, position, err)
	}
	if got := actionsOfRule(t, pool, ruleID); !slices.Equal(got, []string{"add_label -", "copy top", "move bottom"}) {
		t.Errorf("the actions are those of the rule, in order: %v", got)
	}

	// More rules, with gaps in the positions: an empty one in front and one with an action behind.
	var empty, late string
	mustExec(t, pool, `UPDATE list_automations SET position = 5 WHERE id = $1`, ruleID)
	if err := pool.QueryRow(ctx, `INSERT INTO list_automations (list_id, position, set_by) VALUES ($1, 1, $2) RETURNING id`, seeded.listID, seeded.userID).Scan(&empty); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO list_automations (list_id, position, set_by) VALUES ($1, 7, $2) RETURNING id`, seeded.listID, seeded.userID).Scan(&late); err != nil {
		t.Fatal(err)
	}
	mustExec(t, pool, `INSERT INTO list_automation_actions (rule_id, position, kind, marker) VALUES ($1, 0, 'set_marker', '✅')`, late)
	// The positions swap in one statement: the unique constraint is checked at its end.
	mustExec(t, pool, `UPDATE list_automations SET position = 12 - position WHERE id IN ($1, $2)`, ruleID, late)

	if err := db.RollbackTo(ctx, pool, automationRulesMigration-1); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	// The rule with the marker is now first of those that have actions; the empty rule is not kept.
	rows, err := pool.Query(ctx, `SELECT list_id || ' ' || kind FROM list_automation_actions`)
	if err != nil {
		t.Fatal(err)
	}
	kept, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{seeded.listID + " set_marker"}; !slices.Equal(kept, want) {
		t.Errorf("the list keeps its first rule with actions and nothing of the others: %v, want %v", kept, want)
	}
	var rules int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM list_automations`).Scan(&rules); err != nil || rules != 1 {
		t.Errorf("one rule per list again: %d, %v", rules, err)
	}
}

// actionsOfRule lists the kinds and placements of the rule's actions in order.
func actionsOfRule(t *testing.T, pool *pgxpool.Pool, ruleID string) []string {
	t.Helper()
	rows, err := pool.Query(context.Background(),
		`SELECT kind || ' ' || coalesce(placement, '-') FROM list_automation_actions WHERE rule_id = $1 ORDER BY position`, ruleID)
	if err != nil {
		t.Fatal(err)
	}
	actions, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return actions
}
