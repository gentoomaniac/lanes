package api

import (
	"testing"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

// The sweep erases the tokens of an older epoch and keeps those of the current one while the
// sign-out is on.
func TestSweepKeepsTheIDTokensOfTheCurrentEpoch(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}
	mustExec(t, pool, `UPDATE session_oidc_epoch SET epoch = 5, is_rp_logout_on = true`)
	userID := insertReturningID(t, pool, `INSERT INTO users (email, name, password_hash) VALUES ('a@example.com', 'a', 'x') RETURNING id`)
	for name, epoch := range map[string]int{"old": 4, "current": 5} {
		sessionID := insertReturningID(t, pool, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (sha256(convert_to($1, 'UTF8')), $2, now() + interval '1 day') RETURNING id`, name, userID)
		mustExec(t, pool, `INSERT INTO session_oidc (session_id, issuer, subject, id_token_iat, id_token, id_token_epoch) VALUES ($1, $2, 'sub', now(), 'token', $3)`, sessionID, name, epoch)
	}

	if err := s.eraseStaleIDTokensUnderSharedLock(t.Context()); err != nil {
		t.Fatal(err)
	}
	kept := map[string]bool{}
	rows, err := pool.Query(t.Context(), `SELECT issuer, id_token IS NOT NULL FROM session_oidc`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var issuer string
		var hasToken bool
		if err := rows.Scan(&issuer, &hasToken); err != nil {
			t.Fatal(err)
		}
		kept[issuer] = hasToken
	}
	if len(kept) != 2 || kept["old"] || !kept["current"] {
		t.Fatalf("tokens kept: %v", kept)
	}
}
