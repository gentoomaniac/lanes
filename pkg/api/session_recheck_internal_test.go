package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

// sessionRequestCtx is the context of a request that a user's session cookie authenticated.
func sessionRequestCtx(ctx context.Context, u *user, secret string) context.Context {
	auth := authResult{user: u, sessionSecretHash: hashToken(secret)}
	return withAccessLog(context.WithValue(ctx, authContextKey{}, auth))
}

// TestWritesCheckTheSessionAgainInTheirTransaction: the session is checked before the body is
// read, so a logout, a password reset or the expiry that happens meanwhile must stop the write.
func TestWritesCheckTheSessionAgainInTheirTransaction(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}
	ctx := t.Context()

	userID := insertReturningID(t, pool, `INSERT INTO users (email, name, password_hash) VALUES ('a@example.com', 'a', 'x') RETURNING id`)
	me := &user{ID: userID}
	const secret = "session-secret"

	for _, c := range []struct {
		name, change string
		wantStatus   int
	}{
		{"untouched", `SELECT 1`, 0},
		{"logged out or reset", `DELETE FROM sessions`, http.StatusUnauthorized},
		{"expired", `UPDATE sessions SET expires_at = now() - interval '1 second'`, http.StatusUnauthorized},
		{"belongs to another user", `UPDATE sessions SET user_id = (SELECT id FROM users WHERE email <> 'a@example.com')`, http.StatusUnauthorized},
		{"secret rotated, old one in its grace", `UPDATE sessions SET prev_secret_hash = token_hash, prev_valid_until = now() + interval '1 minute', token_hash = '\x01'`, 0},
		{"secret rotated, grace over", `UPDATE sessions SET prev_secret_hash = token_hash, prev_valid_until = now() - interval '1 minute', token_hash = '\x01'`, http.StatusUnauthorized},
		{"forced to change the password", `UPDATE users SET must_change_password = true`, http.StatusForbidden},
	} {
		mustExec(t, pool, `DELETE FROM sessions`)
		mustExec(t, pool, `UPDATE users SET must_change_password = false`)
		mustExec(t, pool, `INSERT INTO users (email, name, password_hash) VALUES ('b@example.com', 'b', 'x') ON CONFLICT DO NOTHING`)
		mustExec(t, pool, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, now() + interval '1 hour')`, hashToken(secret), userID)
		requestCtx := sessionRequestCtx(ctx, me, secret)
		mustExec(t, pool, c.change)

		ran := false
		err := s.inTx(requestCtx, func(pgx.Tx) error {
			ran = true
			return nil
		})
		var apiErr *apiError
		gotStatus := 0
		if errors.As(err, &apiErr) {
			gotStatus = apiErr.status
		}
		if gotStatus != c.wantStatus || ran != (c.wantStatus == 0) {
			t.Errorf("%s: error %v, status %d (want %d), write ran: %v", c.name, err, gotStatus, c.wantStatus, ran)
		}
	}
}

// TestSessionLookupHonoursTheGraceOfARotatedSecret: the lookup of every request (sessionAuth) and
// of the ping (hasSession) finds a session by its current secret, and by the previous one only
// within the grace.
func TestSessionLookupHonoursTheGraceOfARotatedSecret(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}
	userID := insertReturningID(t, pool, `INSERT INTO users (email, name, password_hash) VALUES ('a@example.com', 'a', 'x') RETURNING id`)
	const secret = "session-secret"
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: secret})

	for _, c := range []struct {
		name, change string
		wantFound    bool
	}{
		{"current secret", `SELECT 1`, true},
		{"expired", `UPDATE sessions SET expires_at = now() - interval '1 second'`, false},
		{"previous secret in its grace", `UPDATE sessions SET prev_secret_hash = token_hash, prev_valid_until = now() + interval '1 minute', token_hash = '\x01'`, true},
		{"previous secret, grace over", `UPDATE sessions SET prev_secret_hash = token_hash, prev_valid_until = now() - interval '1 minute', token_hash = '\x01'`, false},
		{"no such secret", `UPDATE sessions SET token_hash = '\x01'`, false},
	} {
		mustExec(t, pool, `DELETE FROM sessions`)
		mustExec(t, pool, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, now() + interval '1 hour')`, hashToken(secret), userID)
		mustExec(t, pool, c.change)

		auth, err := s.sessionAuth(request)
		hasLiveSession, hasErr := hasSession(request, pool, userID)
		if err != nil || hasErr != nil {
			t.Fatalf("%s: %v, %v", c.name, err, hasErr)
		}
		if (auth.user != nil) != c.wantFound || hasLiveSession != c.wantFound {
			t.Errorf("%s: sessionAuth found a user: %v, hasSession: %v, want %v", c.name, auth.user != nil, hasLiveSession, c.wantFound)
		}
	}
}

// TestResetBetweenAuthenticationAndBodyStopsTheWrite: patching a comment authorizes first and
// reads the body afterwards; a session that is deleted in between must get 401 and change nothing.
func TestResetBetweenAuthenticationAndBodyStopsTheWrite(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}
	ctx := t.Context()

	userID := insertReturningID(t, pool, `INSERT INTO users (email, name, password_hash) VALUES ('a@example.com', 'a', 'x') RETURNING id`)
	boardID := insertReturningID(t, pool, `INSERT INTO boards (title, owner_user_id, created_by) VALUES ('b', $1, $1) RETURNING id`, userID)
	mustExec(t, pool, `INSERT INTO lists (board_id, title, position) VALUES ($1, 'l', 1)`, boardID)
	cardID := insertReturningID(t, pool, `INSERT INTO cards (list_id, board_id, number, title, position, created_by) SELECT id, board_id, 1, 'c', 1, $2 FROM lists WHERE board_id = $1 RETURNING id`, boardID, userID)
	commentID := insertReturningID(t, pool, `INSERT INTO comments (card_id, user_id, body) VALUES ($1, $2, 'mine') RETURNING id`, cardID, userID)
	const secret = "session-secret"
	mustExec(t, pool, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, now() + interval '1 hour')`, hashToken(secret), userID)

	body := &demotingBody{
		reader: strings.NewReader(`{"body": "edited"}`),
		demote: func() { mustExec(t, pool, `DELETE FROM sessions`) },
	}
	r := httptest.NewRequest(http.MethodPatch, "/api/comments/"+commentID, body)
	r = r.WithContext(sessionRequestCtx(ctx, &user{ID: userID}, secret))
	r.SetPathValue("id", commentID)
	err := s.patchComment(httptest.NewRecorder(), r, &user{ID: userID})
	if !errors.Is(err, errUnauthorized) {
		t.Fatalf("patching after the session ended: %v, want 401", err)
	}
	var text string
	mustScan(t, pool, `SELECT body FROM comments`, &text)
	if text != "mine" {
		t.Errorf("the comment was changed to %q", text)
	}
}

// TestSessionLockModeAndPlace: the session is locked after the user rows, FOR SHARE for a plain
// write and FOR UPDATE for one that changes the session itself (two of those would deadlock
// upgrading).
func TestSessionLockModeAndPlace(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}
	ctx := t.Context()
	userID := insertReturningID(t, pool, `INSERT INTO users (email, name, password_hash) VALUES ('a@example.com', 'a', 'x') RETURNING id`)
	const secret = "session-secret"
	mustExec(t, pool, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, now() + interval '1 hour')`, hashToken(secret), userID)
	requestCtx := sessionRequestCtx(ctx, &user{ID: userID}, secret)

	// canLock tells whether another connection could lock the session in the mode right now.
	canLock := func(mode string) bool {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx) //nolint:errcheck // nothing was written
		_, err = tx.Exec(ctx, `SELECT 1 FROM sessions FOR `+mode+` NOWAIT`)
		return err == nil
	}
	inTx := func(ctx context.Context, locks rowLocks, fn func(tx pgx.Tx) error) {
		t.Helper()
		if err := s.inTxPlanned(ctx, txPlan{Users: locks}, fn); err != nil {
			t.Fatal(err)
		}
	}

	inTx(requestCtx, nil, func(pgx.Tx) error {
		if !canLock("SHARE") || canLock("UPDATE") {
			t.Error("a plain write should hold the session FOR SHARE")
		}
		return nil
	})
	inTx(withSessionWrite(requestCtx), nil, func(pgx.Tx) error {
		if canLock("SHARE") {
			t.Error("a write that changes the session should hold it FOR UPDATE")
		}
		return nil
	})
}

// TestLoginDoesNotWaitForExpiredSessionsInUse: the cleanup at login skips an expired session that
// a transaction still holds and deletes at most a batch.
func TestLoginDoesNotWaitForExpiredSessionsInUse(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	ctx := t.Context()
	userID := insertReturningID(t, pool, `INSERT INTO users (email, name, password_hash) VALUES ('a@example.com', 'a', 'x') RETURNING id`)
	mustExec(t, pool, `INSERT INTO sessions (token_hash, user_id, expires_at)
		SELECT sha256(i::text::bytea), $1, now() - interval '1 hour' FROM generate_series(1, $2::int) i`, userID, expiredSessionsPerLogin+10)
	holder, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback(ctx) //nolint:errcheck // read only
	if _, err := holder.Exec(ctx, `SELECT 1 FROM sessions WHERE token_hash = sha256('1'::bytea) FOR SHARE`); err != nil {
		t.Fatal(err)
	}

	if _, err := createSession(ctx, pool, userID, sessionOrigin{}); err != nil {
		t.Fatal(err)
	}
	var expired int
	mustScan(t, pool, `SELECT count(*) FROM sessions WHERE expires_at < now()`, &expired)
	if expired != 10 {
		t.Errorf("%d expired sessions left, want 10 (a batch of %d deleted)", expired, expiredSessionsPerLogin)
	}
}
