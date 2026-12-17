package api_test

import (
	"net/http"
	"testing"
)

// listCleanupPath is the clean-up route of the list.
func listCleanupPath(listID string) string { return "/api/lists/" + listID + "/cleanup" }

// putCleanup saves a clean-up of the days as c and expects the status.
func (f automationFixture) putCleanup(c *client, status int, listID string, days any) obj {
	f.e.t.Helper()
	return c.expect(status, "PUT", listCleanupPath(listID), obj{"days": days})
}

// cleanupOf returns the clean-up of the list as c sees it, nil when it has none.
func (f automationFixture) cleanupOf(c *client, listID string) obj {
	f.e.t.Helper()
	answer := c.expect(http.StatusOK, "GET", listCleanupPath(listID), nil)
	cleanup, hasCleanup := answer["cleanup"].(obj)
	if !hasCleanup {
		if answer["cleanup"] != nil {
			f.e.t.Fatalf("the clean-up is neither an object nor null: %v", answer)
		}
		return nil
	}
	return cleanup
}

func TestACleanupIsSavedReplacedAndRemoved(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	stream := f.owner.mustOpenStream(f.boardID)

	if got := f.cleanupOf(f.owner, f.todo); got != nil {
		t.Fatalf("a list starts without a clean-up: %v", got)
	}
	if flags := f.listInView(f.owner, f.todo); flags["cleanup_days"] != nil || flags["cleanup_paused"] != false {
		t.Fatalf("a list without a clean-up: %v", flags)
	}

	saved := f.putCleanup(f.owner, http.StatusOK, f.todo, 30)
	if event := stream.next(); event["type"] != "list.updated" || event["list_id"] != f.todo {
		t.Fatalf("saving tells the board: %v", event)
	}
	cleanup := objOf(t, saved, "cleanup")
	if cleanup["condition"] != "in_list" || cleanup["action"] != "archive" || cleanup["days"] != float64(30) || cleanup["paused"] != false {
		t.Fatalf("the saved clean-up: %v", cleanup)
	}
	if setBy := objOf(t, cleanup, "updated_by"); setBy["id"] != f.owner.id {
		t.Fatalf("the saver owns it: %v", setBy)
	}
	if flags := f.listInView(f.owner, f.todo); flags["cleanup_days"] != float64(30) || flags["cleanup_paused"] != false || flags["has_automation"] != false {
		t.Fatalf("the board view shows the clean-up and not an arrival rule: %v", flags)
	}

	// Another editor replaces it and takes it over; an explicit condition and action are the only ones.
	replaced := f.editor.expect(http.StatusOK, "PUT", listCleanupPath(f.todo), obj{"days": 7, "condition": "in_list", "action": "archive"})
	stream.next()
	cleanup = objOf(t, replaced, "cleanup")
	if cleanup["days"] != float64(7) || objOf(t, cleanup, "updated_by")["id"] != f.editor.id {
		t.Fatalf("a new save replaces the old one: %v", cleanup)
	}
	// The first saver stays, and the removed alias set_by is not answered any more.
	if objOf(t, cleanup, "created_by")["id"] != f.owner.id || objOf(t, cleanup, "updated_by")["id"] != f.editor.id || cleanup["set_by"] != nil {
		t.Fatalf("created_by is who saved it first, updated_by who saved it last, no set_by: %v", cleanup)
	}
	if renamed := f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.todo, obj{"title": "Inbox"}); renamed["cleanup_days"] != float64(7) {
		t.Fatalf("an answer to a list update shows the clean-up: %v", renamed)
	}
	stream.next()

	f.owner.expectStatus(http.StatusNoContent, "DELETE", listCleanupPath(f.todo), nil)
	if event := stream.next(); event["type"] != "list.updated" {
		t.Fatalf("removing tells the board: %v", event)
	}
	if got := f.cleanupOf(f.owner, f.todo); got != nil {
		t.Fatalf("the clean-up is gone: %v", got)
	}
	f.owner.expectStatus(http.StatusNoContent, "DELETE", listCleanupPath(f.todo), nil)
	stream.expectNoEvent()
	if flags := f.listInView(f.owner, f.todo); flags["cleanup_days"] != nil {
		t.Fatalf("the flag is gone: %v", flags)
	}
}

func TestACleanupRefusesWhatCannotRun(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	archived := createList(f.owner, f.boardID, "Old")
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+archived, obj{"archived": true})

	for _, days := range []any{0, 366, -1, 1.5, "7", nil} {
		f.putCleanup(f.owner, http.StatusBadRequest, f.todo, days)
	}
	f.owner.expect(http.StatusBadRequest, "PUT", listCleanupPath(f.todo), obj{})
	f.owner.expect(http.StatusBadRequest, "PUT", listCleanupPath(f.todo), obj{"days": 7, "condition": "no_change"})
	f.owner.expect(http.StatusBadRequest, "PUT", listCleanupPath(f.todo), obj{"days": 7, "action": "move"})
	f.putCleanup(f.owner, http.StatusBadRequest, archived, 7)
	f.putCleanup(f.owner, http.StatusNotFound, madeUpID, 7)
	if got := f.cleanupOf(f.owner, f.todo); got != nil {
		t.Fatalf("a refused save leaves nothing: %v", got)
	}
	f.putCleanup(f.owner, http.StatusOK, f.todo, 1)
	f.putCleanup(f.owner, http.StatusOK, f.todo, 365)
}

func TestWhoMayReadAndWriteACleanup(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	viewer := f.e.register("viewer")
	f.addBoardMember(viewer, "viewer")
	reader := f.e.register("reader")
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, f.owner.makeWorld())
	stranger := f.e.register("stranger")
	privateBoard := createBoard(f.owner, obj{"title": "Private"})
	privateList := createList(f.owner, privateBoard, "List")
	f.putCleanup(f.owner, http.StatusOK, f.todo, 5)

	if got := f.cleanupOf(viewer, f.todo); got == nil || got["paused_reason"] != nil {
		t.Fatalf("a viewer reads it: %v", got)
	}
	reader.expect(http.StatusForbidden, "GET", listCleanupPath(f.todo), nil)
	stranger.expect(http.StatusNotFound, "GET", listCleanupPath(privateList), nil)
	f.e.newClient().expect(http.StatusUnauthorized, "GET", listCleanupPath(privateList), nil)

	for _, c := range []*client{viewer, reader} {
		c.expect(http.StatusForbidden, "PUT", listCleanupPath(f.todo), obj{"days": 9})
		c.expect(http.StatusForbidden, "DELETE", listCleanupPath(f.todo), nil)
		c.expect(http.StatusForbidden, "GET", listCleanupPath(f.todo)+"/preview?days=1", nil)
	}
	stranger.expect(http.StatusNotFound, "PUT", listCleanupPath(privateList), obj{"days": 9})
	stranger.expect(http.StatusNotFound, "GET", listCleanupPath(privateList)+"/preview?days=1", nil)
	if got := f.cleanupOf(f.owner, f.todo); got["days"] != float64(5) {
		t.Fatalf("nobody changed it: %v", got)
	}
}

func TestABotCannotSaveACleanupButMayRemoveOne(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	botID, token := newBot(t, f.e, f.owner, "Triage", "")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/members", obj{"user_id": botID, "role": "editor"})
	f.putCleanup(f.owner, http.StatusOK, f.todo, 5)

	if status, _ := f.e.withToken(token, "PUT", listCleanupPath(f.todo), obj{"days": 9}); status != http.StatusForbidden {
		t.Fatalf("a bot saves a clean-up: %d", status)
	}
	if status, _ := f.e.withToken(token, "DELETE", listCleanupPath(f.todo), nil); status != http.StatusNoContent {
		t.Fatalf("a bot removes a clean-up: %d", status)
	}
	if got := f.cleanupOf(f.owner, f.todo); got != nil {
		t.Fatalf("the clean-up is gone: %v", got)
	}
}

func TestACleanupIsPausedWhenItsOwnerCannotEditAnyMore(t *testing.T) {
	t.Parallel()
	cases := []rightsLost{
		{"demoted to viewer", "not_editor", func(t *testing.T, f automationFixture) {
			f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID+"/members/"+f.editor.id, obj{"role": "viewer"})
		}},
		{"removed from the board", "not_editor", func(t *testing.T, f automationFixture) {
			f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+f.boardID+"/members/"+f.editor.id, nil)
		}},
		{"deactivated", "inactive", func(t *testing.T, f automationFixture) {
			f.owner.expect(http.StatusOK, "PATCH", "/api/admin/users/"+f.editor.id, obj{"deactivated": true})
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newAutomationFixture(t)
			viewer := f.e.register("viewer")
			f.addBoardMember(viewer, "viewer")
			f.putCleanup(f.editor, http.StatusOK, f.todo, 5)
			c.lose(t, f)

			if got := f.cleanupOf(f.owner, f.todo); got["paused"] != true || got["paused_reason"] != c.reason {
				t.Fatalf("the clean-up says it is paused: %v", got)
			}
			if got := f.cleanupOf(viewer, f.todo); got["paused"] != true || got["paused_reason"] != nil {
				t.Fatalf("a viewer is told only that it is paused: %v", got)
			}
			if flags := f.listInView(viewer, f.todo); flags["cleanup_paused"] != true || flags["cleanup_days"] != float64(5) {
				t.Fatalf("the board view says so: %v", flags)
			}

			// An editor saving it again takes it over.
			f.putCleanup(f.owner, http.StatusOK, f.todo, 5)
			if got := f.cleanupOf(f.owner, f.todo); got["paused"] != false || objOf(t, got, "updated_by")["id"] != f.owner.id {
				t.Fatalf("after taking it over: %v", got)
			}
		})
	}
}

func TestDeletingAListDeletesItsCleanup(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.putCleanup(f.owner, http.StatusOK, f.todo, 5)
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.todo, obj{"archived": true})
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/lists/"+f.todo, nil)
	if got := f.e.count(`SELECT count(*) FROM list_cleanups`); got != 0 {
		t.Fatalf("%d clean-ups are left", got)
	}
}

func TestThePreviewCountsWhatTheCleanupWouldArchive(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	old := f.addCard(f.todo, "Old")
	older := f.addCard(f.todo, "Older")
	young := f.addCard(f.todo, "Young")
	template := f.addCard(f.todo, "Template")
	archived := f.addCard(f.todo, "Archived")
	elsewhere := f.addCard(f.done, "Elsewhere")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+template, obj{"is_template": true})
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+archived, obj{"archived": true})
	f.e.age(old, older, template, archived, elsewhere)
	if _, err := f.e.pool.Exec(t.Context(), `UPDATE cards SET list_entered_at = now() - interval '12 days' WHERE id = $1`, young); err != nil {
		t.Fatal(err)
	}

	preview := func(days string) float64 {
		return numOf(t, f.owner.expect(http.StatusOK, "GET", listCleanupPath(f.todo)+"/preview?days="+days, nil), "count")
	}
	if got := preview("30"); got != 2 {
		t.Fatalf("two open cards are past 30 days: %v", got)
	}
	if got := preview("10"); got != 3 {
		t.Fatalf("a card of 12 days counts from 10: %v", got)
	}
	if got := preview("365"); got != 0 {
		t.Fatalf("nothing is a year old: %v", got)
	}
	for _, days := range []string{"0", "366", "x", ""} {
		f.owner.expect(http.StatusBadRequest, "GET", listCleanupPath(f.todo)+"/preview?days="+days, nil)
	}
}

func TestABoardFromATemplateCopiesTheCleanupsOfItsOpenLists(t *testing.T) {
	t.Parallel()
	f := newTemplateWithRules(t)
	archived := listsOf(t, f.owner, f.boardID)
	if _, isOpen := archived["Old"]; isOpen {
		t.Fatal("the list Old is archived in this fixture")
	}
	f.putCleanup(f.owner, http.StatusOK, f.todo, 14)
	f.putCleanup(f.owner, http.StatusOK, f.third, 3)
	oldList := id(f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/lists", obj{"title": "Gone"}))
	f.putCleanup(f.owner, http.StatusOK, oldList, 9)
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+oldList, obj{"archived": true})
	f.e.age(f.addCard(f.todo, "Aged in the template"))

	// The editor makes the board, so the clean-ups run as the editor.
	newBoard := id(f.editor.expect(http.StatusCreated, "POST", "/api/boards", obj{"template_id": f.boardID}))
	lists := listsOf(t, f.editor, newBoard)
	if len(lists) != 3 {
		t.Fatalf("the open lists are copied: %v", lists)
	}
	for title, days := range map[string]float64{"To do": 14, "Later": 3} {
		got := f.cleanupOf(f.editor, lists[title])
		if got == nil || got["days"] != days || objOf(t, got, "updated_by")["id"] != f.editor.id {
			t.Fatalf("the clean-up of %q: %v", title, got)
		}
	}
	if got := f.cleanupOf(f.editor, lists["Done"]); got != nil {
		t.Fatalf("a list without one stays without: %v", got)
	}
	if got := f.e.count(`SELECT count(*) FROM list_cleanups k JOIN lists l ON l.id = k.list_id WHERE l.board_id = $1`, newBoard); got != 2 {
		t.Fatalf("the archived list's clean-up is not copied: %d", got)
	}
	if got := f.e.count(`SELECT count(*) FROM cards WHERE board_id = $1 AND list_entered_at < now() - interval '1 day'`, newBoard); got != 0 {
		t.Fatalf("the copied cards start their clock at the copy: %d", got)
	}
}

func TestABotThatMakesATeamBoardFromATemplateGetsNoCleanups(t *testing.T) {
	t.Parallel()
	f := newTemplateWithRules(t)
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"visibility": "instance"})
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"is_template": false})
	f.putCleanup(f.owner, http.StatusOK, f.todo, 14)
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"is_template": true})
	team := id(f.owner.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	botID, token := newBot(t, f.e, f.owner, "Builder", "")
	f.owner.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": botID, "role": "member"})
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/members", obj{"user_id": botID, "role": "viewer"})

	status, created := f.e.withToken(token, "POST", "/api/boards", obj{"template_id": f.boardID, "owner_team_id": team})
	if status != http.StatusCreated {
		t.Fatalf("the bot makes the board: %d %v", status, created)
	}
	if got := f.e.count(`SELECT count(*) FROM list_cleanups k JOIN lists l ON l.id = k.list_id WHERE l.board_id = $1`, id(created)); got != 0 {
		t.Fatalf("no clean-ups for a bot: %d", got)
	}
}

func TestATemplateBoardsListCanHaveACleanup(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"is_template": true})
	f.putCleanup(f.owner, http.StatusOK, f.todo, 14)
	if got := f.cleanupOf(f.owner, f.todo); got["days"] != float64(14) {
		t.Fatalf("the template's clean-up: %v", got)
	}
}
