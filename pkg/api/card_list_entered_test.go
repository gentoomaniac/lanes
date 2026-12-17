package api_test

import (
	"net/http"
	"testing"
)

// age sets the time the cards entered their list to 40 days ago.
func (e *env) age(cardIDs ...string) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.t.Context(), `UPDATE cards SET list_entered_at = now() - interval '40 days' WHERE id = ANY($1)`, cardIDs); err != nil {
		e.t.Fatal(err)
	}
}

// isAged says whether the card still has the time age gave it.
func (e *env) isAged(cardID string) bool {
	e.t.Helper()
	return e.count(`SELECT count(*) FROM cards WHERE id = $1 AND list_entered_at < now() - interval '30 days'`, cardID) == 1
}

// expectAged and expectRestarted check the clock of the card after something happened to it.
func (e *env) expectAged(what, cardID string) {
	e.t.Helper()
	if !e.isAged(cardID) {
		e.t.Errorf("%s restarted the clock of the card, it should not have", what)
	}
}

func (e *env) expectRestarted(what, cardID string) {
	e.t.Helper()
	if e.isAged(cardID) {
		e.t.Errorf("%s did not restart the clock of the card", what)
	}
}

func TestACardEntersItsListWhenItIsCreatedMovedCopiedOrRestored(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	e := f.e

	card := f.addCard(f.todo, "Card")
	other := f.addCard(f.todo, "Other")
	e.expectRestarted("creating the card", card)

	e.age(card)
	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+card+"/move", obj{"list_id": f.todo, "index": 0})
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"title": "Renamed", "archived": false})
	e.expectAged("moving within the list and editing the card", card)
	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+card+"/move", obj{"list_id": f.done, "index": 0})
	e.expectRestarted("moving to another list", card)

	e.age(card)
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"archived": true})
	e.expectAged("archiving the card", card)
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"archived": false})
	e.expectRestarted("restoring the card", card)

	e.age(other)
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+other, obj{"is_template": true})
	e.expectAged("making the card a template", other)
	copied := id(f.owner.expect(http.StatusCreated, "POST", "/api/lists/"+f.done+"/cards", obj{"template_id": other}))
	e.expectRestarted("a copy of a template card", copied)
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+other, obj{"is_template": false})
	e.expectRestarted("making a template card normal", other)
}

func TestAnAutomationsMoveAndCopyEnterTheCardIntoTheirList(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.putRuleAsOwner(f.todo, obj{"kind": "copy", "list_id": f.third}, obj{"kind": "move", "list_id": f.done})

	moved := id(f.createIn(f.owner, f.todo, "Card"))
	copied := f.cardsIn(f.third)
	if len(copied) != 1 || f.cardsIn(f.done)[0] != "Card" {
		t.Fatalf("the rule copied to %v and moved to %v", copied, f.cardsIn(f.done))
	}
	f.e.expectRestarted("the move of the rule", moved)
	var copyID string
	if err := f.e.pool.QueryRow(t.Context(), `SELECT id FROM cards WHERE list_id = $1`, f.third).Scan(&copyID); err != nil {
		t.Fatal(err)
	}
	f.e.expectRestarted("the copy of the rule", copyID)
}

func TestARestoredListOrBoardRestartsTheClocksOfItsOpenCards(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	e := f.e
	open := f.addCard(f.todo, "Open")
	archivedCard := f.addCard(f.todo, "Archived")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+archivedCard, obj{"archived": true})
	elsewhere := f.addCard(f.done, "In another list")
	e.age(open, archivedCard, elsewhere)

	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.todo, obj{"archived": false, "title": "To do"})
	e.expectAged("sending archived: false for a list that is open", open)

	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.todo, obj{"archived": true})
	e.expectAged("archiving the list", open)
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.todo, obj{"archived": false})
	e.expectRestarted("restoring the list", open)
	e.expectAged("restoring the list, for a card that is archived", archivedCard)
	e.expectAged("restoring the list, for a card of another list", elsewhere)

	e.age(open, elsewhere)
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"archived": false, "title": "Work"})
	e.expectAged("sending archived: false for a board that is open", open)
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"archived": true})
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"archived": false})
	e.expectRestarted("restoring the board", open)
	e.expectRestarted("restoring the board, for a card of any list", elsewhere)
	e.expectAged("restoring the board, for a card that is archived", archivedCard)

	e.age(open, elsewhere)
	f.owner.expect(http.StatusOK, "PATCH", "/api/admin/boards/"+f.boardID, obj{"archived": true})
	e.expectAged("an admin archiving the board", open)
	f.owner.expect(http.StatusOK, "PATCH", "/api/admin/boards/"+f.boardID, obj{"archived": false})
	e.expectRestarted("an admin restoring the board", open)
	e.expectRestarted("an admin restoring the board, for a card of any list", elsewhere)
}

func TestACardMovedOutOfTheInboxAndACopyOfATemplateBoardStartTheirClock(t *testing.T) {
	t.Parallel()
	f := newMoveFixture(t)
	f.e.age(f.cardID)
	f.move(http.StatusOK, f.todo, nil)
	f.e.expectRestarted("moving the card out of the inbox", f.cardID)

	template := f.addCard(f.done, "In the template")
	f.e.age(template)
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"is_template": true})
	newBoard := id(f.owner.expect(http.StatusCreated, "POST", "/api/boards", obj{"template_id": f.boardID}))
	if got := f.e.count(`SELECT count(*) FROM cards WHERE board_id = $1 AND list_entered_at < now() - interval '30 days'`, newBoard); got != 0 {
		t.Errorf("%d cards of a board made from a template have the time of the template's cards", got)
	}
	f.e.expectAged("copying the board", template)
}
