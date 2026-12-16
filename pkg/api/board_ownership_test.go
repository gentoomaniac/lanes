package api_test

import (
	"net/http"
	"testing"
)

func TestOwnerTransfersTheBoardToAnAccountOrATeam(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, bob, cy, eve := e.register("ada"), e.register("bob"), e.register("cy"), e.register("eve")
	crew := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	boardID := createBoard(ada, obj{"title": "Roadmap"})
	transferPath := "/api/boards/" + boardID + "/transfer"
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/members", obj{"user_id": bob.id, "role": "editor"})
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/members", obj{"user_id": cy.id, "role": "viewer"})

	// Only the owner transfers.
	bob.expect(http.StatusForbidden, "POST", transferPath, obj{"user_id": bob.id})
	cy.expect(http.StatusForbidden, "POST", transferPath, obj{"user_id": cy.id})
	eve.expect(http.StatusNotFound, "POST", transferPath, obj{"user_id": eve.id})
	e.newClient().expect(http.StatusUnauthorized, "POST", transferPath, obj{"user_id": eve.id})
	// The target must exist, and a team must be one of the owner's.
	ada.expect(http.StatusBadRequest, "POST", transferPath, obj{"email": "nobody@example.com"})
	ada.expect(http.StatusBadRequest, "POST", transferPath, obj{})
	ada.expect(http.StatusNotFound, "POST", transferPath, obj{"team_id": id(eve.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Other"}))})

	// To an account: Bob owns it, Ada stays on it as an editor, and Bob's old row is gone.
	moved := ada.expect(http.StatusOK, "POST", transferPath, obj{"email": "bob@example.com"})
	if moved["owner_user_id"] != bob.id || moved["owner_team_id"] != nil || moved["created_by"] != ada.id {
		t.Fatalf("transferred board: %v", moved)
	}
	if got := bob.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)["my_role"]; got != "owner" {
		t.Errorf("new owner's role: %v", got)
	}
	if got := ada.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)["my_role"]; got != "editor" {
		t.Errorf("previous owner's role: %v", got)
	}
	ada.expect(http.StatusForbidden, "POST", transferPath, obj{"user_id": ada.id})
	var rows int
	err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM board_members WHERE board_id = $1 AND user_id = $2`, boardID, bob.id).Scan(&rows)
	if err != nil || rows != 0 {
		t.Errorf("the owner has %d member rows (%v)", rows, err)
	}

	// To a team: its members edit, its owners and admins own, the previous owner stays an editor.
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+crew+"/members", obj{"user_id": bob.id, "role": "member"})
	bob.expect(http.StatusOK, "POST", transferPath, obj{"team_id": crew})
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+crew+"/members", obj{"user_id": eve.id, "role": "member"})
	if got := eve.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)["my_role"]; got != "editor" {
		t.Errorf("team member's role: %v", got)
	}
	if got := ada.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)["my_role"]; got != "owner" {
		t.Errorf("team owner's role: %v", got)
	}
	if got := bob.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)["my_role"]; got != "editor" {
		t.Errorf("previous owner's role: %v", got)
	}
	view := ada.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)
	teams := listOf(t, view, "teams")
	if len(teams) != 1 || teams[0].(obj)["team_id"] != crew || teams[0].(obj)["source"] != "owner" {
		t.Errorf("teams of the board: %v", teams)
	}
}

func TestTransferToADeactivatedAccountIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, bob := e.register("ada"), e.register("bob")
	boardID := createBoard(ada, obj{"title": "Roadmap"})
	if _, err := e.pool.Exec(t.Context(), `UPDATE users SET deactivated = true WHERE id = $1`, bob.id); err != nil {
		t.Fatal(err)
	}
	ada.expect(http.StatusBadRequest, "POST", "/api/boards/"+boardID+"/transfer", obj{"user_id": bob.id})
}
