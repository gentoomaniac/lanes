package api_test

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// waitForLockWait returns once a transaction of the test database waits for a row lock.
func waitForLockWait(t *testing.T, e *env) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	for {
		var waiting bool
		err := e.pool.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("no transaction waits for a lock")
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// A transfer by A to T, with T's id below A's, against the change of an admin that locks T and
// then A (patchUser locks the admins and its target in id order). The transfer must wait for T
// before it holds anything of A: otherwise it holds A, waits for T, the admin holds T and waits
// for A, a deadlock. The test plays the admin with the locks of patchUser, step by step.
func TestTransferWaitsForLowerUsersBeforeHoldingTheActor(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	first, second := e.register("ada"), e.register("bob")
	lower, higher := first, second
	if lower.id > higher.id {
		lower, higher = higher, lower
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE users SET is_admin = true WHERE id = $1`, higher.id); err != nil {
		t.Fatal(err)
	}
	boardID := createBoard(higher, obj{"title": "Roadmap"})

	admin, err := e.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Rollback(t.Context()) //nolint:errcheck // no-op after commit
	if _, err := admin.Exec(t.Context(), `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, lower.id); err != nil {
		t.Fatal(err)
	}

	transferred := make(chan int)
	go func() {
		transferred <- higher.do("POST", "/api/boards/"+boardID+"/transfer", obj{"user_id": lower.id}, nil)
	}()
	waitForLockWait(t, e)

	// The transfer waits for the admin's row of T. It holds nothing of A's row meanwhile, so the
	// admin's next lock is granted at once.
	if _, err := admin.Exec(t.Context(), `SELECT 1 FROM users WHERE id = $1 FOR UPDATE NOWAIT`, higher.id); err != nil {
		t.Fatalf("the transfer holds the actor's row while it waits for a lower user: %v", err)
	}
	if err := admin.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if status := <-transferred; status != http.StatusOK {
		t.Fatalf("transfer: status %d", status)
	}
}
