package db_test

import (
	"context"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/db"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

var automationAuthorsMigration = migrationVersion("automation_authors")

// TestAutomationAuthorsMigrationRenamesSetByAndBackfillsCreatedBy seeds a rule and a clean-up as
// the releases before the migration wrote them, and checks that the last saver is kept as
// updated_by and also the first one, that the constraints and indexes follow the names, and that
// the rollback gives the old shape back.
func TestAutomationAuthorsMigrationRenamesSetByAndBackfillsCreatedBy(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewUnmigrated(t)
	if err := db.MigrateTo(ctx, pool, automationAuthorsMigration-1); err != nil {
		t.Fatal(err)
	}
	user := insertUser(t, pool, "ada")
	board := insertID(t, pool, `INSERT INTO boards (title, owner_user_id, created_by) VALUES ('Board', $1, $1) RETURNING id`, user)
	list := insertID(t, pool, `INSERT INTO lists (board_id, title, position) VALUES ($1, 'List', 1) RETURNING id`, board)
	otherList := insertID(t, pool, `INSERT INTO lists (board_id, title, position) VALUES ($1, 'Other', 2) RETURNING id`, board)
	rule := insertID(t, pool, `INSERT INTO list_automations (list_id, position, set_by) VALUES ($1, 0, $2) RETURNING id`, list, user)
	mustExec(t, pool, `INSERT INTO list_cleanups (list_id, set_by, condition, days, action) VALUES ($1, $2, 'in_list', 30, 'archive')`, otherList, user)

	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var createdBy, updatedBy string
	if err := pool.QueryRow(ctx, `SELECT created_by, updated_by FROM list_automations WHERE id = $1`, rule).Scan(&createdBy, &updatedBy); err != nil {
		t.Fatal(err)
	}
	if createdBy != user || updatedBy != user {
		t.Errorf("rule: created_by %s, updated_by %s, want both %s", createdBy, updatedBy, user)
	}
	if err := pool.QueryRow(ctx, `SELECT created_by, updated_by FROM list_cleanups WHERE list_id = $1`, otherList).Scan(&createdBy, &updatedBy); err != nil {
		t.Fatal(err)
	}
	if createdBy != user || updatedBy != user {
		t.Errorf("clean-up: created_by %s, updated_by %s, want both %s", createdBy, updatedBy, user)
	}
	for _, name := range []string{
		"list_automations_created_by_fkey", "list_automations_updated_by_fkey", "list_cleanups_created_by_fkey", "list_cleanups_updated_by_fkey",
		"list_automations_updated_by_idx", "list_cleanups_updated_by_idx",
	} {
		var count int
		err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM pg_constraint WHERE conname = $1) + (SELECT count(*) FROM pg_indexes WHERE indexname = $1)`, name).Scan(&count)
		if err != nil || count != 1 {
			t.Errorf("%s: %d found, %v", name, count, err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO list_automations (list_id, position, created_by, updated_by) VALUES ($1, 5, NULL, $2)`, list, user); err == nil {
		t.Error("created_by accepts NULL")
	}

	if err := db.RollbackTo(ctx, pool, automationAuthorsMigration-1); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	var setBy string
	if err := pool.QueryRow(ctx, `SELECT set_by FROM list_cleanups WHERE list_id = $1`, otherList).Scan(&setBy); err != nil || setBy != user {
		t.Errorf("after the rollback set_by is %q, %v", setBy, err)
	}
}
