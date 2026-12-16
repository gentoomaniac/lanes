package api_test

import (
	"net/http"
	"testing"
)

// TestStrongestSourceWins: when access comes from several sources (an explicit row, a member
// team, the owning team) the effective role is the strongest, and removing one source leaves
// the others.
func TestStrongestSourceWins(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, bob := e.register("ada"), e.register("bob")
	crew := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	guests := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Guests"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+crew+"/members", obj{"user_id": bob.id, "role": "member"})
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+guests+"/members", obj{"user_id": bob.id, "role": "member"})
	boardID := createBoard(ada, obj{"title": "Mixed"})
	matrixFixture{e: e}.addMemberTeam(boardID, guests, "viewer")

	level := func() int {
		var level int
		err := e.pool.QueryRow(t.Context(), `SELECT board_access_level($1, $2)`, boardID, bob.id).Scan(&level)
		if err != nil {
			t.Fatal(err)
		}
		return level
	}
	if got := level(); got != levelViewer {
		t.Fatalf("through a viewer team: level %d", got)
	}
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/members", obj{"user_id": bob.id, "role": "editor"})
	if got := level(); got != levelEditor {
		t.Fatalf("explicit editor and viewer team: level %d", got)
	}
	ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID+"/members/"+bob.id, obj{"role": "viewer"})
	if got := level(); got != levelViewer {
		t.Fatalf("explicit viewer and viewer team: level %d", got)
	}
	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+boardID+"/members/"+bob.id, nil)
	ada.expect(http.StatusOK, "POST", "/api/boards/"+boardID+"/transfer", obj{"team_id": crew})
	if got := level(); got != levelEditor {
		t.Fatalf("a member of the owning team and a viewer team: level %d", got)
	}
}
