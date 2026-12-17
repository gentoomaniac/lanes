package api_test

import (
	"net/http"
	"testing"
)

func TestOverviewFramesFollowTheTeamsOfTheUser(t *testing.T) {
	t.Parallel()
	for _, topic := range []string{"boards", "cards"} {
		t.Run(topic, func(t *testing.T) {
			t.Parallel()
			f := newOverviewFixture(t)
			stream := f.flushes.openOverview(f.bob, topic)
			unrelated := f.flushes.openOverview(f.cara, topic)
			loadsBefore := f.flushes.loadsOf(f.cara)

			// A team of their own is a gain.
			own := id(f.bob.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Mine"}))
			stream.expectFrames(1)

			// Teams of others are not, whatever happens to them.
			other := id(f.ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Others"}))
			f.ada.expect(http.StatusOK, "PATCH", "/api/teams/"+other, obj{"name": "Others renamed"})
			stream.expectFrames(0)

			// Being added is a gain, and what follows is a frame: a role, a rename, the removal.
			f.ada.expect(http.StatusCreated, "POST", "/api/teams/"+other+"/members", obj{"user_id": f.bob.id, "role": "member"})
			stream.expectFrames(1)
			f.ada.expect(http.StatusOK, "PATCH", "/api/teams/"+other+"/members/"+f.bob.id, obj{"role": "admin"})
			stream.expectFrames(1)
			f.bob.expect(http.StatusOK, "PATCH", "/api/teams/"+other, obj{"name": "Others again"})
			stream.expectFrames(1)
			f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+other+"/members/"+f.bob.id, nil)
			stream.expectFrames(1)
			f.ada.expect(http.StatusOK, "PATCH", "/api/teams/"+other, obj{"name": "Others once more"})
			stream.expectFrames(0)

			f.bob.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+own, nil)
			stream.expectFrames(1)

			// Nobody of this was Cara's business.
			unrelated.expectFrames(0)
			if got := f.flushes.loadsOf(f.cara); got != loadsBefore {
				t.Fatalf("an unrelated stream loaded %d times", got-loadsBefore)
			}
		})
	}
}

// A user added to a team that owns boards gains the boards too, and the one hint for the team's
// own change does not stand in for it.
func TestAddingAUserToATeamWithBoardsGivesThemTheBoards(t *testing.T) {
	t.Parallel()
	f := newOverviewFixture(t)
	team := id(f.ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	boardID := createBoard(f.ada, obj{"title": "Roadmap", "owner_team_id": team})
	stream := f.flushes.openOverview(f.bob, "cards")

	f.ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": f.bob.id, "role": "member"})
	stream.expectFrames(1)

	f.ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"title": "Renamed"})
	stream.expectFrames(1)
}
