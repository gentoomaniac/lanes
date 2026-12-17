package api

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

// TestAGrantAtTheDoorIsCheckedAgainInTheTransaction: the door grants the owner an editor's
// access before the body is read, and the transaction asks the same pair again, so a request
// whose grant is gone (ownership, or the account) stops there.
func TestAGrantAtTheDoorIsCheckedAgainInTheTransaction(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}
	owner := insertReturningID(t, pool, `INSERT INTO users (email, name, password_hash) VALUES ('ada@example.com', 'ada', 'x') RETURNING id`)
	stranger := insertReturningID(t, pool, `INSERT INTO users (email, name, password_hash) VALUES ('bob@example.com', 'bob', 'x') RETURNING id`)
	boardID := insertReturningID(t, pool,
		`INSERT INTO boards (kind, title, owner_user_id, created_by, link_previews_enabled) VALUES ('inbox', 'Inbox', $1, $1, false) RETURNING id`, owner)
	listID := insertReturningID(t, pool, `INSERT INTO lists (board_id, title, position) VALUES ($1, 'Inbox', 1) RETURNING id`, boardID)
	cardID := insertReturningID(t, pool, `INSERT INTO cards (list_id, board_id, number, title, position) VALUES ($1, $2, 1, 'c', 1) RETURNING id`, listID, boardID)
	mustExec(t, pool, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, now() + interval '1 hour')`, hashToken("secret"), owner)
	me := &user{ID: owner}

	// The owner passes the door, as an editor, and is asked the same pair in the transaction.
	ctx := sessionRequestCtx(t.Context(), me, "secret")
	boardOfCard, role, err := s.requireCardRoleFor(ctx, me, kindCard, cardID, roleEditor)
	if err != nil || boardOfCard != boardID || role != roleEditor {
		t.Fatalf("the owner at the door: board %s, role %v, error %v", boardOfCard, role, err)
	}
	if err := s.inBoardTx(ctx, boardID, func(pgx.Tx) error { return nil }); err != nil {
		t.Fatalf("the transaction of the owner: %v", err)
	}

	// Everything that stays closed is closed to the owner as well.
	if _, err := s.requireBoardRole(ctx, me, boardID, roleReader); !errors.Is(err, errNotFound) {
		t.Errorf("requireBoardRole for the owner of an inbox: %v, want 404", err)
	}
	if _, err := s.requireRoleFor(ctx, me, kindCard, cardID, roleReader); !errors.Is(err, errNotFound) {
		t.Errorf("requireRoleFor for the owner of an inbox: %v, want 404", err)
	}

	// Somebody else gets nothing at the door, and a grant of the door does not outlive the
	// ownership (the trigger that pins it is lifted for this one statement).
	strangerCtx := sessionRequestCtx(t.Context(), &user{ID: stranger}, "none")
	if _, _, err := s.requireCardRoleFor(strangerCtx, &user{ID: stranger}, kindCard, cardID, roleReader); !errors.Is(err, errNotFound) {
		t.Errorf("a stranger at the door: %v, want 404", err)
	}
	mustExec(t, pool, `ALTER TABLE boards DISABLE TRIGGER boards_inbox_is_fixed`)
	mustExec(t, pool, `UPDATE boards SET owner_user_id = $2 WHERE id = $1`, boardID, stranger)
	if err := s.inBoardTx(ctx, boardID, func(pgx.Tx) error { return nil }); !errors.Is(err, errNotFound) {
		t.Errorf("the transaction of a request whose door grant is gone: %v, want 404", err)
	}
	mustExec(t, pool, `UPDATE boards SET owner_user_id = $2 WHERE id = $1`, boardID, owner)
	mustExec(t, pool, `ALTER TABLE boards ENABLE TRIGGER boards_inbox_is_fixed`)

	// A deactivated owner, caught by the authentication recheck as on any board.
	mustExec(t, pool, `UPDATE users SET deactivated = true WHERE id = $1`, owner)
	if err := s.inBoardTx(ctx, boardID, func(pgx.Tx) error { return nil }); !errors.Is(err, errUnauthorized) {
		t.Errorf("the transaction of a deactivated owner: %v, want 401", err)
	}
}
