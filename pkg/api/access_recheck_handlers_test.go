package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

// demotingBody is a request body that runs a statement when it is first read: the request has
// been authorized by then, so this is a demotion between the check and the write.
type demotingBody struct {
	reader *strings.Reader
	demote func()
	done   bool
}

func (b *demotingBody) Read(p []byte) (int, error) {
	if !b.done {
		b.done = true
		b.demote()
	}
	return b.reader.Read(p)
}

// TestCommentWritesCheckAccessAfterTheBodyIsRead: patching a comment authorizes first and reads
// the body afterwards; an editor demoted in between must get 403 and change nothing.
func TestCommentWritesCheckAccessAfterTheBodyIsRead(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}
	ctx := t.Context()
	var owner, editor, boardID, cardID, commentID string
	for name, into := range map[string]*string{"owner": &owner, "editor": &editor} {
		if err := pool.QueryRow(ctx, `INSERT INTO users (email, name, password_hash) VALUES ($1, $1, 'x') RETURNING id`, name+"@example.com").Scan(into); err != nil {
			t.Fatal(err)
		}
	}
	mustExec(t, pool, `INSERT INTO boards (title, owner_user_id, created_by) VALUES ('b', $1, $1)`, owner)
	mustScan(t, pool, `SELECT id FROM boards`, &boardID)
	mustExec(t, pool, `INSERT INTO board_members (board_id, user_id, role) VALUES ($1, $2, 'editor')`, boardID, editor)
	mustExec(t, pool, `INSERT INTO lists (board_id, title, position) VALUES ($1, 'l', 1)`, boardID)
	mustExec(t, pool, `INSERT INTO cards (list_id, board_id, title, position, created_by) SELECT id, board_id, 'c', 1, $2 FROM lists WHERE board_id = $1`, boardID, owner)
	mustScan(t, pool, `SELECT id FROM cards`, &cardID)
	mustExec(t, pool, `INSERT INTO comments (card_id, user_id, body) VALUES ($1, $2, 'mine')`, cardID, editor)
	mustScan(t, pool, `SELECT id FROM comments`, &commentID)

	body := &demotingBody{
		reader: strings.NewReader(`{"body": "edited"}`),
		demote: func() { mustExec(t, pool, `UPDATE board_members SET role = 'viewer'`) },
	}
	r := httptest.NewRequest(http.MethodPatch, "/api/comments/"+commentID, body)
	r = r.WithContext(withAccessLog(ctx))
	r.SetPathValue("id", commentID)
	err := s.patchComment(httptest.NewRecorder(), r, &user{ID: editor})
	if !errors.Is(err, errForbidden) {
		t.Fatalf("patching after the demotion: %v, want 403", err)
	}
	var text string
	mustScan(t, pool, `SELECT body FROM comments`, &text)
	if text != "mine" {
		t.Errorf("the comment was changed to %q", text)
	}
}

// TestReadAccessToTheLinkTargetIsCheckedAgainUnderItsLock: linking to a card of another board
// records that the user may read that board; revoking it before the board is locked fails the
// lock with 404.
func TestReadAccessToTheLinkTargetIsCheckedAgainUnderItsLock(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}
	ctx := t.Context()
	var owner, reader, boardID string
	for name, into := range map[string]*string{"owner": &owner, "reader": &reader} {
		if err := pool.QueryRow(ctx, `INSERT INTO users (email, name, password_hash) VALUES ($1, $1, 'x') RETURNING id`, name+"@example.com").Scan(into); err != nil {
			t.Fatal(err)
		}
	}
	mustExec(t, pool, `INSERT INTO boards (title, owner_user_id, created_by) VALUES ('b', $1, $1)`, owner)
	mustScan(t, pool, `SELECT id FROM boards`, &boardID)
	mustExec(t, pool, `INSERT INTO board_members (board_id, user_id, role) VALUES ($1, $2, 'viewer')`, boardID, reader)

	requestCtx := withAccessLog(ctx)
	if _, err := s.requireBoardRole(requestCtx, &user{ID: reader}, boardID, roleReader); err != nil {
		t.Fatal(err)
	}
	mustExec(t, pool, `DELETE FROM board_members`)
	err := s.inBoardTx(requestCtx, boardID, func(pgx.Tx) error { return nil })
	if !errors.Is(err, errNotFound) {
		t.Fatalf("locking the board after the access was revoked: %v, want 404", err)
	}
}

func mustExec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func mustScan(t *testing.T, pool *pgxpool.Pool, sql string, into ...any) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), sql).Scan(into...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// TestCreatingAListChecksAccessAfterTheBodyIsRead: the same for a create handler.
func TestCreatingAListChecksAccessAfterTheBodyIsRead(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}
	ctx := t.Context()
	var owner, editor, boardID string
	for name, into := range map[string]*string{"owner": &owner, "editor": &editor} {
		if err := pool.QueryRow(ctx, `INSERT INTO users (email, name, password_hash) VALUES ($1, $1, 'x') RETURNING id`, name+"@example.com").Scan(into); err != nil {
			t.Fatal(err)
		}
	}
	mustExec(t, pool, `INSERT INTO boards (title, owner_user_id, created_by) VALUES ('b', $1, $1)`, owner)
	mustScan(t, pool, `SELECT id FROM boards`, &boardID)
	mustExec(t, pool, `INSERT INTO board_members (board_id, user_id, role) VALUES ($1, $2, 'editor')`, boardID, editor)

	body := &demotingBody{
		reader: strings.NewReader(`{"title": "late"}`),
		demote: func() { mustExec(t, pool, `DELETE FROM board_members`) },
	}
	r := httptest.NewRequest(http.MethodPost, "/api/boards/"+boardID+"/lists", body)
	r = r.WithContext(withAccessLog(ctx))
	r.SetPathValue("id", boardID)
	if err := s.createList(httptest.NewRecorder(), r, &user{ID: editor}); !errors.Is(err, errNotFound) {
		t.Fatalf("creating a list after the removal: %v, want 404", err)
	}
	var lists int
	mustScan(t, pool, `SELECT count(*) FROM lists`, &lists)
	if lists != 0 {
		t.Errorf("%d lists were created", lists)
	}
}
