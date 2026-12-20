package api_test

import (
	"fmt"
	"net/http"
	"testing"
)

func TestMyActivityListsOnlyMyOwnChangesAndPages(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	editor := e.register("editor")
	f.addBoardMember(editor, "editor")
	ownerCard := f.addCard(f.todo, "Owner's")
	mine := createCard(editor, f.todo, "Mine")
	editor.expect(http.StatusOK, "POST", "/api/cards/"+mine+"/move", obj{"list_id": f.done, "index": 0})
	editor.expect(http.StatusCreated, "POST", "/api/cards/"+ownerCard+"/comments", obj{"body": "hello"})

	page := editor.expect(http.StatusOK, "GET", "/api/me/activity", nil)
	if got := fmt.Sprint(activityKinds(t, page)); got != "[comment_added card_moved card_created]" || page["has_more"] != false {
		t.Errorf("my activity %s, has_more %v", got, page["has_more"])
	}
	item := objsOf(t, page, "items")[1]
	if item["board_id"] != f.boardID || item["board_title"] != "Work" || item["card_title"] != "Mine" {
		t.Errorf("an item names its board and card: %v", item)
	}

	// Paging one at a time visits every item once.
	var kinds []string
	query := "?limit=1"
	for {
		small := editor.expect(http.StatusOK, "GET", "/api/me/activity"+query, nil)
		items := listOf(t, small, "items")
		kinds = append(kinds, strOf(t, items[0].(obj), "kind"))
		if small["has_more"] != true {
			break
		}
		query = "?limit=1&" + cursor(t, items[0].(obj))
	}
	if got := fmt.Sprint(kinds); got != "[comment_added card_moved card_created]" {
		t.Errorf("paging one at a time gave %s", got)
	}

	editor.expectStatus(http.StatusBadRequest, "GET", "/api/me/activity?limit=51", nil)
	editor.expectStatus(http.StatusBadRequest, "GET", "/api/me/activity?before="+id(item), nil)
	e.newClient().expectStatus(http.StatusUnauthorized, "GET", "/api/me/activity", nil)
}

func TestMyActivityFollowsAccessAndTheBoardSetting(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	editor := e.register("editor")
	f.addBoardMember(editor, "editor")
	createCard(editor, f.todo, "Mine")
	count := func() int {
		return len(listOf(t, editor.expect(http.StatusOK, "GET", "/api/me/activity", nil), "items"))
	}
	if got := count(); got != 1 {
		t.Fatalf("editor sees %d changes by default, want 1", got)
	}

	// Changes the board's setting hides from editors are hidden from their own list too.
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"activity_visibility": obj{"editors": false}})
	if got := count(); got != 0 {
		t.Errorf("editor sees %d changes with the editors switch off, want 0", got)
	}
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"activity_visibility": obj{"editors": true}})
	if got := count(); got != 1 {
		t.Fatalf("editor sees %d changes with the switch back on, want 1", got)
	}

	// Losing the board hides what was done on it.
	f.owner.expectStatus(http.StatusNoContent, "DELETE", f.boardViewPath+"/members/"+editor.id, nil)
	if got := count(); got != 0 {
		t.Errorf("a removed editor sees %d changes, want 0", got)
	}
}

func TestMyActivityPagesSkipALostBoardWithoutGapsOrRepeats(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	editor := e.register("editor")
	f.addBoardMember(editor, "editor")
	otherBoard := createBoard(f.owner, obj{"title": "Other"})
	otherTodo := createList(f.owner, otherBoard, "To do")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+otherBoard+"/members", obj{"user_id": editor.id, "role": "editor"})
	for _, c := range []struct{ list, title string }{
		{f.todo, "A1"}, {otherTodo, "X1"}, {otherTodo, "X2"}, {f.todo, "A2"}, {otherTodo, "X3"}, {f.todo, "A3"},
	} {
		createCard(editor, c.list, c.title)
	}
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+otherBoard+"/members/"+editor.id, nil)

	// Hidden rows between visible ones neither shorten a page nor are skipped by the cursor.
	var titles []string
	query := "?limit=2"
	for {
		page := editor.expect(http.StatusOK, "GET", "/api/me/activity"+query, nil)
		items := listOf(t, page, "items")
		for _, item := range items {
			titles = append(titles, strOf(t, item.(obj), "card_title"))
		}
		if page["has_more"] != true {
			break
		}
		if len(items) != 2 {
			t.Fatalf("a page with more behind it has %d items, want 2", len(items))
		}
		query = "?limit=2&" + cursor(t, items[1].(obj))
	}
	if got := fmt.Sprint(titles); got != "[A3 A2 A1]" {
		t.Errorf("paging past a lost board gave %s, want [A3 A2 A1]", got)
	}
}
