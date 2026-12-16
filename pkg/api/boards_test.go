package api_test

import (
	"net/http"
	"strings"
	"testing"
)

func createBoard(c *client, fields obj) string {
	c.t.Helper()
	return id(c.expect(http.StatusCreated, "POST", "/api/boards", fields))
}

func TestNewBoardHasDefaultLabelsAndCreatorIsOwner(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")

	boardID := createBoard(ada, obj{"title": "Roadmap"})
	view := ada.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)

	if view["my_role"] != "owner" {
		t.Fatalf("creator should be the owner: %v", view["my_role"])
	}
	if got := len(view["labels"].([]any)); got != 6 {
		t.Fatalf("want 6 default labels, got %d", got)
	}
	board := view["board"].(obj)
	if board["visibility"] != "members" || board["owner_team_id"] != nil || board["owner_user_id"] != ada.id || board["created_by"] != ada.id {
		t.Fatalf("defaults wrong: %v", board)
	}
	ada.expect(http.StatusBadRequest, "POST", "/api/boards", obj{"title": "  "})
	ada.expect(http.StatusBadRequest, "POST", "/api/boards", obj{"title": "No team", "visibility": "team"})
}

func TestPrivateBoardIsHiddenFromOtherUsers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	boardID := createBoard(ada, obj{"title": "Secret"})

	bob.expect(http.StatusNotFound, "GET", "/api/boards/"+boardID, nil)
	bob.expect(http.StatusNotFound, "PATCH", "/api/boards/"+boardID, obj{"title": "Mine now"})
	e.newClient().expect(http.StatusUnauthorized, "GET", "/api/boards/"+boardID, nil)
}

func TestTeamMembersEditTheirTeamsBoardAndTeamAdminsOwnIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	cy := e.register("cy")
	dee := e.register("dee")

	teamID := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+teamID+"/members", obj{"user_id": bob.id, "role": "member"})
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+teamID+"/members", obj{"user_id": cy.id, "role": "admin"})
	boardID := createBoard(ada, obj{"title": "Sprint", "owner_team_id": teamID})

	view := bob.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)
	if view["my_role"] != "editor" {
		t.Fatalf("team member should be a board editor: %v", view["my_role"])
	}
	if got := len(view["members"].([]any)); got != 3 {
		t.Fatalf("board should list the 3 team members, got %d", got)
	}
	bob.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"title": "Renamed"})
	dee.expect(http.StatusNotFound, "GET", "/api/boards/"+boardID, nil)
	dee.expect(http.StatusNotFound, "POST", "/api/boards", obj{"title": "x", "owner_team_id": teamID})

	// The team's owners and admins are "the owner"; the other members edit only.
	if got := cy.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)["my_role"]; got != "owner" {
		t.Fatalf("team admin's role: %v", got)
	}
	bob.expect(http.StatusForbidden, "PATCH", "/api/boards/"+boardID, obj{"visibility": "world"})
	cy.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, cy.makeWorld())
	bob.expect(http.StatusForbidden, "DELETE", "/api/boards/"+boardID, nil)
	cy.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+boardID, nil)
}

func TestObserverCannotEdit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	boardID := createBoard(ada, obj{"title": "Shared"})

	ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/members", obj{"email": "bob@example.com", "role": "viewer"})
	bob.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)
	bob.expect(http.StatusForbidden, "POST", "/api/boards/"+boardID+"/labels", obj{"name": "Bug", "color": "red"})
	bob.expect(http.StatusForbidden, "PATCH", "/api/boards/"+boardID, obj{"title": "Mine"})

	ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID+"/members/"+bob.id, obj{"role": "editor"})
	bob.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/labels", obj{"name": "Bug", "color": "red"})
	bob.expect(http.StatusBadRequest, "POST", "/api/boards/"+boardID+"/members", obj{"email": "ada@example.com", "role": "admin"})
	bob.expect(http.StatusConflict, "POST", "/api/boards/"+boardID+"/members", obj{"email": "ada@example.com", "role": "viewer"})
	bob.expect(http.StatusForbidden, "PATCH", "/api/boards/"+boardID, obj{"visibility": "instance"})
	bob.expect(http.StatusForbidden, "DELETE", "/api/boards/"+boardID, nil)

	ada.expect(http.StatusConflict, "DELETE", "/api/boards/"+boardID+"/members/"+ada.id, nil)
	bob.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+boardID+"/members/"+bob.id, nil)
	bob.expect(http.StatusNotFound, "GET", "/api/boards/"+boardID, nil)
}

func TestPublicBoardIsReadableLoggedOutButNotWritable(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	boardID := createBoard(ada, obj{"title": "Open", "visibility": "world"})

	visitor := e.newClient()
	view := visitor.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)
	if view["my_role"] != "reader" {
		t.Fatalf("visitor should be a reader: %v", view["my_role"])
	}
	visitor.expect(http.StatusUnauthorized, "POST", "/api/boards/"+boardID+"/labels", obj{"color": "red"})

	bob := e.register("bob")
	bob.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)
	bob.expect(http.StatusForbidden, "POST", "/api/boards/"+boardID+"/labels", obj{"color": "red"})
}

func TestBoardListingGroupsBoards(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")

	teamID := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+teamID+"/members", obj{"user_id": bob.id, "role": "member"})
	personal := createBoard(ada, obj{"title": "Mine"})
	createBoard(ada, obj{"title": "Team board", "owner_team_id": teamID})
	sharedWithBob := createBoard(ada, obj{"title": "For Bob"})
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+sharedWithBob+"/members", obj{"user_id": bob.id, "role": "editor"})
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
	t.Parallel()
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

func TestBoardCreatedWithAnUpperCaseTeamIDBelongsToTheTeam(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	teamID := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))

	board := ada.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Sprint", "owner_team_id": strings.ToUpper(teamID)})
	if board["owner_team_id"] != teamID {
		t.Fatalf("owner_team_id %v, want %s", board["owner_team_id"], teamID)
	}
}
