package db_test

import (
	"context"
	"testing"

	"github.com/gentoomaniac/trello/pkg/db"
	"github.com/gentoomaniac/trello/pkg/dbtest"
)

func TestMigrateIsRepeatable(t *testing.T) {
	pool := dbtest.New(t)

	if err := db.Migrate(context.Background(), pool); err != nil {
		t.Fatalf("second migrate: %v", err)
	}

	var tables int
	err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM information_schema.tables
		 WHERE table_schema = 'public' AND table_name IN ('users', 'cards', 'activity')`).Scan(&tables)
	if err != nil || tables != 3 {
		t.Fatalf("expected schema tables, got %d (err %v)", tables, err)
	}
}
