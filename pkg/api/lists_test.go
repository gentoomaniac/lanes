package api_test

import (
	"net/http"
	"testing"
)

func TestListCanOnlyBeDeletedWhenArchivedAndTakesItsCardsAlong(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	card := f.addCard(f.done, "goes with the list")
	observer := e.register("observer")
	f.owner.expect(http.StatusCreated, "POST", f.boardViewPath+"/members", obj{"user_id": observer.id, "role": "viewer"})
	stream := f.owner.mustOpenStream(f.boardID)

	f.owner.expect(http.StatusConflict, "DELETE", "/api/lists/"+f.done, nil)
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.done, obj{"archived": true})
	stream.next() // list.updated
	observer.expect(http.StatusForbidden, "DELETE", "/api/lists/"+f.done, nil)
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/lists/"+f.done, nil)

	if got := stream.next(); got["type"] != "list.deleted" || got["list_id"] != f.done {
		t.Fatalf("event after the delete: %v", got)
	}
	f.owner.expect(http.StatusNotFound, "GET", "/api/cards/"+card, nil)
	archived := f.owner.expect(http.StatusOK, "GET", f.boardViewPath+"/archived", nil)
	if len(listOf(t, archived, "lists")) != 0 || len(listOf(t, archived, "cards")) != 0 {
		t.Fatalf("nothing should be left: %v", archived)
	}
	f.owner.expect(http.StatusNotFound, "DELETE", "/api/lists/"+f.done, nil)
}

func TestListCanBeMarkedAsDoneList(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	observer := e.register("observer")
	f.owner.expect(http.StatusCreated, "POST", f.boardViewPath+"/members", obj{"user_id": observer.id, "role": "viewer"})
	stream := f.owner.mustOpenStream(f.boardID)

	if f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.done, obj{"title": "Shipped"})["is_done"] != false {
		t.Fatal("lists start as normal lists")
	}
	stream.next() // list.updated
	observer.expectStatus(http.StatusForbidden, "PATCH", "/api/lists/"+f.done, obj{"is_done": true})
	if f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.done, obj{"is_done": true})["is_done"] != true {
		t.Fatal("is_done was not set")
	}
	if got := stream.next(); got["type"] != "list.updated" || got["list_id"] != f.done {
		t.Fatalf("event: %v", got)
	}

	// A patch that leaves the flag out keeps it.
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.done, obj{"title": "Released"})
	for _, l := range listOf(t, f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil), "lists") {
		if l.(obj)["id"] == f.done && l.(obj)["is_done"] != true {
			t.Fatalf("board view: %v", l)
		}
	}
}
