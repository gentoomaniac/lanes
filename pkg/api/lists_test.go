package api_test

import (
	"net/http"
	"testing"
)

func TestListCanOnlyBeDeletedWhenArchivedAndTakesItsCardsAlong(t *testing.T) {
	e := newEnv(t)
	f := newBoardFixture(e)
	card := f.addCard(f.done, "goes with the list")
	observer := e.register("observer")
	f.owner.expect(http.StatusCreated, "POST", f.boardViewPath+"/members", obj{"user_id": observer.id, "role": "observer"})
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
	if len(archived["lists"].([]any)) != 0 || len(archived["cards"].([]any)) != 0 {
		t.Fatalf("nothing should be left: %v", archived)
	}
	f.owner.expect(http.StatusNotFound, "DELETE", "/api/lists/"+f.done, nil)
}
