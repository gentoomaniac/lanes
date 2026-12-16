package api_test

import (
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/api"
)

// Revoking a team invite and registering with it lock the team and the invite; both take them
// in the same order, so running them at once neither deadlocks nor fails, and a sign-up either
// joins the team or is refused.
func TestRevokingATeamInviteWhileSomeoneRegistersWithIt(t *testing.T) {
	t.Parallel()
	// Every round registers once from the same address, so the sign-up limit must not get in the way.
	e := newEnvWithLimits(t, openRegistration, limitsOf(func(l *api.Limits) { l.RegistrationsPerAddress = 1000 }))
	e.register("ada") // the instance admin, so that bob is not
	bob := e.register("bob")
	team := id(bob.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"}))

	for round := range 10 {
		invite := bob.expect(http.StatusCreated, "POST", "/api/invites", obj{"team_id": team, "max_uses": 2})
		token := invite["token"].(string)
		name := fmt.Sprintf("newcomer%d", round)

		var wg sync.WaitGroup
		var revokeStatus, registerStatus int
		newcomer := e.newClient()
		wg.Add(2)
		go func() {
			defer wg.Done()
			revokeStatus = bob.do("DELETE", "/api/invites/"+id(invite), nil, nil)
		}()
		go func() {
			defer wg.Done()
			registerStatus = newcomer.do("POST", "/api/auth/register",
				obj{"email": name + "@example.com", "name": name, "password": "password-" + name, "invite_token": token}, nil)
		}()
		wg.Wait()

		if revokeStatus != http.StatusNoContent {
			t.Fatalf("round %d: revoking answered %d", round, revokeStatus)
		}
		if registerStatus != http.StatusCreated && registerStatus != http.StatusForbidden {
			t.Fatalf("round %d: registering answered %d", round, registerStatus)
		}
		wantMember := registerStatus == http.StatusCreated
		isMember := false
		for _, member := range bob.expect(http.StatusOK, "GET", "/api/teams/"+team, nil)["members"].([]any) {
			if member.(obj)["email"] == name+"@example.com" {
				isMember = true
			}
		}
		if isMember != wantMember {
			t.Fatalf("round %d: registration answered %d, member of the team: %v", round, registerStatus, isMember)
		}
	}
}
