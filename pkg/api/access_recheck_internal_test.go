package api

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

// TestMutationsCheckAccessAgainInTheirTransaction: the access of a request is checked before its
// body or upload is read. Here the editor is demoted, then removed, between that check and the
// transaction of the mutation, which must refuse.
func TestMutationsCheckAccessAgainInTheirTransaction(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}
	ctx := t.Context()

	var owner, editor, boardID string
	for name, into := range map[string]*string{"owner": &owner, "editor": &editor} {
		err := pool.QueryRow(ctx, `INSERT INTO users (email, name, password_hash) VALUES ($1, $1, 'x') RETURNING id`, name+"@example.com").Scan(into)
		if err != nil {
			t.Fatal(err)
		}
	}
	err := pool.QueryRow(ctx, `INSERT INTO boards (title, owner_user_id, created_by) VALUES ('b', $1, $1) RETURNING id`, owner).Scan(&boardID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO board_members (board_id, user_id, role) VALUES ($1, $2, 'editor')`, boardID, editor); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name, change string
		want         *apiError
	}{
		{"demoted to viewer", `UPDATE board_members SET role = 'viewer'`, errForbidden},
		{"removed", `DELETE FROM board_members`, errNotFound},
	} {
		requestCtx := withAccessLog(ctx)
		if _, err := s.requireBoardRole(requestCtx, &user{ID: editor}, boardID, roleEditor); err != nil {
			t.Fatalf("%s: the editor is refused up front: %v", c.name, err)
		}
		if _, err := pool.Exec(ctx, c.change); err != nil {
			t.Fatal(err)
		}
		ran := false
		err := s.inBoardTx(requestCtx, boardID, func(pgx.Tx) error {
			ran = true
			return nil
		})
		if !errors.Is(err, c.want) || ran {
			t.Errorf("%s: error %v (want %v), mutation ran: %v", c.name, err, c.want, ran)
		}
		// A transaction that does not lock the board is checked before it starts to change anything.
		err = s.inTx(requestCtx, func(pgx.Tx) error { return nil })
		if !errors.Is(err, c.want) {
			t.Errorf("%s: unlocked transaction: %v, want %v", c.name, err, c.want)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO board_members (board_id, user_id, role) VALUES ($1, $2, 'editor') ON CONFLICT (board_id, user_id) DO UPDATE SET role = 'editor'`, boardID, editor); err != nil {
			t.Fatal(err)
		}
	}
}
