package api_test

import (
	"net/http"
	"slices"
	"testing"
)

// teamBoardFixture is a personal board of Ada with a team "Guests" of Bob and Cy; Ada is in the
// team as well, Dee is not.
type teamBoardFixture struct {
	e                 *env
	ada, bob, cy, dee *client
	teamID, boardID   string
	teamsPath         string
}

func newTeamBoardFixture(t *testing.T) teamBoardFixture {
	e := newEnv(t)
	f := teamBoardFixture{e: e, ada: e.register("ada"), bob: e.register("bob"), cy: e.register("cy"), dee: e.register("dee")}
	f.teamID = id(f.ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Guests"}))
	for _, member := range []*client{f.bob, f.cy} {
		f.ada.expect(http.StatusCreated, "POST", "/api/teams/"+f.teamID+"/members", obj{"user_id": member.id, "role": "member"})
	}
	f.boardID = createBoard(f.ada, obj{"title": "Roadmap"})
	f.teamsPath = "/api/boards/" + f.boardID + "/teams"
	return f
}

func (f teamBoardFixture) roleOf(c *client) string {
	view := c.expect(http.StatusOK, "GET", "/api/boards/"+f.boardID, nil)
	return view["my_role"].(string)
}

func TestMemberTeamsGiveTheirPeopleARole(t *testing.T) {
	t.Parallel()
	f := newTeamBoardFixture(t)
	f.bob.expect(http.StatusNotFound, "GET", "/api/boards/"+f.boardID, nil)

	team := f.ada.expect(http.StatusCreated, "POST", f.teamsPath, obj{"team_id": f.teamID, "role": "viewer"})
	if team["team_id"] != f.teamID || team["role"] != "viewer" || team["source"] != "board" || team["name"] != "Guests" {
		t.Fatalf("added team: %v", team)
	}
	if got := f.roleOf(f.bob); got != "viewer" {
		t.Fatalf("bob through a viewer team: %s", got)
	}
	f.bob.expect(http.StatusForbidden, "POST", "/api/boards/"+f.boardID+"/labels", obj{"color": "red"})

	changed := f.ada.expect(http.StatusOK, "PATCH", f.teamsPath+"/"+f.teamID, obj{"role": "editor"})
	if changed["role"] != "editor" {
		t.Fatalf("changed team: %v", changed)
	}
	f.bob.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/labels", obj{"color": "red"})
	// Editors of the board manage its teams, including those coming through a team.
	f.cy.expectStatus(http.StatusNoContent, "DELETE", f.teamsPath+"/"+f.teamID, nil)
	f.bob.expect(http.StatusNotFound, "GET", "/api/boards/"+f.boardID, nil)
}

func TestBoardViewListsTeamsAndTheirPeople(t *testing.T) {
	t.Parallel()
	f := newTeamBoardFixture(t)
	f.ada.expect(http.StatusCreated, "POST", f.teamsPath, obj{"team_id": f.teamID, "role": "viewer"})

	view := f.ada.expect(http.StatusOK, "GET", "/api/boards/"+f.boardID, nil)
	teams := view["teams"].([]any)
	if len(teams) != 1 || teams[0].(obj)["name"] != "Guests" || teams[0].(obj)["source"] != "board" {
		t.Fatalf("teams: %v", teams)
	}
	sources := map[string]string{}
	for _, m := range view["members"].([]any) {
		sources[m.(obj)["name"].(string)] = m.(obj)["source"].(string)
	}
	// Ada is in the team as well, but owns the board: the owner wins.
	want := map[string]string{"ada": "owner", "bob": "team", "cy": "team"}
	if len(sources) != 3 || sources["ada"] != "owner" || sources["bob"] != "team" || sources["cy"] != "team" {
		t.Fatalf("member sources %v, want %v", sources, want)
	}
}

func TestAddingAMemberTeamHasRules(t *testing.T) {
	t.Parallel()
	f := newTeamBoardFixture(t)
	other := id(f.dee.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Others"}))
	owning := id(f.ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Owners"}))
	owned := createBoard(f.ada, obj{"title": "Team board", "owner_team_id": owning})

	f.ada.expect(http.StatusBadRequest, "POST", f.teamsPath, obj{"team_id": f.teamID, "role": "admin"})
	f.ada.expect(http.StatusBadRequest, "POST", f.teamsPath, obj{"team_id": "junk", "role": "viewer"})
	// A team the editor is not in looks like a team that does not exist.
	f.ada.expect(http.StatusNotFound, "POST", f.teamsPath, obj{"team_id": other, "role": "viewer"})
	f.ada.expect(http.StatusNotFound, "POST", f.teamsPath, obj{"team_id": missingID, "role": "viewer"})
	f.ada.expect(http.StatusConflict, "POST", "/api/boards/"+owned+"/teams", obj{"team_id": owning, "role": "viewer"})

	f.ada.expect(http.StatusCreated, "POST", f.teamsPath, obj{"team_id": f.teamID, "role": "viewer"})
	f.ada.expect(http.StatusConflict, "POST", f.teamsPath, obj{"team_id": f.teamID, "role": "editor"})
	f.ada.expect(http.StatusNotFound, "PATCH", f.teamsPath+"/"+other, obj{"role": "editor"})
	f.ada.expect(http.StatusBadRequest, "PATCH", f.teamsPath+"/"+f.teamID, obj{"role": "owner"})
	f.ada.expect(http.StatusNotFound, "DELETE", f.teamsPath+"/"+other, nil)

	// Viewers, strangers and visitors do not manage the teams of a board.
	f.ada.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/members", obj{"user_id": f.dee.id, "role": "viewer"})
	f.dee.expect(http.StatusForbidden, "PATCH", f.teamsPath+"/"+f.teamID, obj{"role": "editor"})
	f.dee.expect(http.StatusForbidden, "DELETE", f.teamsPath+"/"+f.teamID, nil)
	f.e.newClient().expect(http.StatusUnauthorized, "DELETE", f.teamsPath+"/"+f.teamID, nil)
}

func TestLosingAMemberTeamDropsWatchesStreamsAndChannels(t *testing.T) {
	t.Parallel()
	f := newTeamBoardFixture(t)
	f.ada.expect(http.StatusCreated, "POST", f.teamsPath, obj{"team_id": f.teamID, "role": "editor"})
	f.bob.expectStatus(http.StatusNoContent, "PUT", "/api/boards/"+f.boardID+"/watch", nil)
	f.cy.expectStatus(http.StatusNoContent, "PUT", "/api/boards/"+f.boardID+"/watch", nil)
	boardChannel := f.bob.channelNamed("Roadmap")
	if boardChannel == "" {
		t.Fatal("the team's people have no channel for the board")
	}
	bobStream := f.bob.mustOpenStream(f.boardID)

	// One person leaves the team: only their access goes.
	f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+f.teamID+"/members/"+f.bob.id, nil)
	bobStream.expectClosed()
	if got := watchRows(f.e, f.bob); len(got) != 0 {
		t.Fatalf("bob's watches after leaving the team: %v", got)
	}
	if got := watchRows(f.e, f.cy); !slices.Equal(got, []string{"board"}) {
		t.Fatalf("cy's watches: %v", got)
	}

	// The team leaves the board.
	cyStream := f.cy.mustOpenStream(f.boardID)
	f.ada.expectStatus(http.StatusNoContent, "DELETE", f.teamsPath+"/"+f.teamID, nil)
	cyStream.expectClosed()
	if got := watchRows(f.e, f.cy); len(got) != 0 {
		t.Fatalf("cy's watches after the team left the board: %v", got)
	}
	f.cy.expectStatus(http.StatusNotFound, "GET", "/api/chat/channels/"+boardChannel+"/messages", nil)
}

func TestDeletingAMemberTeamDropsItsPeoplesWatches(t *testing.T) {
	t.Parallel()
	f := newTeamBoardFixture(t)
	f.ada.expect(http.StatusCreated, "POST", f.teamsPath, obj{"team_id": f.teamID, "role": "viewer"})
	f.cy.expectStatus(http.StatusNoContent, "PUT", "/api/boards/"+f.boardID+"/watch", nil)

	f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+f.teamID, nil)
	if got := watchRows(f.e, f.cy); len(got) != 0 {
		t.Fatalf("watches after the team was deleted: %v", got)
	}
	f.cy.expect(http.StatusNotFound, "GET", "/api/boards/"+f.boardID, nil)
}
