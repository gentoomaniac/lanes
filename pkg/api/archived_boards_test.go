package api_test

import (
	"net/http"
	"testing"
)

func TestArchivedBoardsAreListedForTheirMembersAndCanBeRestoredOrDeleted(t *testing.T) {
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	cy := e.register("cy")
	outsider := e.register("outsider")
	teamID := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+teamID+"/members", obj{"user_id": bob.id, "role": "member"})
	teamBoard := createBoard(ada, obj{"title": "Team board", "team_id": teamID, "visibility": "team"})
	privateBoard := createBoard(ada, obj{"title": "Private board"})
	publicBoard := createBoard(ada, obj{"title": "Public board", "visibility": "public"})
	createBoard(ada, obj{"title": "Still open"})
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+privateBoard+"/members", obj{"user_id": cy.id, "role": "observer"})
	for _, boardID := range []string{teamBoard, privateBoard, publicBoard} {
		ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"archived": true})
	}

	roles := func(c *client) map[string]string {
		got := map[string]string{}
		for _, b := range c.expectList(http.StatusOK, "GET", "/api/boards/archived", nil) {
			got[b["title"].(string)] = b["my_role"].(string)
		}
		return got
	}
	adaRoles := roles(ada)
	if len(adaRoles) != 3 || adaRoles["Team board"] != "admin" || adaRoles["Private board"] != "admin" || adaRoles["Public board"] != "admin" {
		t.Fatalf("ada's archived boards: %v", adaRoles)
	}
	if got := roles(bob); len(got) != 1 || got["Team board"] != "member" {
		t.Fatalf("bob should only see the team board, as a member: %v", got)
	}
	if got := roles(cy); len(got) != 1 || got["Private board"] != "observer" {
		t.Fatalf("cy should only see the board he was added to: %v", got)
	}
	if got := roles(outsider); len(got) != 0 {
		t.Fatalf("an outsider sees no archived boards, not even public ones: %v", got)
	}
	e.newClient().expect(http.StatusUnauthorized, "GET", "/api/boards/archived", nil)

	// They stay out of the normal listing until restored.
	for _, c := range []*client{ada, bob} {
		listing := c.expect(http.StatusOK, "GET", "/api/boards", nil)
		for _, group := range []string{"personal", "shared", "starred"} {
			for _, b := range listing[group].([]any) {
				if b.(obj)["archived"] == true {
					t.Fatalf("archived board in the %s group: %v", group, b)
				}
			}
		}
	}

	bob.expect(http.StatusForbidden, "PATCH", "/api/boards/"+teamBoard, obj{"archived": false})
	ada.expect(http.StatusOK, "PATCH", "/api/boards/"+teamBoard, obj{"archived": false})
	if got := roles(ada); len(got) != 2 || got["Team board"] != "" {
		t.Fatalf("restored board still archived: %v", got)
	}
	cy.expect(http.StatusForbidden, "DELETE", "/api/boards/"+privateBoard, nil)
	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+privateBoard, nil)
	if got := roles(ada); len(got) != 1 {
		t.Fatalf("deleted board still listed: %v", got)
	}
}
