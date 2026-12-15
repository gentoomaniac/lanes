package api_test

import (
	"net/http"
	"testing"
)

func TestBoardMembersSayWhetherTheyComeFromTheBoardOrTheTeam(t *testing.T) {
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	cy := e.register("cy")
	teamID := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+teamID+"/members", obj{"user_id": bob.id, "role": "member"})
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+teamID+"/members", obj{"user_id": cy.id, "role": "member"})
	boardID := createBoard(ada, obj{"title": "Sprint", "team_id": teamID, "visibility": "team"})
	added := ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/members", obj{"user_id": cy.id, "role": "observer"})
	if added["source"] != "board" {
		t.Fatalf("added member: %v", added)
	}

	sources := map[string]string{}
	for _, m := range ada.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)["members"].([]any) {
		member := m.(obj)
		sources[member["name"].(string)] = member["source"].(string)
	}
	// Cy is in the team too, but the explicit row wins.
	want := map[string]string{"ada": "board", "bob": "team", "cy": "board"}
	if len(sources) != len(want) || sources["ada"] != want["ada"] || sources["bob"] != want["bob"] || sources["cy"] != want["cy"] {
		t.Fatalf("sources %v, want %v", sources, want)
	}
}
