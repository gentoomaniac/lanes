package api

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

// TestTemplateReadAccessIsCheckedAgainUnderItsShareLock: a board copy records that the user may
// read the template and locks it FOR SHARE (SharedBoards); when the board stops being readable
// between the two, the transaction fails with 404 and runs nothing.
func TestTemplateReadAccessIsCheckedAgainUnderItsShareLock(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}
	ctx := withAccessLog(t.Context())
	var owner, reader, boardID string
	for name, into := range map[string]*string{"owner": &owner, "reader": &reader} {
		if err := pool.QueryRow(ctx, `INSERT INTO users (email, name, password_hash) VALUES ($1, $1, 'x') RETURNING id`, name+"@example.com").Scan(into); err != nil {
			t.Fatal(err)
		}
	}
	mustExec(t, pool, `INSERT INTO boards (title, owner_user_id, created_by, visibility, is_template) VALUES ('t', $1, $1, 'instance', true)`, owner)
	mustScan(t, pool, `SELECT id FROM boards`, &boardID)

	if _, err := s.requireBoardRole(ctx, &user{ID: reader}, boardID, roleReader); err != nil {
		t.Fatal(err)
	}
	mustExec(t, pool, `UPDATE boards SET visibility = 'members'`)

	ran := false
	err := s.inTxPlanned(ctx, txPlan{SharedBoards: []string{boardID}}, func(pgx.Tx) error {
		ran = true
		return nil
	})
	if !errors.Is(err, errNotFound) || ran {
		t.Fatalf("copying after the template was closed to the reader: %v (ran: %v), want 404 and no run", err, ran)
	}
}
