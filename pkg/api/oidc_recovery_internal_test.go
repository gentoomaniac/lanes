package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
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

	// What the callback does: it reads the user of the identity, locks that row, and reads the
	// identity again under the lock.
	claims := oidcClaims{Subject: "sub", Email: "a@example.com", EmailVerified: true}
	loginErr := make(chan error, 1)
	go func() {
		var plannedUserID string
		plan := func() (txPlan, error) {
			var err error
			plannedUserID, err = s.oidcUserToLock(ctx, pendingOIDCLogin{purpose: purposeLogin}, provider, claims)
			return txPlan{Users: rowLocks{plannedUserID: lockNoKeyUpdate}}, err
		}
		loginErr <- s.inTxReplanned(ctx, plan, func(tx pgx.Tx) error {
			_, err := s.userOfIdentity(ctx, tx, provider, claims, nil, plannedUserID)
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
	// The reset gave the account a password, so the address no longer links it: no session.
	if err := <-loginErr; !errors.Is(err, oidcLinkRequired) {
		t.Errorf("login after the identity was removed: %v, want oidcLinkRequired", err)
	}
}

// TestLogoutWaitsForALinkThatCheckedTheSession: the link of an identity checks that the session
// that started it is live. The session stays locked until the link commits, so a logout cannot
// delete it between the check and the insert and leave an identity that nobody confirmed.
func TestLogoutWaitsForALinkThatCheckedTheSession(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}
	ctx := t.Context()
	userID := insertReturningID(t, pool, `INSERT INTO users (email, name, password_hash) VALUES ('a@example.com', 'a', 'x') RETURNING id`)
	created, err := createSession(ctx, pool, userID, sessionOrigin{})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "/api/auth/oidc/callback", nil)
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: created.token})

	// The callback holds the user as its plan says, checks the session and inserts the identity.
	link, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer link.Rollback(ctx) //nolint:errcheck // no-op after commit
	if _, err := link.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE`, userID); err != nil {
		t.Fatal(err)
	}
	provider := providerSettings{ID: "oidc", Issuer: "issuer"}
	sessionID, err := currentSessionID(r, pool, userID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.linkIdentity(r, link, provider, oidcClaims{Subject: "sub"}, userID, sessionID, false); err != nil {
		t.Fatal(err)
	}

	logoutErr := make(chan error, 1)
	go func() {
		_, err := s.endSession(ctx, created.token)
		logoutErr <- err
	}()
	waitUntilBlocked(t, pool)
	if err := link.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-logoutErr; err != nil {
		t.Fatal(err)
	}
	var identities, sessions int
	err = pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM external_identities), (SELECT count(*) FROM sessions)`).Scan(&identities, &sessions)
	if err != nil || identities != 1 || sessions != 0 {
		t.Errorf("identities %d, sessions %d, error %v: want the link made while the session lived, then the logout", identities, sessions, err)
	}
}
