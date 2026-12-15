// Package dbtest gives integration tests a fresh, migrated database.
package dbtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gentoomaniac/lanes/pkg/db"
)

// New is NewUnmigrated with all migrations applied.
func New(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := NewUnmigrated(t)
	if err := db.Migrate(context.Background(), pool); err != nil {
		t.Fatal(err)
	}
	return pool
}

// NewUnmigrated creates an empty database on the server named by TEST_DATABASE_URL and returns
// a pool for it. The test is skipped when the variable is unset. The database is dropped when
// the test ends.
func NewUnmigrated(t *testing.T) *pgxpool.Pool {
	t.Helper()
	serverURL := os.Getenv("TEST_DATABASE_URL")
	if serverURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()

	admin, err := pgxpool.New(ctx, serverURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)

	suffix := make([]byte, 6)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatal(err)
	}
	name := "lanes_test_" + hex.EncodeToString(suffix)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)")
	})

	testURL, err := url.Parse(serverURL)
	if err != nil {
		t.Fatal(err)
	}
	testURL.Path = "/" + name
	pool, err := pgxpool.New(ctx, testURL.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}
