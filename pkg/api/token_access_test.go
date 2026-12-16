package api_test

import (
	"net/http"
	"testing"
)

// TestTokensGetTheSameBoardAccessAsSessions: a token acts as its user, so the roles apply to it
// exactly as to the user's browser session, and a demotion reaches it at once.
func TestTokensGetTheSameBoardAccessAsSessions(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, bob, eve := e.register("ada"), e.register("bob"), e.register("eve")
	boardID := createBoard(ada, obj{"title": "Roadmap"})
	path := "/api/boards/" + boardID
	ada.expect(http.StatusCreated, "POST", path+"/members", obj{"user_id": bob.id, "role": "editor"})
	bobToken, eveToken := createToken(t, bob, "agent", nil), createToken(t, eve, "agent", nil)

	label := obj{"color": "red"}
	if status, _ := e.withToken(bobToken, "POST", path+"/labels", label); status != http.StatusCreated {
		t.Fatalf("an editor's token writes: %d", status)
	}
	if status, _ := e.withToken(bobToken, "PATCH", path, obj{"visibility": "world"}); status != http.StatusForbidden {
		t.Fatalf("an editor's token changes the visibility: %d", status)
	}
	if status, _ := e.withToken(eveToken, "GET", path, nil); status != http.StatusNotFound {
		t.Fatalf("a stranger's token reads a members board: %d", status)
	}

	ada.expect(http.StatusOK, "PATCH", path+"/members/"+bob.id, obj{"role": "viewer"})
	if status, _ := e.withToken(bobToken, "POST", path+"/labels", label); status != http.StatusForbidden {
		t.Fatalf("a demoted editor's token writes: %d", status)
	}
	if status, _ := e.withToken(bobToken, "GET", path, nil); status != http.StatusOK {
		t.Fatalf("a viewer's token reads: %d", status)
	}
	ada.expectStatus(http.StatusNoContent, "DELETE", path+"/members/"+bob.id, nil)
	if status, _ := e.withToken(bobToken, "GET", path, nil); status != http.StatusNotFound {
		t.Fatalf("a removed member's token reads: %d", status)
	}
}
