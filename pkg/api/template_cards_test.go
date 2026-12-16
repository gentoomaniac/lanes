package api_test

import (
	"net/http"
	"slices"
	"testing"
	"time"
)

func TestEditorsMarkCardsAsTemplatesAndViewersCannot(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	editor := e.register("editor")
	viewer := e.register("viewer")
	f.addBoardMember(editor, "editor")
	f.addBoardMember(viewer, "viewer")
	card := f.addCard(f.todo, "Bug report")

	viewer.expect(http.StatusForbidden, "PATCH", "/api/cards/"+card, obj{"is_template": true})
	marked := editor.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"is_template": true})
	if marked["is_template"] != true {
		t.Fatalf("not marked: %v", marked)
	}
	for _, c := range listOf(t, f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil), "cards") {
		if c.(obj)["is_template"] != true {
			t.Fatalf("the board view lacks the mark: %v", c)
		}
	}
	editor.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"is_template": false})
}

func TestTemplateCardsAreSkippedByDueRemindersAndComeLastInSearch(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	bob := e.register("bob")
	f.addBoardMember(bob, "editor")
	template := f.addCard(f.todo, "Bug: report template")
	plain := f.addCard(f.todo, "Bug: crash")
	f.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+template+"/members/"+bob.id, nil)
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+template, obj{"due_at": dueIn(2 * time.Hour), "is_template": true})
	before := len(e.notificationKindsInDB(bob.id))

	e.runJobs()
	if got := e.notificationKindsInDB(bob.id)[before:]; slices.Contains(got, "card_due_soon") {
		t.Fatalf("a template card is not reminded of: %v", got)
	}

	// The template is the most recently updated, which would put it first without the rule.
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+template, obj{"description": "touched"})
	found := f.owner.expectList(http.StatusOK, "GET", "/api/search?q=bug", nil)
	if len(found) != 2 || found[0]["id"] != plain || found[1]["id"] != template {
		t.Fatalf("search order: %v", found)
	}
}
