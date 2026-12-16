package db_test

import (
	"context"
	"strings"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/db"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

var userNameLengthMigration = migrationVersion("user_name_length")

// TestUserNameLengthMigrationCutsLongNames seeds names as the release before left them (any
// length), migrates and checks that long ones are cut to 100 characters and the others stay.
func TestUserNameLengthMigrationCutsLongNames(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewUnmigrated(t)
	if err := db.MigrateTo(ctx, pool, userNameLengthMigration-1); err != nil {
		t.Fatal(err)
	}
	seed := map[string]string{
		"long@example.com":   strings.Repeat("é", 300),
		"spaces@example.com": strings.Repeat("a", 99) + " " + strings.Repeat("b", 50),
		"blank@example.com":  strings.Repeat(" ", 150) + "x",
		"short@example.com":  "Ada",
		"edge@example.com":   strings.Repeat("e", 100),
	}
	for email, name := range seed {
		if _, err := pool.Exec(ctx, `INSERT INTO users (email, name, password_hash) VALUES ($1, $2, 'x')`, email, name); err != nil {
			t.Fatal(err)
		}
	}

	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}

	want := map[string]string{
		"long@example.com":   strings.Repeat("é", 100),
		"spaces@example.com": strings.Repeat("a", 99),
		"blank@example.com":  "User",
		"short@example.com":  "Ada",
		"edge@example.com":   strings.Repeat("e", 100),
	}
	for email, expected := range want {
		var got string
		if err := pool.QueryRow(ctx, `SELECT name FROM users WHERE email = $1`, email).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != expected {
			t.Errorf("%s: name %q, want %q", email, got, expected)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET name = repeat('x', 101)`); err == nil {
		t.Error("a name of 101 characters is accepted")
	}
}
