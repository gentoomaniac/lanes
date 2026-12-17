package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

// TestRequireActiveAdminTxSeesChangesSinceTheRequestWasAuthenticated plays the race of a demoted
// admin whose request was authenticated before the demotion: me still says admin, the database
// no longer does.
func TestRequireActiveAdminTxSeesChangesSinceTheRequestWasAuthenticated(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}
	ctx := context.Background()

	var adminID string
	err := pool.QueryRow(ctx,
		`INSERT INTO users (email, name, password_hash, is_admin) VALUES ('ada@example.com', 'Ada', 'x', true) RETURNING id`).
		Scan(&adminID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, now() + interval '1 day')`,
		hashToken("secret"), adminID); err != nil {
		t.Fatal(err)
	}
	staleMe := &user{ID: adminID, IsAdmin: true}
	request := httptest.NewRequest(http.MethodPatch, "/", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: "secret"})

	check := func() error {
		return s.inTx(ctx, func(tx pgx.Tx) error { return s.requireActiveAdminTx(request, tx, staleMe) })
	}
	exec := func(query string) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, adminID); err != nil {
			t.Fatal(err)
		}
	}

	if err := check(); err != nil {
		t.Fatalf("active admin with a session: %v", err)
	}
	exec(`UPDATE users SET deactivated = true WHERE id = $1`)
	if err := check(); !errors.Is(err, errForbidden) {
		t.Fatalf("deactivated admin: %v", err)
	}
	exec(`UPDATE users SET deactivated = false, is_admin = false WHERE id = $1`)
	if err := check(); !errors.Is(err, errForbidden) {
		t.Fatalf("demoted admin: %v", err)
	}
	exec(`UPDATE users SET is_admin = true WHERE id = $1`)
	exec(`DELETE FROM sessions WHERE user_id = $1`)
	if err := check(); !errors.Is(err, errForbidden) {
		t.Fatalf("admin without a session: %v", err)
	}
}
