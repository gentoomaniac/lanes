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
	mine := id(editor.expect(http.StatusCreated, "POST", "/api/lists/"+f.todo+"/cards", obj{"title": "Mine"}))
	editor.expect(http.StatusOK, "POST", "/api/cards/"+mine+"/move", obj{"list_id": f.done, "index": 0})
	editor.expect(http.StatusCreated, "POST", "/api/cards/"+ownerCard+"/comments", obj{"body": "hello"})

	page := editor.expect(http.StatusOK, "GET", "/api/me/activity", nil)
	if got := fmt.Sprint(activityKinds(page)); got != "[comment_added card_moved card_created]" || page["has_more"] != false {
		t.Errorf("my activity %s, has_more %v", got, page["has_more"])
	}
	item := page["items"].([]any)[1].(obj)
	if item["board_id"] != f.boardID || item["board_title"] != "Work" || item["card_title"] != "Mine" {
		t.Errorf("an item names its board and card: %v", item)
	}

	// Paging one at a time visits every item once.
	var kinds []string
	query := "?limit=1"
	for {
		small := editor.expect(http.StatusOK, "GET", "/api/me/activity"+query, nil)
		items := small["items"].([]any)
		kinds = append(kinds, items[0].(obj)["kind"].(string))
		if small["has_more"] != true {
			break
		}
		query = "?limit=1&" + cursor(items[0].(obj))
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
	editor.expect(http.StatusCreated, "POST", "/api/lists/"+f.todo+"/cards", obj{"title": "Mine"})
	count := func() int { return len(editor.expect(http.StatusOK, "GET", "/api/me/activity", nil)["items"].([]any)) }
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
