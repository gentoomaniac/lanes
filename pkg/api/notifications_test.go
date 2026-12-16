package api_test

import (
	"net/http"
	"slices"
	"testing"
)

// notificationsOf returns the entries the user's panel shows, newest first.
func notificationsOf(c *client, query string) []obj {
	c.t.Helper()
	page := c.expect(http.StatusOK, "GET", "/api/notifications"+query, nil)
	entries := []obj{}
	for _, n := range page["notifications"].([]any) {
		entries = append(entries, n.(obj))
	}
	return entries
}

func unreadCount(c *client) float64 {
	c.t.Helper()
	return c.expect(http.StatusOK, "GET", "/api/notifications/unread-count", nil)["unread"].(float64)
}

// watchRows returns the kinds of the objects the user watches, sorted.
func watchRows(e *env, user *client) []string {
	e.t.Helper()
	rows, err := e.pool.Query(e.t.Context(),
		`SELECT object_kind FROM watches WHERE user_id = $1 ORDER BY object_kind`, user.id)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	kinds := []string{}
	for rows.Next() {
		var kind string
		if err := rows.Scan(&kind); err != nil {
			e.t.Fatal(err)
		}
		kinds = append(kinds, kind)
	}
	return kinds
}

func TestNotificationPanelShowsResolvedEntriesAndMarksThemRead(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	bob := e.register("bob")
	f.addBoardMember(bob, "editor")
	card := f.addCard(f.todo, "Ship it")
	bob.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/watch", nil)
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "first"})
	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+card+"/move", obj{"list_id": f.done, "index": 0})

	entries := notificationsOf(bob, "")
	if len(entries) != 3 || unreadCount(bob) != 3 {
		t.Fatalf("entries %v, unread %v", entries, unreadCount(bob))
	}
	moved := entries[0]
	if moved["kind"] != "card_moved" || moved["reason"] != "watching" || moved["is_read"] != false ||
		moved["actor"].(obj)["name"] != "owner" || moved["card"].(obj)["title"] != "Ship it" ||
		moved["board"].(obj)["title"] != "Work" || moved["to_list"].(obj)["title"] != "Done" {
		t.Fatalf("moved entry: %v", moved)
	}
	if entries[2]["kind"] != "board_member_added" || entries[2]["reason"] != "added" {
		t.Fatalf("oldest entry: %v", entries[2])
	}

	bob.expectStatus(http.StatusNoContent, "POST", "/api/notifications/"+path("%v", moved["id"].(float64))+"/read", nil)
	if unreadCount(bob) != 2 || len(notificationsOf(bob, "?unread=1")) != 2 || len(notificationsOf(bob, "")) != 3 {
		t.Fatal("reading one entry should leave two unread and keep it in the full list")
	}
	bob.expectStatus(http.StatusNoContent, "POST", "/api/notifications/read-all", nil)
	if unreadCount(bob) != 0 || len(notificationsOf(bob, "?unread=1")) != 0 {
		t.Fatal("read-all should clear the unread entries")
	}
}

func TestNotificationsArePaged(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	bob := e.register("bob")
	f.addBoardMember(bob, "editor")
	bob.expectStatus(http.StatusNoContent, "PUT", "/api/boards/"+f.boardID+"/watch", nil)
	for _, title := range []string{"a", "b", "c", "d"} {
		f.addCard(f.todo, title)
	}
	page := bob.expect(http.StatusOK, "GET", "/api/notifications?limit=3", nil)
	first := page["notifications"].([]any)
	if len(first) != 3 || page["has_more"] != true {
		t.Fatalf("first page: %v", page)
	}
	before := path("%v", first[2].(obj)["id"].(float64))
	page = bob.expect(http.StatusOK, "GET", "/api/notifications?limit=3&before="+before, nil)
	if len(page["notifications"].([]any)) != 2 || page["has_more"] != false {
		t.Fatalf("second page: %v", page)
	}
	bob.expectStatus(http.StatusBadRequest, "GET", "/api/notifications?before=x", nil)
	bob.expectStatus(http.StatusBadRequest, "GET", "/api/notifications?limit=0", nil)
}

func TestNotificationsBelongToTheirRecipient(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	bob, cy := e.register("bob"), e.register("cy")
	f.addBoardMember(bob, "editor")
	entry := notificationsOf(bob, "")[0]
	notificationPath := "/api/notifications/" + path("%v", entry["id"].(float64)) + "/read"

	if got := notificationsOf(cy, ""); len(got) != 0 {
		t.Fatalf("cy sees %v", got)
	}
	cy.expectStatus(http.StatusNotFound, "POST", notificationPath, nil)
	if unreadCount(bob) != 1 {
		t.Fatal("a stranger marked bob's notification as read")
	}
	cy.expectStatus(http.StatusNoContent, "POST", "/api/notifications/read-all", nil)
	if unreadCount(bob) != 1 {
		t.Fatal("read-all of a stranger reached bob")
	}
	e.newClient().expectStatus(http.StatusUnauthorized, "GET", "/api/notifications", nil)
	bob.expectStatus(http.StatusNotFound, "POST", "/api/notifications/999999/read", nil)
	bob.expectStatus(http.StatusNotFound, "POST", "/api/notifications/abc/read", nil)
}

func TestWatchNeedsRealMembership(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	card := f.addCard(f.todo, "open to all")
	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID, f.owner.makeWorld())
	viewer, stranger, observer := e.register("viewer"), e.newClient(), e.register("observer")
	f.addBoardMember(observer, "viewer")

	for _, object := range []string{"/api/cards/" + card, "/api/lists/" + f.todo, "/api/boards/" + f.boardID} {
		viewer.expectStatus(http.StatusForbidden, "PUT", object+"/watch", nil)
		viewer.expectStatus(http.StatusForbidden, "DELETE", object+"/watch", nil)
		stranger.expectStatus(http.StatusUnauthorized, "PUT", object+"/watch", nil)
		// Observers are board members (chat takes them in too), so they may watch.
		observer.expectStatus(http.StatusNoContent, "PUT", object+"/watch", nil)
		observer.expectStatus(http.StatusNoContent, "PUT", object+"/watch", nil)
	}
	if got := watchRows(e, viewer); len(got) != 0 {
		t.Fatalf("viewer watches %v", got)
	}

	private := createBoard(f.owner, obj{"title": "Private"})
	privateList := id(f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+private+"/lists", obj{"title": "L"}))
	viewer.expectStatus(http.StatusNotFound, "PUT", "/api/boards/"+private+"/watch", nil)
	viewer.expectStatus(http.StatusNotFound, "PUT", "/api/lists/"+privateList+"/watch", nil)
	viewer.expectStatus(http.StatusNotFound, "PUT", "/api/cards/00000000-0000-0000-0000-000000000000/watch", nil)
}

func TestWatchStateAppearsInBoardListsAndCards(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	bob := e.register("bob")
	f.addBoardMember(bob, "editor")
	watched, other := f.addCard(f.todo, "watched"), f.addCard(f.todo, "other")
	bob.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+watched+"/watch", nil)
	bob.expectStatus(http.StatusNoContent, "PUT", "/api/lists/"+f.done+"/watch", nil)
	bob.expectStatus(http.StatusNoContent, "PUT", "/api/boards/"+f.boardID+"/watch", nil)

	view := bob.expect(http.StatusOK, "GET", f.boardViewPath, nil)
	if view["watching"] != true {
		t.Fatalf("board watching: %v", view["watching"])
	}
	for _, l := range view["lists"].([]any) {
		if l.(obj)["watching"] != (id(l.(obj)) == f.done) {
			t.Fatalf("list watching: %v", l)
		}
	}
	for _, c := range view["cards"].([]any) {
		if c.(obj)["watching"] != (id(c.(obj)) == watched) {
			t.Fatalf("card watching: %v", c)
		}
	}
	if bob.expect(http.StatusOK, "GET", "/api/cards/"+watched, nil)["watching"] != true ||
		bob.expect(http.StatusOK, "GET", "/api/cards/"+other, nil)["watching"] != false {
		t.Fatal("card detail watching")
	}

	bob.expectStatus(http.StatusNoContent, "DELETE", "/api/cards/"+watched+"/watch", nil)
	bob.expectStatus(http.StatusNoContent, "DELETE", "/api/cards/"+watched+"/watch", nil)
	if bob.expect(http.StatusOK, "GET", "/api/cards/"+watched, nil)["watching"] != false {
		t.Fatal("unwatch")
	}
}

func TestNotificationSettingsControlAutoWatch(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	settings := ada.expect(http.StatusOK, "GET", "/api/me/notification-settings", nil)
	if settings["watch_created_boards"] != true || settings["watch_created_cards"] != true || settings["watch_cards_added_to"] != true {
		t.Fatalf("defaults: %v", settings)
	}

	board := createBoard(ada, obj{"title": "Auto"})
	list := id(ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/lists", obj{"title": "L"}))
	card := id(ada.expect(http.StatusCreated, "POST", "/api/lists/"+list+"/cards", obj{"title": "C"}))
	if got := watchRows(e, ada); !slices.Equal(got, []string{"board", "card"}) {
		t.Fatalf("auto-watch on create: %v", got)
	}

	settings = ada.expect(http.StatusOK, "PATCH", "/api/me/notification-settings",
		obj{"watch_created_boards": false, "watch_created_cards": false})
	if settings["watch_created_boards"] != false || settings["watch_created_cards"] != false || settings["watch_cards_added_to"] != true {
		t.Fatalf("patched: %v", settings)
	}
	createBoard(ada, obj{"title": "Silent"})
	id(ada.expect(http.StatusCreated, "POST", "/api/lists/"+list+"/cards", obj{"title": "C2"}))
	if got := watchRows(e, ada); len(got) != 2 {
		t.Fatalf("no auto-watch with the settings off: %v", got)
	}

	bob := e.register("bob")
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/members", obj{"user_id": bob.id, "role": "editor"})
	ada.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/members/"+bob.id, nil)
	if got := watchRows(e, bob); !slices.Equal(got, []string{"card"}) {
		t.Fatalf("auto-watch when added to a card: %v", got)
	}
	bob.expect(http.StatusOK, "PATCH", "/api/me/notification-settings", obj{"watch_cards_added_to": false})
	other := id(ada.expect(http.StatusCreated, "POST", "/api/lists/"+list+"/cards", obj{"title": "C3"}))
	ada.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+other+"/members/"+bob.id, nil)
	if got := watchRows(e, bob); len(got) != 1 {
		t.Fatalf("setting off: %v", got)
	}
}

func TestBrowserNotificationSettings(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")

	settings := ada.expect(http.StatusOK, "GET", "/api/me/notification-settings", nil)
	if settings["browser_notifications"] != false {
		t.Fatalf("desktop notifications must be off until the user turns them on: %v", settings)
	}
	if settings["browser_chat_messages"] != false {
		t.Fatalf("listing every chat message is opt-in: %v", settings)
	}
	for _, key := range []string{"browser_mentions", "browser_card_updates", "browser_added", "browser_due_soon", "browser_only_hidden"} {
		if settings[key] != true {
			t.Fatalf("%s default: %v", key, settings)
		}
	}

	settings = ada.expect(http.StatusOK, "PATCH", "/api/me/notification-settings",
		obj{"browser_notifications": true, "browser_chat_messages": true, "browser_only_hidden": false})
	if settings["browser_notifications"] != true || settings["browser_chat_messages"] != true || settings["browser_only_hidden"] != false ||
		settings["browser_mentions"] != true || settings["watch_created_boards"] != true {
		t.Fatalf("patched, the other fields unchanged: %v", settings)
	}
	if got := ada.expect(http.StatusOK, "GET", "/api/me/notification-settings", nil); got["browser_chat_messages"] != true {
		t.Fatalf("saved: %v", got)
	}
	if got := bob.expect(http.StatusOK, "GET", "/api/me/notification-settings", nil); got["browser_notifications"] != false {
		t.Fatalf("settings belong to one user: %v", got)
	}
}

func TestLosingBoardAccessDropsWatchesAndHidesNotifications(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	bob := e.register("bob")
	f.addBoardMember(bob, "editor")
	card := f.addCard(f.todo, "gone soon")
	for _, object := range []string{"/api/cards/" + card, "/api/lists/" + f.todo, "/api/boards/" + f.boardID} {
		bob.expectStatus(http.StatusNoContent, "PUT", object+"/watch", nil)
	}
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "before"})
	if unreadCount(bob) != 2 {
		t.Fatalf("unread before: %v", unreadCount(bob))
	}

	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+f.boardID+"/members/"+bob.id, nil)
	if got := watchRows(e, bob); len(got) != 0 {
		t.Fatalf("watches after losing access: %v", got)
	}
	if unreadCount(bob) != 0 || len(notificationsOf(bob, "")) != 0 {
		t.Fatal("notifications of a board the user cannot read must be hidden")
	}
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "after"})
	f.addBoardMember(bob, "editor")
	if got := e.notificationKinds(bob.id); !slices.Equal(got, []string{"board_member_added", "comment_added", "board_member_added"}) {
		t.Fatalf("notifications after rejoining: %v", got)
	}
}

func TestLosingTeamMembershipDropsWatches(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, bob := e.register("ada"), e.register("bob")
	team := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": bob.id, "role": "member"})
	board := createBoard(ada, obj{"title": "Shared", "owner_team_id": team})
	bob.expectStatus(http.StatusNoContent, "PUT", "/api/boards/"+board+"/watch", nil)

	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+team+"/members/"+bob.id, nil)
	if got := watchRows(e, bob); len(got) != 0 {
		t.Fatalf("watches after leaving the team: %v", got)
	}

	// The creator stays a board member and keeps watching.
	if got := watchRows(e, ada); !slices.Equal(got, []string{"board"}) {
		t.Fatalf("ada's watches: %v", got)
	}
}

func TestDeletingWatchedObjectsRemovesTheirWatches(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	card := f.addCard(f.todo, "doomed")
	if got := watchRows(e, f.owner); !slices.Equal(got, []string{"board", "card"}) {
		t.Fatalf("watches: %v", got)
	}
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"archived": true})
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/cards/"+card, nil)
	if got := watchRows(e, f.owner); !slices.Equal(got, []string{"board"}) {
		t.Fatalf("after deleting the card: %v", got)
	}
}
