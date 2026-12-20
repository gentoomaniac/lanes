// Package db opens the connection pool and applies the embedded schema migrations.
package db

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/rs/zerolog/log"
)

//go:embed migrations/*.sql
var migrations embed.FS

const (
	connectRetryDelay = 2 * time.Second
	connectTimeout    = 2 * time.Minute
	// minPoolConns is the least size of the pool when the URL sets none. pgx's default is the
	// number of CPUs (at least 4), which on a small box let one slow query hold up every other
	// request (docs/load-test.md, "Scale target" in docs/design.md).
	minPoolConns = 10
)

// poolMaxConnsSetting finds pool_max_conns as a parameter of a URL or a key=value string, not as
// part of a password.
var poolMaxConnsSetting = regexp.MustCompile(`(^|[?&\s])pool_max_conns\s*=`)

// poolConfig parses the URL. Without pool_max_conns in it, the pool gets at least minPoolConns
// connections.
func poolConfig(url string) (*pgxpool.Config, error) {
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	if !poolMaxConnsSetting.MatchString(url) {
		config.MaxConns = max(config.MaxConns, minPoolConns)
	}
	return config, nil
}

// Connect opens a pool and waits for the database to answer, so the server can start before
// Postgres is ready (as in a pod where all containers start at once).
func Connect(ctx context.Context, url string) (*pgxpool.Pool, error) {
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()

	config, err := poolConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("open database pool: %w", err)
	}
	for {
		err = pool.Ping(ctx)
		if err == nil {
			return pool, nil
		}
		log.Warn().Err(err).Msg("database not reachable yet, retrying")
		select {
		case <-ctx.Done():
			pool.Close()
			return nil, fmt.Errorf("database not reachable: %w", err)
		case <-time.After(connectRetryDelay):
		}
	}
}

// Migrate applies all pending migrations.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	return MigrateTo(ctx, pool, goose.MaxVersion)
}

// newProvider returns the goose provider for the embedded migrations. The caller closes the
// returned *sql.DB, which does not close the pool.
func newProvider(pool *pgxpool.Pool) (*goose.Provider, *sql.DB, error) {
	sub, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return nil, nil, err
	}
	sqlDB := stdlib.OpenDBFromPool(pool)
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, sub)
	if err != nil {
		sqlDB.Close()
		return nil, nil, fmt.Errorf("create migration provider: %w", err)
	}
	return provider, sqlDB, nil
}

// RollbackTo undoes the applied migrations above the version, newest first.
func RollbackTo(ctx context.Context, pool *pgxpool.Pool, version int64) error {
	provider, sqlDB, err := newProvider(pool)
	if err != nil {
		return err
	}
	defer sqlDB.Close()

	if _, err := provider.DownTo(ctx, version); err != nil {
		return fmt.Errorf("roll back migrations: %w", err)
	}
	return nil
}

// MigrateTo applies the pending migrations up to and including the version, so that a test can
// seed a database as an older release left it before it applies the next migration.
func MigrateTo(ctx context.Context, pool *pgxpool.Pool, version int64) error {
	provider, sqlDB, err := newProvider(pool)
	if err != nil {
		return err
	}
	defer sqlDB.Close()

	results, err := provider.UpTo(ctx, version)
	if err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	for _, result := range results {
		log.Info().Str("migration", result.Source.Path).Msg("applied migration")
	}
	return nil
}
