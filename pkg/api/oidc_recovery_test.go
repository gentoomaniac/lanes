package api

import (
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

// waitUntilBlocked returns once a backend of the pool waits for a lock: the test then knows that
// the other transaction reached its lock, without guessing how long that takes.
func waitUntilBlocked(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var isBlocked bool
		err := pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND datname = current_database())`).Scan(&isBlocked)
		if err != nil {
			t.Fatal(err)
		}
		if isBlocked {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("no transaction ever waited for a lock")
}

// TestProviderLoginThatWaitedForARecoveryGetsNoSession: a login through a linked identity waits
// for the user row, which a password reset holds while it deletes the identity. The login must
// notice the identity is gone once it has the row, not log in with what it read before.
func TestProviderLoginThatWaitedForARecoveryGetsNoSession(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}
	ctx := t.Context()
	userID := insertReturningID(t, pool, `INSERT INTO users (email, name, password_hash) VALUES ('a@example.com', 'a', 'x') RETURNING id`)
	mustExec(t, pool, `INSERT INTO external_identities (provider, issuer, subject, user_id) VALUES ('google', 'issuer', 'sub', $1)`, userID)
	provider := providerSettings{ID: "google", Issuer: "issuer"}

	recovery, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer recovery.Rollback(ctx) //nolint:errcheck // no-op after commit
	if _, err := recovery.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, userID); err != nil {
		t.Fatal(err)
	}

	loginErr := make(chan error, 1)
	go func() {
		loginErr <- s.inTx(ctx, func(tx pgx.Tx) error {
			_, err := s.userOfIdentity(ctx, tx, provider, oidcClaims{Subject: "sub"}, nil)
			return err
		})
	}()
	waitUntilBlocked(t, pool)
	if _, err := recovery.Exec(ctx, `DELETE FROM external_identities WHERE user_id = $1`, userID); err != nil {
		t.Fatal(err)
	}
	if err := recovery.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-loginErr; !errors.Is(err, oidcFailed) {
		t.Errorf("login after the identity was removed: %v, want oidcFailed", err)
	}
}
