package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

// TestAWriteForAnObjectThatChangedBoardsIsRefused: the access of a request is granted for the
// board the object was on when it was checked. If the object moves meanwhile, to a board where
// the user has no access, the transaction refuses the write instead of finishing it there.
func TestAWriteForAnObjectThatChangedBoardsIsRefused(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}
	ctx := t.Context()
	owner := insertReturningID(t, pool, `INSERT INTO users (email, name, password_hash) VALUES ('ada@example.com', 'ada', 'x') RETURNING id`)
	editor := insertReturningID(t, pool, `INSERT INTO users (email, name, password_hash) VALUES ('bob@example.com', 'bob', 'x') RETURNING id`)
	from := insertReturningID(t, pool, `INSERT INTO boards (title, owner_user_id, created_by) VALUES ('from', $1, $1) RETURNING id`, owner)
	to := insertReturningID(t, pool, `INSERT INTO boards (title, owner_user_id, created_by) VALUES ('to', $1, $1) RETURNING id`, owner)
	mustExec(t, pool, `INSERT INTO board_members (board_id, user_id, role) VALUES ($1, $2, 'editor')`, from, editor)
	fromList := insertReturningID(t, pool, `INSERT INTO lists (board_id, title, position) VALUES ($1, 'l', 1) RETURNING id`, from)
	toList := insertReturningID(t, pool, `INSERT INTO lists (board_id, title, position) VALUES ($1, 'l', 1) RETURNING id`, to)
	cardID := insertReturningID(t, pool, `INSERT INTO cards (list_id, board_id, number, title, position) VALUES ($1, $2, 1, 'card', 1) RETURNING id`, fromList, from)
	commentID := insertReturningID(t, pool, `INSERT INTO comments (card_id, user_id, body) VALUES ($1, $2, 'mine') RETURNING id`, cardID, editor)
	mustExec(t, pool, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, now() + interval '1 hour')`, hashToken("secret"), editor)
	me := &user{ID: editor}
	putCard := func(boardID, listID string) {
		mustExec(t, pool, `UPDATE cards SET board_id = $2, list_id = $3 WHERE id = $1`, cardID, boardID, listID)
	}

	// Checked while the card is on the first board; the transaction locks that board.
	checked := sessionRequestCtx(t.Context(), me, "secret")
	if _, err := s.requireRoleFor(checked, me, kindCard, cardID, roleEditor); err != nil {
		t.Fatal(err)
	}
	if _, err := s.requireRoleFor(checked, me, kindComment, commentID, roleEditor); err != nil {
		t.Fatal(err)
	}
	if err := s.inBoardTx(checked, from, func(pgx.Tx) error { return nil }); err != nil {
		t.Fatalf("the transaction before the move: %v", err)
	}
	putCard(to, toList)
	if err := s.inBoardTx(checked, from, func(pgx.Tx) error { return nil }); !errors.Is(err, errObjectMoved) {
		t.Errorf("the transaction after the card moved: %v, want 409", err)
	}
	putCard(from, fromList)

	// The handlers read the body after the check, which is when the card moves.
	for name, c := range map[string]struct {
		method, path, body, id string
		handler                func(http.ResponseWriter, *http.Request, *user) error
	}{
		"patch the card":   {http.MethodPatch, "/api/cards/" + cardID, `{"title": "changed"}`, cardID, s.patchCard},
		"comment":          {http.MethodPost, "/api/cards/" + cardID + "/comments", `{"body": "late"}`, cardID, s.createComment},
		"add a checklist":  {http.MethodPost, "/api/cards/" + cardID + "/checklists", `{"title": "late"}`, cardID, s.createChecklist},
		"edit the comment": {http.MethodPatch, "/api/comments/" + commentID, `{"body": "late"}`, commentID, s.patchComment},
	} {
		body := &demotingBody{reader: strings.NewReader(c.body), demote: func() { putCard(to, toList) }}
		r := httptest.NewRequest(c.method, c.path, body)
		r = r.WithContext(sessionRequestCtx(ctx, me, "secret"))
		r.SetPathValue("id", c.id)
		if err := c.handler(httptest.NewRecorder(), r, me); !errors.Is(err, errObjectMoved) {
			t.Errorf("%s while the card moved to a board without access: %v, want 409", name, err)
		}
		putCard(from, fromList)
	}

	for query, want := range map[string]string{
		`SELECT title FROM cards WHERE id = '` + cardID + `'`:      "card",
		`SELECT count(*)::text FROM comments`:                      "1",
		`SELECT body FROM comments WHERE id = '` + commentID + `'`: "mine",
		`SELECT count(*)::text FROM checklists`:                    "0",
	} {
		var got string
		mustScan(t, pool, query, &got)
		if got != want {
			t.Errorf("%s: %q, want %q: a write landed", query, got, want)
		}
	}
}
