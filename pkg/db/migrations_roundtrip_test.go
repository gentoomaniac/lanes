package db_test

import (
	"cmp"
	"context"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gentoomaniac/lanes/pkg/db"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

// schemaDumpQuery lists everything the migrations shape, one text line each, so that two dumps
// compare as lists of strings. Column order is left out on purpose: a Down that re-adds a
// dropped column cannot put it back in its old place.
const schemaDumpQuery = `
SELECT 'column ' || table_name || '.' || column_name || ' ' || udt_name
       || coalesce('(' || character_maximum_length || ')', '')
       || ' ' || is_nullable || ' default ' || coalesce(column_default, '-')
       || ' generated ' || coalesce(generation_expression, '-')
       || ' identity ' || is_identity || ' ' || coalesce(identity_generation, '-')
FROM information_schema.columns WHERE table_schema = 'public'
UNION ALL
SELECT 'index ' || indexdef FROM pg_indexes WHERE schemaname = 'public'
UNION ALL
SELECT 'constraint ' || conrelid::regclass || ' ' || conname || ' ' || pg_get_constraintdef(oid)
FROM pg_constraint WHERE connamespace = 'public'::regnamespace
UNION ALL
SELECT 'function ' || pg_get_functiondef(oid)
FROM pg_proc WHERE pronamespace = 'public'::regnamespace
  AND NOT EXISTS (SELECT FROM pg_depend WHERE objid = pg_proc.oid AND deptype = 'e')
UNION ALL
SELECT 'trigger ' || pg_get_triggerdef(oid) || ' enabled ' || tgenabled::text
FROM pg_trigger WHERE NOT tgisinternal
UNION ALL
SELECT 'view ' || viewname || ' ' || definition FROM pg_views WHERE schemaname = 'public'
UNION ALL
SELECT 'sequence ' || sequencename FROM pg_sequences WHERE schemaname = 'public'
UNION ALL
SELECT 'enum ' || enumtypid::regtype || ' ' || enumlabel || ' ' || enumsortorder FROM pg_enum
UNION ALL
SELECT 'type ' || typname || ' ' || typtype::text FROM pg_type
WHERE typnamespace = 'public'::regnamespace AND typtype IN ('e', 'd')
UNION ALL
SELECT 'extension ' || extname FROM pg_extension
ORDER BY 1`

var migrationFileName = regexp.MustCompile(`^(\d+)_(.*)\.sql$`)

// migrationVersion returns the version of the migration file with the name, without number and
// extension (00014_board_ownership.sql is "board_ownership"), so that a test does not repeat
// a number that a new migration in between could make wrong.
func migrationVersion(name string) int64 {
	for _, file := range migrationFiles() {
		if file.name == name {
			return file.version
		}
	}
	panic("no migration named " + name)
}

type migrationFile struct {
	version int64
	name    string
}

// migrationFiles lists the migration files in ascending order of their version. The numbering
// has a gap (see docs/design.md), so tests read the versions from the files.
func migrationFiles() []migrationFile {
	entries, err := os.ReadDir("migrations")
	if err != nil {
		panic(err)
	}
	var files []migrationFile
	for _, entry := range entries {
		if match := migrationFileName.FindStringSubmatch(entry.Name()); match != nil {
			version, err := strconv.ParseInt(match[1], 10, 64)
			if err != nil {
				panic(err)
			}
			files = append(files, migrationFile{version, match[2]})
		}
	}
	slices.SortFunc(files, func(a, b migrationFile) int { return cmp.Compare(a.version, b.version) })
	return files
}

// dumpSchema returns the schema as lines, without goose's own bookkeeping table.
func dumpSchema(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	rows, err := pool.Query(context.Background(), schemaDumpQuery)
	if err != nil {
		t.Fatal(err)
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(lines, func(line string) bool { return strings.Contains(line, "goose_db_version") })
}

// requireSameSchema fails with the lines that only one of the two dumps has.
func requireSameSchema(t *testing.T, want, got []string, when string) {
	t.Helper()
	var diff []string
	for _, line := range want {
		if !slices.Contains(got, line) {
			diff = append(diff, "- "+line)
		}
	}
	for _, line := range got {
		if !slices.Contains(want, line) {
			diff = append(diff, "+ "+line)
		}
	}
	if len(diff) > 0 {
		t.Errorf("schema differs %s:\n%s", when, strings.Join(diff, "\n"))
	}
}

// TestMigrationsRollBackAndForward: on an empty database the migrations are applied one by one
// and the schema is recorded after each. Rolling them back one by one must bring back the schema
// of the version below, and applying them again must bring back the recorded schemas, so each
// Down is the exact inverse of its Up.
func TestMigrationsRollBackAndForward(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewUnmigrated(t)
	var versions []int64
	for _, file := range migrationFiles() {
		versions = append(versions, file.version)
	}

	// schemas[i] is the schema with the first i migrations applied.
	schemas := [][]string{dumpSchema(t, pool)}
	for _, version := range versions {
		if err := db.MigrateTo(ctx, pool, version); err != nil {
			t.Fatalf("apply migration %d: %v", version, err)
		}
		schemas = append(schemas, dumpSchema(t, pool))
	}

	for i := len(versions) - 1; i >= 0; i-- {
		below := int64(0)
		if i > 0 {
			below = versions[i-1]
		}
		if err := db.RollbackTo(ctx, pool, below); err != nil {
			t.Fatalf("roll back migration %d: %v", versions[i], err)
		}
		requireSameSchema(t, schemas[i], dumpSchema(t, pool), "after rolling back migration "+strconv.FormatInt(versions[i], 10))
	}

	for i, version := range versions {
		if err := db.MigrateTo(ctx, pool, version); err != nil {
			t.Fatalf("apply migration %d again: %v", version, err)
		}
		requireSameSchema(t, schemas[i+1], dumpSchema(t, pool), "after applying migration "+strconv.FormatInt(version, 10)+" again")
	}
}
