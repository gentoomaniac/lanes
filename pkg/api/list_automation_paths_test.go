package api_test

import (
	"net/http"
	"strings"
	"testing"
)

// expectNoRun checks that the card was not touched by the automation of its list.
func (f automationFixture) expectNoRun(t *testing.T, what, cardID string) {
	t.Helper()
	if f.runOf(cardID) != nil || f.card(cardID)["marker"] != nil {
		t.Fatalf("%s: the automation ran: %v", what, f.card(cardID))
	}
}

func TestAutomationRunsOnlyForCardsThatAreAdded(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	oldList := createList(f.owner, f.boardID, "Old")
	reordered := f.addCard(f.todo, "First")
	f.addCard(f.todo, "Second")
	f.putRuleAsOwner(f.todo, f.markerAction("✅"))

	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+reordered+"/move", obj{"list_id": f.todo, "index": 1})
	f.expectNoRun(t, "reorder within the list", reordered)
	// The same with the id in upper case: still no arrival and no move entry.
	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+reordered+"/move", obj{"list_id": strings.ToUpper(f.todo), "index": 0})
	f.expectNoRun(t, "reorder with an upper case list id", reordered)
	for _, kind := range f.activityKindsOf(reordered) {
		if kind == "card_moved" {
			t.Fatal("a reorder records a move")
		}
	}

	restored := f.addCard(f.done, "Restored")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+restored, obj{"archived": true})
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+restored, obj{"archived": false})
	f.expectNoRun(t, "restore", restored)

	hidden := f.addCard(oldList, "Hidden by its list")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+hidden, obj{"archived": true})
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+oldList, obj{"archived": true})
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+hidden, obj{"archived": false})
	if got := f.card(hidden); got["list_id"] != f.todo || got["marker"] != nil || f.runOf(hidden) != nil {
		t.Fatalf("a restore into the first open list is no arrival: %v", got)
	}

	archived := f.addCard(f.done, "Archived")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+archived, obj{"archived": true})
	f.moveCardTo(f.owner, archived, f.todo)
	f.expectNoRun(t, "an archived card moved there by the API", archived)

	template := f.addCard(f.done, "Template")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+template, obj{"is_template": true})
	f.moveCardTo(f.owner, template, f.todo)
	f.expectNoRun(t, "a template card moved there", template)

	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.todo, obj{"archived": true})
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.todo, obj{"archived": false})
	f.owner.expect(http.StatusOK, "POST", "/api/lists/"+f.todo+"/move", obj{"index": 2})
	for _, card := range []string{reordered, hidden} {
		f.expectNoRun(t, "a list that is archived and restored or moved", card)
	}
}

func TestAutomationRunsForACardMadeFromATemplateAndForATokenOfABot(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	template := f.addCard(f.done, "Bug report")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+template, obj{"is_template": true})
	f.putRuleAsOwner(f.todo, f.markerAction("✅"))

	copied := f.owner.expect(http.StatusCreated, "POST", "/api/lists/"+f.todo+"/cards", obj{"template_id": template})
	if copied["marker"] != "✅" {
		t.Fatalf("a card from a template card: %v", copied)
	}

	botID, token := newBot(t, f.e, f.owner, "Triage", "")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/members", obj{"user_id": botID, "role": "editor"})
	status, created := f.e.withToken(token, "POST", "/api/lists/"+f.todo+"/cards", obj{"title": "From a bot"})
	if status != http.StatusCreated || created["marker"] != "✅" {
		t.Fatalf("a token that creates a card: %d %v", status, created)
	}
	status, moved := f.e.withToken(token, "POST", "/api/cards/"+f.addCard(f.done, "To move")+"/move", obj{"list_id": f.todo, "index": 0})
	if status != http.StatusOK || moved["automation_ran"] != true {
		t.Fatalf("a token that moves a card: %d %v", status, moved)
	}
}

func TestBoardFromATemplateGetsNoAutomations(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.putRuleAsOwner(f.todo, f.markerAction("✅"))
	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID, obj{"is_template": true})

	newBoard := id(f.owner.expect(http.StatusCreated, "POST", "/api/boards", obj{"template_id": f.boardID}))
	for _, l := range objsOf(t, f.owner.expect(http.StatusOK, "GET", "/api/boards/"+newBoard, nil), "lists") {
		if l["has_automation"] != false {
			t.Fatalf("a list of the new board has a rule: %v", l)
		}
		f.owner.expect(http.StatusNotFound, "GET", f.automationPath(id(l)), nil)
	}
}

func TestMoveWithAnUpperCaseListIdRecordsTheIdInTheDatabasesSpelling(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	card := f.addCard(f.todo, "Mover")
	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+card+"/move", obj{"list_id": strings.ToUpper(f.done), "index": 0})
	moved := f.activityOf(card)[0]
	if moved["kind"] != "card_moved" || objOf(t, moved, "data")["to_list_id"] != f.done {
		t.Fatalf("the entry: %v", moved)
	}
}
