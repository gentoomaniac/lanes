package api

import (
	"bytes"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/budgets"
	"github.com/gentoomaniac/lanes/pkg/config"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
	"github.com/gentoomaniac/lanes/pkg/storage"
)

// TestRequestsAdmittedAtTheDoorDoNotFollowACardOutOfTheInbox: a request that was let in while the
// card was in the owner's inbox can reach its transaction after the card moved to a board where
// the owner has no access (the editor role there was taken away meanwhile). The door's grant is
// for the inbox, so the write is refused and nothing lands, uploads included.
func TestRequestsAdmittedAtTheDoorDoNotFollowACardOutOfTheInbox(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	store, err := storage.NewFilesystem(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{db: pool, store: store, cfg: config.Config{MaxUploadMB: 1}, budgets: budgets.Default()}
	owner := insertReturningID(t, pool, `INSERT INTO users (email, name, password_hash) VALUES ('ada@example.com', 'ada', 'x') RETURNING id`)
	other := insertReturningID(t, pool, `INSERT INTO users (email, name, password_hash) VALUES ('bob@example.com', 'bob', 'x') RETURNING id`)
	inbox := insertReturningID(t, pool,
		`INSERT INTO boards (kind, title, owner_user_id, created_by, link_previews_enabled) VALUES ('inbox', 'Inbox', $1, $1, false) RETURNING id`, owner)
	board := insertReturningID(t, pool, `INSERT INTO boards (title, owner_user_id, created_by) VALUES ('theirs', $1, $1) RETURNING id`, other)
	inboxList := insertReturningID(t, pool, `INSERT INTO lists (board_id, title, position) VALUES ($1, 'Inbox', 1) RETURNING id`, inbox)
	boardList := insertReturningID(t, pool, `INSERT INTO lists (board_id, title, position) VALUES ($1, 'l', 1) RETURNING id`, board)
	cardID := insertReturningID(t, pool, `INSERT INTO cards (list_id, board_id, number, title, position) VALUES ($1, $2, 1, 'card', 1) RETURNING id`, inboxList, inbox)
	mustExec(t, pool, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, now() + interval '1 hour')`, hashToken("secret"), owner)
	me := &user{ID: owner}
	moveOut := func() {
		mustExec(t, pool, `UPDATE cards SET board_id = $2, list_id = $3, number = 1 WHERE id = $1`, cardID, board, boardList)
		mustExec(t, pool, `UPDATE attachments SET board_id = $2 WHERE card_id = $1`, cardID, board)
	}
	moveBack := func() {
		mustExec(t, pool, `UPDATE cards SET board_id = $2, list_id = $3 WHERE id = $1`, cardID, inbox, inboxList)
	}

	var upload bytes.Buffer
	form := multipart.NewWriter(&upload)
	part, err := form.CreateFormFile("file", "late.txt")
	if err != nil {
		t.Fatal(err)
	}
	part.Write([]byte("late"))
	form.Close()

	for name, c := range map[string]struct {
		method, path, contentType string
		body                      string
		handler                   func(http.ResponseWriter, *http.Request, *user) error
	}{
		"patch the card":  {http.MethodPatch, "/api/cards/" + cardID, "application/json", `{"title": "changed"}`, s.patchCard},
		"comment":         {http.MethodPost, "/api/cards/" + cardID + "/comments", "application/json", `{"body": "late"}`, s.createComment},
		"add a checklist": {http.MethodPost, "/api/cards/" + cardID + "/checklists", "application/json", `{"title": "late"}`, s.createChecklist},
		"upload a file":   {http.MethodPost, "/api/cards/" + cardID + "/attachments", form.FormDataContentType(), upload.String(), s.uploadAttachment},
	} {
		r := httptest.NewRequest(c.method, c.path, &demotingBody{reader: strings.NewReader(c.body), demote: moveOut})
		r.Header.Set("Content-Type", c.contentType)
		r = r.WithContext(sessionRequestCtx(t.Context(), me, "secret"))
		r.SetPathValue("id", cardID)
		if err := c.handler(httptest.NewRecorder(), r, me); !errors.Is(err, errObjectMoved) {
			t.Errorf("%s after the card left the inbox: %v, want 409", name, err)
		}
		moveBack()
	}

	for query, want := range map[string]string{
		`SELECT title FROM cards WHERE id = '` + cardID + `'`: "card",
		`SELECT count(*)::text FROM comments`:                 "0",
		`SELECT count(*)::text FROM checklists`:               "0",
		`SELECT count(*)::text FROM attachments`:              "0",
	} {
		var got string
		mustScan(t, pool, query, &got)
		if got != want {
			t.Errorf("%s: %q, want %q: a write landed", query, got, want)
		}
	}
}
