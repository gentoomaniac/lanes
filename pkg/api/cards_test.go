package api_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// boardFixture is a board with two lists, used by the card tests.
type boardFixture struct {
	owner         *client
	boardID       string
	todo, done    string
	boardViewPath string
}

func newBoardFixture(e *env) boardFixture {
	owner := e.register("owner")
	boardID := createBoard(owner, obj{"title": "Work"})
	return boardFixture{
		owner:         owner,
		boardID:       boardID,
		todo:          id(owner.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/lists", obj{"title": "To do"})),
		done:          id(owner.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/lists", obj{"title": "Done"})),
		boardViewPath: "/api/boards/" + boardID,
	}
}

func (f boardFixture) addCard(listID, title string) string {
	return id(f.owner.expect(http.StatusCreated, "POST", "/api/lists/"+listID+"/cards", obj{"title": title}))
}

// cardTitles returns the titles of a list's cards in board-view order.
func (f boardFixture) cardTitles(listID string) []string {
	view := f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil)
	titles := []string{}
	for _, c := range view["cards"].([]any) {
		card := c.(obj)
		if card["list_id"] == listID {
			titles = append(titles, card["title"].(string))
		}
	}
	return titles
}

// The ids of a request are taken in the database's spelling, so an upper-case one names the same row.
func TestCardMoveAcceptsAnUpperCaseListId(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	card := f.addCard(f.todo, "a")

	moved := f.owner.expect(http.StatusOK, "POST", "/api/cards/"+strings.ToUpper(card)+"/move", obj{"list_id": strings.ToUpper(f.done), "index": 0})
	if moved["list_id"] != f.done {
		t.Fatalf("move result: %v", moved)
	}
}

func TestCardMoveOrdersCardsAcrossLists(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	a, b, c := f.addCard(f.todo, "a"), f.addCard(f.todo, "b"), f.addCard(f.todo, "c")
	d := f.addCard(f.done, "d")

	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+c+"/move", obj{"list_id": f.todo, "index": 0})
	if got := f.cardTitles(f.todo); !slices.Equal(got, []string{"c", "a", "b"}) {
		t.Fatalf("move to top: %v", got)
	}
	moved := f.owner.expect(http.StatusOK, "POST", "/api/cards/"+a+"/move", obj{"list_id": f.done, "index": 1})
	if moved["list_id"] != f.done {
		t.Fatalf("move result: %v", moved)
	}
	if got := f.cardTitles(f.done); !slices.Equal(got, []string{"d", "a"}) {
		t.Fatalf("move to other list end: %v", got)
	}
	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+b+"/move", obj{"list_id": f.done, "index": 1})
	if got := f.cardTitles(f.done); !slices.Equal(got, []string{"d", "b", "a"}) {
		t.Fatalf("move into the middle: %v", got)
	}
	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+d+"/move", obj{"list_id": f.done, "index": 99})
	if got := f.cardTitles(f.done); !slices.Equal(got, []string{"b", "a", "d"}) {
		t.Fatalf("index beyond the end goes last: %v", got)
	}
	if got := f.cardTitles(f.todo); !slices.Equal(got, []string{"c"}) {
		t.Fatalf("source list: %v", got)
	}

	otherBoard := createBoard(f.owner, obj{"title": "Other"})
	foreignList := id(f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+otherBoard+"/lists", obj{"title": "x"}))
	f.owner.expect(http.StatusBadRequest, "POST", "/api/cards/"+a+"/move", obj{"list_id": foreignList, "index": 0})
}

func TestRenumberKeepsOrderWhenGapIsTiny(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	first := f.addCard(f.todo, "first")
	second := f.addCard(f.todo, "second")
	mover := f.addCard(f.todo, "mover")
	// Squeeze the neighbours together so that the next midpoint falls under the minimum gap.
	if _, err := e.pool.Exec(context.Background(),
		`UPDATE cards SET position = CASE id WHEN $1 THEN 10 WHEN $2 THEN 10.0000001 ELSE position END
		 WHERE id IN ($1, $2)`, first, second); err != nil {
		t.Fatal(err)
	}

	moved := f.owner.expect(http.StatusOK, "POST", "/api/cards/"+mover+"/move", obj{"list_id": f.todo, "index": 1})
	if moved["renumbered"] != true {
		t.Fatalf("expected renumbering: %v", moved)
	}
	if got := f.cardTitles(f.todo); !slices.Equal(got, []string{"first", "mover", "second"}) {
		t.Fatalf("order after renumbering: %v", got)
	}
}

func TestListMoveAndArchive(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)

	f.owner.expect(http.StatusOK, "POST", "/api/lists/"+f.done+"/move", obj{"index": 0})
	view := f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil)
	lists := view["lists"].([]any)
	if lists[0].(obj)["title"] != "Done" {
		t.Fatalf("list order: %v", lists)
	}

	card := f.addCard(f.done, "hidden soon")
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.done, obj{"archived": true})
	view = f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil)
	if len(view["lists"].([]any)) != 1 || len(view["cards"].([]any)) != 0 {
		t.Fatalf("archived list and its cards should leave the board view: %v", view)
	}
	archived := f.owner.expect(http.StatusOK, "GET", f.boardViewPath+"/archived", nil)
	if len(archived["lists"].([]any)) != 1 || id(archived["cards"].([]any)[0].(obj)) != card {
		t.Fatalf("archived view: %v", archived)
	}
}

func TestCardCanOnlyBeDeletedWhenArchived(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	card := f.addCard(f.todo, "doomed")

	f.owner.expect(http.StatusConflict, "DELETE", "/api/cards/"+card, nil)
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"archived": true})
	if got := f.cardTitles(f.todo); len(got) != 0 {
		t.Fatalf("archived card should leave the board: %v", got)
	}
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/cards/"+card, nil)
	f.owner.expect(http.StatusNotFound, "GET", "/api/cards/"+card, nil)
}

func TestCardPatchSetsAndClearsNullableFields(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	card := f.addCard(f.todo, "dated")
	cardPath := "/api/cards/" + card

	updated := f.owner.expect(http.StatusOK, "PATCH", cardPath, obj{
		"description": "# Notes", "due_at": "2030-01-02T03:04:05Z", "cover_color": "green",
	})
	dueAt, _ := time.Parse(time.RFC3339, updated["due_at"].(string))
	if updated["description"] != "# Notes" || !dueAt.Equal(time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)) || updated["cover_color"] != "green" {
		t.Fatalf("fields not set: %v", updated)
	}
	updated = f.owner.expect(http.StatusOK, "PATCH", cardPath, obj{"title": "renamed", "due_at": nil})
	if updated["due_at"] != nil || updated["cover_color"] != "green" || updated["title"] != "renamed" {
		t.Fatalf("null should clear only due_at: %v", updated)
	}
	f.owner.expect(http.StatusBadRequest, "PATCH", cardPath, obj{"title": ""})
}

func TestCardLabelsMembersChecklistsAndComments(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	card := f.addCard(f.todo, "detailed")
	cardPath := "/api/cards/" + card
	reader := e.register("reader")
	f.owner.expect(http.StatusCreated, "POST", f.boardViewPath+"/members", obj{"user_id": reader.id, "role": "viewer"})
	stranger := e.register("stranger")

	view := f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil)
	labelID := id(view["labels"].([]any)[0].(obj))
	f.owner.expectStatus(http.StatusNoContent, "PUT", cardPath+"/labels/"+labelID, nil)
	f.owner.expectStatus(http.StatusNoContent, "PUT", cardPath+"/labels/"+labelID, nil)
	f.owner.expectStatus(http.StatusNoContent, "PUT", cardPath+"/members/"+f.owner.id, nil)
	f.owner.expect(http.StatusBadRequest, "PUT", cardPath+"/members/"+stranger.id, nil)

	checklist := f.owner.expect(http.StatusCreated, "POST", cardPath+"/checklists", obj{"title": "Steps"})
	item := f.owner.expect(http.StatusCreated, "POST", "/api/checklists/"+id(checklist)+"/items", obj{"text": "one"})
	f.owner.expect(http.StatusCreated, "POST", "/api/checklists/"+id(checklist)+"/items", obj{"text": "two"})
	f.owner.expect(http.StatusOK, "PATCH", "/api/checklist-items/"+id(item), obj{"done": true})

	comment := f.owner.expect(http.StatusCreated, "POST", cardPath+"/comments", obj{"body": "first!"})
	reader.expect(http.StatusForbidden, "POST", cardPath+"/comments", obj{"body": "observers cannot"})
	f.owner.expect(http.StatusOK, "PATCH", "/api/comments/"+id(comment), obj{"body": "edited"})
	reader.expect(http.StatusForbidden, "PATCH", "/api/comments/"+id(comment), obj{"body": "mine now"})

	detail := reader.expect(http.StatusOK, "GET", cardPath, nil)
	if len(detail["labels"].([]any)) != 1 || len(detail["members"].([]any)) != 1 {
		t.Fatalf("labels/members: %v", detail)
	}
	checklists := detail["checklists"].([]any)
	if len(checklists) != 1 || len(checklists[0].(obj)["items"].([]any)) != 2 {
		t.Fatalf("checklists: %v", checklists)
	}
	comments := detail["comments"].([]any)
	if len(comments) != 1 || comments[0].(obj)["body"] != "edited" || comments[0].(obj)["edited_at"] == nil {
		t.Fatalf("comments: %v", comments)
	}
	if detail["checklist_total"] != float64(2) || detail["checklist_done"] != float64(1) || detail["comment_count"] != float64(1) {
		t.Fatalf("summary counts: %v", detail)
	}

	summary := f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil)["cards"].([]any)[0].(obj)
	if len(summary["label_ids"].([]any)) != 1 || len(summary["member_ids"].([]any)) != 1 || summary["checklist_total"] != float64(2) {
		t.Fatalf("board view card summary: %v", summary)
	}

	f.owner.expectStatus(http.StatusNoContent, "DELETE", cardPath+"/labels/"+labelID, nil)
	f.owner.expectStatus(http.StatusNoContent, "DELETE", cardPath+"/members/"+f.owner.id, nil)
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/checklists/"+id(checklist), nil)
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/comments/"+id(comment), nil)
	stranger.expect(http.StatusNotFound, "GET", cardPath, nil)
}

func TestMainMutationsWriteActivity(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	card := f.addCard(f.todo, "tracked")
	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+card+"/move", obj{"list_id": f.done, "index": 0})
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "hi"})
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"archived": true})

	rows, err := e.pool.Query(context.Background(), `SELECT kind FROM activity ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var kinds []string
	for rows.Next() {
		var kind string
		if err := rows.Scan(&kind); err != nil {
			t.Fatal(err)
		}
		kinds = append(kinds, kind)
	}
	want := []string{"list_created", "list_created", "card_created", "card_moved", "comment_added", "card_archived"}
	if !slices.Equal(kinds, want) {
		t.Fatalf("activity kinds %v, want %v", kinds, want)
	}
}

func TestCardEndpointsRejectForeignAndForbiddenRequests(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	card := f.addCard(f.todo, "guarded")
	checklist := id(f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/checklists", obj{"title": "Steps"}))
	item := id(f.owner.expect(http.StatusCreated, "POST", "/api/checklists/"+checklist+"/items", obj{"text": "one"}))
	comment := id(f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "mine"}))

	observer := e.register("observer")
	f.owner.expect(http.StatusCreated, "POST", f.boardViewPath+"/members", obj{"user_id": observer.id, "role": "viewer"})
	peer := e.register("peer")
	f.owner.expect(http.StatusCreated, "POST", f.boardViewPath+"/members", obj{"user_id": peer.id, "role": "editor"})
	nonMember := e.register("nonmember")

	otherBoard := createBoard(f.owner, obj{"title": "Other"})
	foreignList := id(f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+otherBoard+"/lists", obj{"title": "x"}))
	foreignLabel := id(f.owner.expect(http.StatusOK, "GET", "/api/boards/"+otherBoard, nil)["labels"].([]any)[0].(obj))

	archivedList := id(f.owner.expect(http.StatusCreated, "POST", f.boardViewPath+"/lists", obj{"title": "Old"}))
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+archivedList, obj{"archived": true})

	tests := []struct {
		name   string
		who    *client
		method string
		path   string
		body   any
		status int
	}{
		{"move to a list of another board", f.owner, "POST", "/api/cards/" + card + "/move", obj{"list_id": foreignList, "index": 0}, http.StatusBadRequest},
		{"move into an archived list", f.owner, "POST", "/api/cards/" + card + "/move", obj{"list_id": archivedList, "index": 0}, http.StatusBadRequest},
		{"create a card in an archived list", f.owner, "POST", "/api/lists/" + archivedList + "/cards", obj{"title": "lost"}, http.StatusBadRequest},
		{"add a label of another board", f.owner, "PUT", "/api/cards/" + card + "/labels/" + foreignLabel, nil, http.StatusNotFound},
		{"add a user who is not a board member", f.owner, "PUT", "/api/cards/" + card + "/members/" + nonMember.id, nil, http.StatusBadRequest},
		{"observer edits a checklist item", observer, "PATCH", "/api/checklist-items/" + item, obj{"done": true}, http.StatusForbidden},
		{"observer edits a comment", observer, "PATCH", "/api/comments/" + comment, obj{"body": "x"}, http.StatusForbidden},
		{"member edits another author's comment", peer, "PATCH", "/api/comments/" + comment, obj{"body": "x"}, http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.who.t = t
			defer func() { tt.who.t = e.t }()
			tt.who.expect(tt.status, tt.method, tt.path, tt.body)
		})
	}
}

func TestEmailsAreHiddenFromLoggedOutViewers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, f.owner.makeWorld())
	card := f.addCard(f.todo, "public card")
	f.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/members/"+f.owner.id, nil)

	assertEmails := func(viewer *client, wantEmail bool) {
		t.Helper()
		var members []any
		members = append(members, viewer.expect(http.StatusOK, "GET", f.boardViewPath, nil)["members"].([]any)...)
		members = append(members, viewer.expect(http.StatusOK, "GET", "/api/cards/"+card, nil)["members"].([]any)...)
		if len(members) != 2 {
			t.Fatalf("members: %v", members)
		}
		for _, m := range members {
			if _, has := m.(obj)["email"]; has != wantEmail {
				t.Fatalf("email present = %v, want %v: %v", has, wantEmail, m)
			}
		}
	}
	assertEmails(e.newClient(), false)
	assertEmails(f.owner, true)
}

func TestCardSummaryCarriesUpdatedAtOfTheLastEdit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	cardID := f.addCard(f.todo, "Edit me")
	updatedAt := func() string {
		for _, c := range f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil)["cards"].([]any) {
			if card := c.(obj); card["id"] == cardID {
				return card["updated_at"].(string)
			}
		}
		t.Fatal("card missing from the board")
		return ""
	}
	created := updatedAt()
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+cardID, obj{"title": "Edited"})
	if edited := updatedAt(); edited <= created {
		t.Errorf("updated_at after an edit is %s, not after %s", edited, created)
	}
}
