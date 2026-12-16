package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

// A cleanup whose request was authenticated before the admin was demoted is refused, and
// deletes nothing.
func TestPreviewCleanupRefusesAnAdminDemotedMeanwhile(t *testing.T) {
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
	if _, err := pool.Exec(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at, sudo_until)
		VALUES ($1, $2, now() + interval '1 day', now() + interval '10 minutes')`, hashToken("secret"), adminID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO link_previews (board_id, url, expires_at) VALUES (gen_random_uuid(), 'https://example.com/', now() + interval '1 day')`); err != nil {
		t.Fatal(err)
	}
	staleMe := &user{ID: adminID, IsAdmin: true}
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"action":"all"}`))
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: "secret"})

	if _, err := pool.Exec(ctx, `UPDATE users SET is_admin = false WHERE id = $1`, adminID); err != nil {
		t.Fatal(err)
	}
	err = s.cleanLinkPreviewCache(httptest.NewRecorder(), request, staleMe)
	if !errors.Is(err, errForbidden) {
		t.Fatalf("demoted admin with a sudo window: %v", err)
	}
	var rows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM link_previews`).Scan(&rows); err != nil || rows != 1 {
		t.Errorf("%d previews left (%v), want 1", rows, err)
	}
}
