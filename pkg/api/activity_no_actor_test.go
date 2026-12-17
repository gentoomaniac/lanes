package api_test

import (
	"net/http"
	"slices"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/api"
)

// An entry nobody made (the automation of a team board) is stored without a user, tells the
// watchers like any other entry, leaves out those in ExceptUsers, and every reader lists it.
func TestActivityWithoutActorIsStoredNotifiedAndListed(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	bob := e.register("bob")
	f.addBoardMember(bob, "editor")
	cardID := f.addCard(f.todo, "Card")
	bob.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+cardID+"/watch", nil)
	ownerBefore, bobBefore := len(e.notificationKindsInDB(f.owner.id)), len(e.notificationKindsInDB(bob.id))
	data := obj{"from_list_id": f.todo, "to_list_id": f.done, "automation_list_id": f.todo}

	if err := api.RecordActivityWithoutActor(t.Context(), e.pool, f.boardID, cardID, "card_moved", data, []string{f.owner.id}); err != nil {
		t.Fatal(err)
	}
	if n := e.count(`SELECT count(*) FROM activity WHERE card_id = $1 AND kind = 'card_moved' AND user_id IS NULL`, cardID); n != 1 {
		t.Fatalf("%d entries without a user, want 1", n)
	}
	// Nobody is the actor, so nobody is left out for being it; ExceptUsers leaves out the owner.
	if got := e.notificationKindsInDB(bob.id)[bobBefore:]; !slices.Equal(got, []string{"card_moved"}) {
		t.Errorf("watcher got %v", got)
	}
	if got := e.notificationKindsInDB(f.owner.id)[ownerBefore:]; len(got) != 0 {
		t.Errorf("the excepted user got %v", got)
	}
	if entry := notificationsOf(bob, "")[0]; entry["actor"] != nil || entry["kind"] != "card_moved" {
		t.Errorf("notification entry: %v", entry)
	}

	boardItems := objsOf(t, f.owner.expect(http.StatusOK, "GET", f.boardViewPath+"/activity", nil), "items")
	if len(boardItems) == 0 || boardItems[0]["kind"] != "card_moved" || boardItems[0]["user_id"] != nil || boardItems[0]["user_name"] != nil {
		t.Errorf("board activity: %v", boardItems)
	}
	listed := 0
	for _, item := range objsOf(t, f.owner.expect(http.StatusOK, "GET", "/api/cards/"+cardID+"/activity", nil), "items") {
		if item["kind"] == "card_moved" && item["user_id"] == nil {
			listed++
		}
	}
	if listed != 1 {
		t.Errorf("the card feed lists %d entries without a user, want 1", listed)
	}
}

// The archive lane reads who archived a card from the card_archived entry; one without a user gives
// no archiver and still the time.
func TestArchiveLaneListsACardArchivedWithoutActor(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	cardID := f.addCard(f.todo, "Old")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+cardID, obj{"archived": true})
	if err := api.RecordActivityWithoutActor(t.Context(), e.pool, f.boardID, cardID, "card_archived", obj{"automation_list_id": f.todo}, nil); err != nil {
		t.Fatal(err)
	}
	cards := objsOf(t, f.owner.expect(http.StatusOK, "GET", f.boardViewPath+"/archived?kind=cards", nil), "cards")
	if len(cards) != 1 || cards[0]["archived_by"] != nil || cards[0]["archived_at"] == nil {
		t.Errorf("archive lane: %v", cards)
	}
}
