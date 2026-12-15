package api_test

import (
	"net/http"
	"testing"
)

func createBoard(c *client, fields obj) string {
	c.t.Helper()
	return id(c.expect(http.StatusCreated, "POST", "/api/boards", fields))
}

func TestNewBoardHasDefaultLabelsAndCreatorIsAdmin(t *testing.T) {
	e := newEnv(t)
	ada := e.register("ada")

	boardID := createBoard(ada, obj{"title": "Roadmap"})
	view := ada.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)

	if view["my_role"] != "admin" {
		t.Fatalf("creator should be admin: %v", view["my_role"])
	}
	if got := len(view["labels"].([]any)); got != 6 {
		t.Fatalf("want 6 default labels, got %d", got)
	}
	board := view["board"].(obj)
	if board["visibility"] != "private" || board["team_id"] != nil {
		t.Fatalf("defaults wrong: %v", board)
	}
	ada.expect(http.StatusBadRequest, "POST", "/api/boards", obj{"title": "  "})
	ada.expect(http.StatusBadRequest, "POST", "/api/boards", obj{"title": "No team", "visibility": "team"})
}

func TestPrivateBoardIsHiddenFromOtherUsers(t *testing.T) {
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	boardID := createBoard(ada, obj{"title": "Secret"})

	bob.expect(http.StatusNotFound, "GET", "/api/boards/"+boardID, nil)
	bob.expect(http.StatusNotFound, "PATCH", "/api/boards/"+boardID, obj{"title": "Mine now"})
	e.newClient().expect(http.StatusUnauthorized, "GET", "/api/boards/"+boardID, nil)
}

func TestTeamMemberReadsTeamBoardAndTeamAdminAdministersIt(t *testing.T) {
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	cy := e.register("cy")
	dee := e.register("dee")

	teamID := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+teamID+"/members", obj{"user_id": bob.id, "role": "member"})
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+teamID+"/members", obj{"user_id": cy.id, "role": "admin"})
	boardID := createBoard(ada, obj{"title": "Sprint", "team_id": teamID, "visibility": "team"})

	view := bob.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)
	if view["my_role"] != "member" {
		t.Fatalf("team member should be board member: %v", view["my_role"])
	}
	if got := len(view["members"].([]any)); got != 3 {
		t.Fatalf("board should list the 3 team members, got %d", got)
	}
	bob.expect(http.StatusForbidden, "PATCH", "/api/boards/"+boardID, obj{"title": "Renamed"})
	cy.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"title": "Renamed"})
	dee.expect(http.StatusNotFound, "GET", "/api/boards/"+boardID, nil)
	dee.expect(http.StatusNotFound, "POST", "/api/boards", obj{"title": "x", "team_id": teamID, "visibility": "team"})

	// Switching the board to private hides it from team members without a board role.
	ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"visibility": "private"})
	bob.expect(http.StatusNotFound, "GET", "/api/boards/"+boardID, nil)
}

func TestObserverCannotEdit(t *testing.T) {
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	boardID := createBoard(ada, obj{"title": "Shared"})

	ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/members", obj{"email": "bob@example.com", "role": "observer"})
	bob.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)
	bob.expect(http.StatusForbidden, "POST", "/api/boards/"+boardID+"/labels", obj{"name": "Bug", "color": "red"})
	bob.expect(http.StatusForbidden, "PATCH", "/api/boards/"+boardID, obj{"title": "Mine"})

	ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID+"/members/"+bob.id, obj{"role": "member"})
	bob.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/labels", obj{"name": "Bug", "color": "red"})
	bob.expect(http.StatusForbidden, "POST", "/api/boards/"+boardID+"/members", obj{"email": "ada@example.com", "role": "admin"})

	ada.expect(http.StatusConflict, "DELETE", "/api/boards/"+boardID+"/members/"+ada.id, nil)
	bob.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+boardID+"/members/"+bob.id, nil)
	bob.expect(http.StatusNotFound, "GET", "/api/boards/"+boardID, nil)
}

func TestPublicBoardIsReadableLoggedOutButNotWritable(t *testing.T) {
	e := newEnv(t)
	ada := e.register("ada")
	boardID := createBoard(ada, obj{"title": "Open", "visibility": "public"})

	visitor := e.newClient()
	view := visitor.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)
	if view["my_role"] != "observer" {
		t.Fatalf("visitor should be observer: %v", view["my_role"])
	}
	visitor.expect(http.StatusUnauthorized, "POST", "/api/boards/"+boardID+"/labels", obj{"color": "red"})

	bob := e.register("bob")
	bob.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)
	bob.expect(http.StatusForbidden, "POST", "/api/boards/"+boardID+"/labels", obj{"color": "red"})
}

func TestBoardListingGroupsBoards(t *testing.T) {
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")

	teamID := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+teamID+"/members", obj{"user_id": bob.id, "role": "member"})
	personal := createBoard(ada, obj{"title": "Mine"})
	createBoard(ada, obj{"title": "Team board", "team_id": teamID, "visibility": "team"})
	sharedWithBob := createBoard(ada, obj{"title": "For Bob"})
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+sharedWithBob+"/members", obj{"user_id": bob.id, "role": "member"})
	ada.expectStatus(http.StatusNoContent, "PUT", "/api/boards/"+personal+"/star", nil)

	listing := ada.expect(http.StatusOK, "GET", "/api/boards", nil)
	if len(listing["personal"].([]any)) != 2 || len(listing["starred"].([]any)) != 1 {
		t.Fatalf("ada's listing wrong: %v", listing)
	}
	teams := listing["teams"].([]any)
	if len(teams) != 1 || len(teams[0].(obj)["boards"].([]any)) != 1 {
		t.Fatalf("ada's team boards wrong: %v", teams)
	}

	listing = bob.expect(http.StatusOK, "GET", "/api/boards", nil)
	if len(listing["personal"].([]any)) != 0 || len(listing["shared"].([]any)) != 1 {
		t.Fatalf("bob's listing wrong: %v", listing)
	}
	if len(listing["teams"].([]any)[0].(obj)["boards"].([]any)) != 1 {
		t.Fatalf("bob should see the team board: %v", listing)
	}

	ada.expect(http.StatusOK, "PATCH", "/api/boards/"+personal, obj{"archived": true})
	if got := len(ada.expect(http.StatusOK, "GET", "/api/boards", nil)["personal"].([]any)); got != 1 {
		t.Fatalf("archived board should leave the listing, got %d personal", got)
	}
	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+personal, nil)
	ada.expect(http.StatusNotFound, "GET", "/api/boards/"+personal, nil)
}

func TestLabelsCanBeEdited(t *testing.T) {
	e := newEnv(t)
	ada := e.register("ada")
	boardID := createBoard(ada, obj{"title": "Labels"})

	created := ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/labels", obj{"name": "Bug", "color": "red"})
	updated := ada.expect(http.StatusOK, "PATCH", "/api/labels/"+id(created), obj{"name": "Defect"})
	if updated["name"] != "Defect" || updated["color"] != "red" {
		t.Fatalf("label not updated: %v", updated)
	}
	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/labels/"+id(created), nil)
	if got := len(ada.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)["labels"].([]any)); got != 6 {
		t.Fatalf("want 6 labels after delete, got %d", got)
	}
}
