package trelloimport_test

import (
	"context"
	"os"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
	"github.com/gentoomaniac/lanes/pkg/trelloimport"
)

func TestFailedImportLeavesNothingBehind(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.New(t)
	var importerID string
	err := pool.QueryRow(ctx,
		`INSERT INTO users (email, name, password_hash) VALUES ('ada@example.com', 'Ada', 'x') RETURNING id`).Scan(&importerID)
	if err != nil {
		t.Fatal(err)
	}

	file, err := os.Open("../../testdata/trello/board.json")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	export, err := trelloimport.Parse(file)
	if err != nil {
		t.Fatal(err)
	}
	plan := trelloimport.BuildPlan(export, nil, importerID)
	// A member that does not exist in the last card fails after everything else is written.
	lastList := plan.Lists[len(plan.Lists)-1]
	lastList.Cards[0].MemberIDs = []string{"00000000-0000-4000-8000-000000000000"}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = trelloimport.Import(ctx, tx, plan, trelloimport.Target{CreatedBy: importerID, Visibility: "members"})
	if err == nil {
		t.Fatal("want the import to fail")
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	for _, table := range []string{"boards", "lists", "cards", "labels", "comments", "activity"} {
		var rows int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM `+table).Scan(&rows); err != nil || rows != 0 {
			t.Errorf("%s: %d rows left, %v", table, rows, err)
		}
	}
}

func TestImportStoresPlanAsPlanned(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.New(t)
	var importerID string
	err := pool.QueryRow(ctx,
		`INSERT INTO users (email, name, password_hash) VALUES ('ada@example.com', 'Ada', 'x') RETURNING id`).Scan(&importerID)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Open("../../testdata/trello/board.json")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	export, err := trelloimport.Parse(file)
	if err != nil {
		t.Fatal(err)
	}
	plan := trelloimport.BuildPlan(export, nil, importerID)

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := trelloimport.Import(ctx, tx, plan, trelloimport.Target{CreatedBy: importerID, Visibility: "members"}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	var archivedLists, archivedCards, items, doneItems int
	err = pool.QueryRow(ctx,
		`SELECT (SELECT count(*) FROM lists WHERE archived), (SELECT count(*) FROM cards WHERE archived),
		        (SELECT count(*) FROM checklist_items), (SELECT count(*) FROM checklist_items WHERE done)`).
		Scan(&archivedLists, &archivedCards, &items, &doneItems)
	if err != nil || archivedLists != 1 || archivedCards != 1 || items != 4 || doneItems != 2 {
		t.Fatalf("archived lists %d, cards %d, items %d, done %d, %v", archivedLists, archivedCards, items, doneItems, err)
	}
}
