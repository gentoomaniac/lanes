package api_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestActivityVisibilityDefaultsAndOnlyTheOwnerChangesIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	editor := e.register("editor")
	f.addBoardMember(editor, "editor")

	board := f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil)["board"].(obj)
	if got := fmt.Sprint(board["activity_visibility"]); got != "map[editors:true readers:false viewers:false]" {
		t.Errorf("default activity visibility %s", got)
	}

	editor.expectStatus(http.StatusForbidden, "PATCH", f.boardViewPath, obj{"activity_visibility": obj{"viewers": true}})

	// Only the switches that are given change.
	updated := f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"activity_visibility": obj{"viewers": true}})
	if got := fmt.Sprint(updated["activity_visibility"]); got != "map[editors:true readers:false viewers:true]" {
		t.Errorf("after switching viewers on: %s", got)
	}
}

func TestBoardActivityIsShownPerRole(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	f.addCard(f.todo, "Busy")
	editor, viewer, reader := e.register("editor"), e.register("viewer"), e.register("reader")
	f.addBoardMember(editor, "editor")
	f.addBoardMember(viewer, "viewer")
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, f.owner.makeWorld())
	anonymous := e.newClient()
	path := f.boardViewPath + "/activity"
	people := []struct {
		name   string
		client *client
	}{{"owner", f.owner}, {"editor", editor}, {"viewer", viewer}, {"reader", reader}, {"anonymous", anonymous}}
	sees := func(want map[string]bool) {
		t.Helper()
		for _, p := range people {
			wantStatus, wantSees := http.StatusForbidden, want[p.name]
			if wantSees {
				wantStatus = http.StatusOK
			}
			p.client.expectStatus(wantStatus, "GET", path, nil)
			view := p.client.expect(http.StatusOK, "GET", f.boardViewPath, nil)
			if view["can_see_activity"] != wantSees {
				t.Errorf("%s: can_see_activity is %v, want %v", p.name, view["can_see_activity"], wantSees)
			}
		}
	}

	sees(map[string]bool{"owner": true, "editor": true})
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"activity_visibility": obj{"viewers": true}})
	sees(map[string]bool{"owner": true, "editor": true, "viewer": true})
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"activity_visibility": obj{"readers": true}})
	sees(map[string]bool{"owner": true, "editor": true, "viewer": true, "reader": true, "anonymous": true})
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"activity_visibility": obj{"editors": false, "viewers": false, "readers": false}})
	// The owner always sees the activity.
	sees(map[string]bool{"owner": true})

	private := createBoard(f.owner, obj{"title": "Private"})
	e.register("outsider").expectStatus(http.StatusNotFound, "GET", "/api/boards/"+private+"/activity", nil)
	anonymous.expectStatus(http.StatusUnauthorized, "GET", "/api/boards/"+private+"/activity", nil)
}

func TestBoardActivityPagesAndFiltersByCard(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	first, second := f.addCard(f.todo, "First"), f.addCard(f.todo, "Second")
	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+first+"/move", obj{"list_id": f.done, "index": 0})
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+second+"/comments", obj{"body": "hello"})
	path := f.boardViewPath + "/activity"

	page := f.owner.expect(http.StatusOK, "GET", path, nil)
	// Newest first; the two lists of the fixture come before the cards.
	if got := fmt.Sprint(activityKinds(page)); got != "[comment_added card_moved card_created card_created list_created list_created]" || page["has_more"] != false {
		t.Errorf("board activity %s, has_more %v", got, page["has_more"])
	}
	moved := page["items"].([]any)[1].(obj)
	if moved["card_id"] != first || moved["card_title"] != "First" || moved["user_name"] == nil {
		t.Errorf("a move names its card and actor: %v", moved)
	}

	// Paging one at a time visits every item once.
	var kinds []string
	query := "?limit=1"
	for {
		small := f.owner.expect(http.StatusOK, "GET", path+query, nil)
		items := small["items"].([]any)
		kinds = append(kinds, items[0].(obj)["kind"].(string))
		if small["has_more"] != true {
			break
		}
		query = "?limit=1&" + cursor(items[0].(obj))
	}
	if got := fmt.Sprint(kinds); got != "[comment_added card_moved card_created card_created list_created list_created]" {
		t.Errorf("paging one at a time gave %s", got)
	}

	filtered := f.owner.expect(http.StatusOK, "GET", path+"?card="+first, nil)
	if got := fmt.Sprint(activityKinds(filtered)); got != "[card_moved card_created]" {
		t.Errorf("filtered by card: %s", got)
	}

	f.owner.expectStatus(http.StatusBadRequest, "GET", path+"?limit=51", nil)
	f.owner.expectStatus(http.StatusBadRequest, "GET", path+"?card=nope", nil)
	f.owner.expectStatus(http.StatusBadRequest, "GET", path+"?before=nope&before_at=2026-01-01T00:00:00Z", nil)
	f.owner.expectStatus(http.StatusBadRequest, "GET", path+"?before="+id(moved), nil)
}

func TestCardActivityFollowsTheBoardSetting(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	cardID := f.addCard(f.todo, "Busy")
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+cardID+"/comments", obj{"body": "first"})
	editor, viewer := e.register("editor"), e.register("viewer")
	f.addBoardMember(editor, "editor")
	f.addBoardMember(viewer, "viewer")
	cardPath := "/api/cards/" + cardID + "/activity"

	check := func(c *client, who, wantKinds string, wantIncluded bool) {
		t.Helper()
		page := c.expect(http.StatusOK, "GET", cardPath, nil)
		if got := fmt.Sprint(activityKinds(page)); got != wantKinds || page["changes_included"] != wantIncluded {
			t.Errorf("%s sees %s (changes_included %v), want %s (%v)", who, got, page["changes_included"], wantKinds, wantIncluded)
		}
	}
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"activity_visibility": obj{"viewers": true}})
	check(viewer, "viewer", "[comment card_created]", true)
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"activity_visibility": obj{"editors": false, "viewers": false}})
	check(viewer, "viewer", "[comment]", false)
	check(editor, "editor", "[comment]", false)
	check(f.owner, "owner", "[comment card_created]", true)
}

func notificationKinds(c *client) []string {
	kinds := []string{}
	for _, n := range notificationsOf(c, "") {
		kinds = append(kinds, n["kind"].(string))
	}
	return kinds
}

func TestNotificationsOfChangesFollowTheActivitySetting(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	viewer := e.register("viewer")
	f.addBoardMember(viewer, "viewer")
	cardID := f.addCard(f.todo, "Busy")
	viewer.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+cardID+"/watch", nil)
	setViewers := func(on bool) {
		f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"activity_visibility": obj{"viewers": on}})
	}

	// The viewer may not see changes: the move makes no notification, the mention still arrives.
	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+cardID+"/move", obj{"list_id": f.done, "index": 0})
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+cardID+"/comments", obj{"body": "hi @user:" + viewer.id})
	if got := fmt.Sprint(notificationKinds(viewer)); got != "[comment_added board_member_added]" || unreadCount(viewer) != 2 {
		t.Errorf("viewer excluded: %s, unread %v", got, unreadCount(viewer))
	}

	// Switched on, new changes arrive; switched off again, the stored ones are hidden too.
	setViewers(true)
	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+cardID+"/move", obj{"list_id": f.todo, "index": 0})
	if got := fmt.Sprint(notificationKinds(viewer)); got != "[card_moved comment_added board_member_added]" || unreadCount(viewer) != 3 {
		t.Errorf("viewer included: %s, unread %v", got, unreadCount(viewer))
	}
	setViewers(false)
	if got := fmt.Sprint(notificationKinds(viewer)); got != "[comment_added board_member_added]" || unreadCount(viewer) != 2 {
		t.Errorf("viewer excluded again: %s, unread %v", got, unreadCount(viewer))
	}
}

func TestArchivedCardsNameTheArchiverOnlyToThoseWhoSeeTheActivity(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	viewer := e.register("viewer")
	f.addBoardMember(viewer, "viewer")
	cardID := f.addCard(f.todo, "Old")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+cardID, obj{"archived": true})
	archived := func(c *client, query string) obj {
		return c.expect(http.StatusOK, "GET", f.boardViewPath+"/archived"+query, nil)["cards"].([]any)[0].(obj)
	}

	for _, query := range []string{"?kind=cards", ""} {
		if archived(f.owner, query)["archived_by"] == nil {
			t.Errorf("owner%s: the archiver is missing", query)
		}
		card := archived(viewer, query)
		if card["title"] != "Old" || card["archived_by"] != nil {
			t.Errorf("excluded viewer%s sees %v, want the card without its archiver", query, card)
		}
	}
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"activity_visibility": obj{"viewers": true}})
	if archived(viewer, "?kind=cards")["archived_by"] == nil {
		t.Error("viewer allowed by the setting does not see the archiver")
	}
}

func TestMentionWithAnUpperCaseUserIDIsNotAMention(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	viewer := e.register("viewer")
	f.addBoardMember(viewer, "viewer")
	cardID := f.addCard(f.todo, "Busy")

	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+cardID+"/comments", obj{"body": "hi @user:" + strings.ToUpper(viewer.id)})
	if got := fmt.Sprint(notificationKinds(viewer)); strings.Contains(got, "comment_added") {
		t.Errorf("an upper-case token is plain text, but the viewer got %s", got)
	}
}
