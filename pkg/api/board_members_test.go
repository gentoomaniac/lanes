package api_test

import (
	"net/http"
	"strings"
	"testing"
)

// Ids of a request are read in the database's spelling, so spelling one in upper case changes
// nothing: a viewer still leaves the board, and a team member the team.
func TestLeavingWithAnUpperCaseOwnIdIsLeaving(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	boardID := createBoard(ada, obj{"title": "Sprint"})
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/members", obj{"user_id": bob.id, "role": "viewer"})
	bob.expect(http.StatusNoContent, "DELETE", "/api/boards/"+boardID+"/members/"+strings.ToUpper(bob.id), nil)

	teamID := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+teamID+"/members", obj{"user_id": strings.ToUpper(bob.id), "role": "member"})
	bob.expect(http.StatusNoContent, "DELETE", "/api/teams/"+teamID+"/members/"+strings.ToUpper(bob.id), nil)
}

func TestBoardMembersSayWhetherTheyComeFromTheBoardOrTheTeam(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	cy := e.register("cy")
	teamID := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+teamID+"/members", obj{"user_id": bob.id, "role": "member"})
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+teamID+"/members", obj{"user_id": cy.id, "role": "member"})
	dee := e.register("dee")
	boardID := createBoard(ada, obj{"title": "Sprint", "owner_team_id": teamID})
	added := ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/members", obj{"user_id": dee.id, "role": "viewer"})
	if added["source"] != "board" || added["role"] != "viewer" {
		t.Fatalf("added member: %v", added)
	}
	// Cy is in the team too: the strongest role wins, here the team's editor, but the explicit
	// viewer row stays visible and manageable.
	added = ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/members", obj{"user_id": cy.id, "role": "viewer"})
	if added["source"] != "board" || added["role"] != "editor" || added["explicit_role"] != "viewer" {
		t.Fatalf("member who is in the team: %v", added)
	}

	sources := map[string]string{}
	for _, m := range ada.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)["members"].([]any) {
		member := m.(obj)
		sources[member["name"].(string)] = member["source"].(string)
	}
	want := map[string]string{"ada": "team", "bob": "team", "cy": "board", "dee": "board"}
	if len(sources) != len(want) || sources["ada"] != want["ada"] || sources["bob"] != want["bob"] || sources["cy"] != want["cy"] || sources["dee"] != want["dee"] {
		t.Fatalf("sources %v, want %v", sources, want)
	}
}
