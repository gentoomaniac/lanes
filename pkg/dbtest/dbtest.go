// Package dbtest gives integration tests a fresh, migrated database.
//
// Migrating takes longer than the tests that follow, so the schema is migrated once per test
// binary into a template database, and every test clones that template. A package that uses New
// calls Run from its TestMain, which drops the template when the tests are done.
package dbtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gentoomaniac/lanes/pkg/db"
)

// maxConnsPerTest is the size of each test pool.
const maxConnsPerTest = 4

// The template database is made on first use; templateErr is what that attempt returned.
var (
	templateOnce sync.Once
	templateName string
	templateErr  error
	// runCalled is set by Run, so that New can tell when a package forgot it.
	runCalled bool
)

// Run is for TestMain: it runs the tests and drops the template database afterwards.
func Run(m *testing.M) {
	runCalled = true
	code := m.Run()
	if templateName != "" {
		if admin, err := pgxpool.New(context.Background(), os.Getenv("TEST_DATABASE_URL")); err == nil {
			_, _ = admin.Exec(context.Background(), "DROP DATABASE "+templateName+" WITH (FORCE)")
			admin.Close()
		}
	}
	os.Exit(code)
}

// New creates a database with all migrations applied, a clone of the template, and returns a
// pool for it. The test is skipped when TEST_DATABASE_URL is unset. The database is dropped when
// the test ends.
func New(t *testing.T) *pgxpool.Pool {
	t.Helper()
	serverURL := serverURL(t)
	if !runCalled {
		panic("dbtest.New needs TestMain to call dbtest.Run, which drops the template database")
	}
	templateOnce.Do(func() { templateName, templateErr = createTemplate(serverURL) })
	if templateErr != nil {
		t.Fatal(templateErr)
	}
	return create(t, serverURL, templateName)
}

// createTemplate migrates a new database that New clones.
func createTemplate(serverURL string) (string, error) {
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, serverURL)
	if err != nil {
		return "", err
	}
	defer admin.Close()
	dropStaleTemplates(ctx, admin)
	name, err := randomName(fmt.Sprintf("%s%d_", templatePrefix, time.Now().Unix()))
	if err != nil {
		return "", err
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		return "", err
	}
	pool, err := pgxpool.New(ctx, urlFor(serverURL, name))
	if err != nil {
		return name, err
	}
	// Postgres refuses to clone a database that has connections, so the pool is closed first.
	defer pool.Close()
	return name, db.Migrate(ctx, pool)
}

// templatePrefix starts the names of template databases, which go on with the Unix time of their
// creation (see dropStaleTemplates) and a random suffix.
const templatePrefix = "lanes_template_"

// staleTemplateAge is how old a template must be to count as left behind by a killed test run.
const staleTemplateAge = time.Hour

// dropStaleTemplates removes the templates of test runs that were killed before Run could drop
// theirs. Failures are ignored: the template of a run that is still going is not touched.
func dropStaleTemplates(ctx context.Context, admin *pgxpool.Pool) {
	rows, err := admin.Query(ctx, `SELECT datname FROM pg_database WHERE datname LIKE $1`, templatePrefix+"%")
	if err != nil {
		return
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return
	}
	for _, name := range names {
		created, _, _ := strings.Cut(strings.TrimPrefix(name, templatePrefix), "_")
		unix, err := strconv.ParseInt(created, 10, 64)
		if err == nil && time.Since(time.Unix(unix, 0)) > staleTemplateAge {
			_, _ = admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)")
		}
	}
}

// NewUnmigrated creates an empty database on the server named by TEST_DATABASE_URL and returns
// a pool for it. The test is skipped when the variable is unset. The database is dropped when
// the test ends.
func NewUnmigrated(t *testing.T) *pgxpool.Pool {
	t.Helper()
	return create(t, serverURL(t), "template0")
}

func serverURL(t *testing.T) string {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	return url
}

func randomName(prefix string) (string, error) {
	suffix := make([]byte, 6)
	if _, err := rand.Read(suffix); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(suffix), nil
}

func urlFor(serverURL, database string) string {
	u, err := url.Parse(serverURL)
	if err != nil {
		panic(err)
	}
	u.Path = "/" + database
	return u.String()
}

// create clones the template database into a new one that is dropped when the test ends.
func create(t *testing.T, serverURL, template string) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()

	admin, err := pgxpool.New(ctx, serverURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)

	name, err := randomName("lanes_test_")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name+" TEMPLATE "+template); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)")
	})

	config, err := pgxpool.ParseConfig(urlFor(serverURL, name))
	if err != nil {
		t.Fatal(err)
	}
	// Parallel tests each hold a pool, and the server allows 100 connections by default.
	config.MaxConns = maxConnsPerTest
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}
