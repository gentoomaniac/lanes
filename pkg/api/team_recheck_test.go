package api_test

import (
	"net/http"
	"testing"
	"time"
)

// A team change waits for the team lock; while it waits, the actor loses the role it was let in
// with. The change must then fail instead of using the outdated role. The test holds the team
// lock in a transaction of its own, demotes the actor there, and lets the request go on.
func TestTeamChangesRecheckTheActorsRoleUnderTheLock(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		role   string // what the actor is demoted to
		do     func(actor *client, team, newcomer string) int
		status int
	}{
		{"add a member", "member", func(actor *client, team, newcomer string) int {
			return actor.do("POST", "/api/teams/"+team+"/members", obj{"user_id": newcomer, "role": "member"}, nil)
		}, http.StatusForbidden},
		{"rename the team", "member", func(actor *client, team, _ string) int {
			return actor.do("PATCH", "/api/teams/"+team, obj{"name": "Renamed"}, nil)
		}, http.StatusForbidden},
		{"delete the team", "admin", func(actor *client, team, _ string) int {
			return actor.do("DELETE", "/api/teams/"+team, nil, nil)
		}, http.StatusForbidden},
		{"add a member after being removed", "", func(actor *client, team, newcomer string) int {
			return actor.do("POST", "/api/teams/"+team+"/members", obj{"user_id": newcomer, "role": "member"}, nil)
		}, http.StatusNotFound},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			ada, bob, carol := e.register("ada"), e.register("bob"), e.register("carol")
			team := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"}))
			actorRole := "admin"
			if tc.name == "delete the team" {
				actorRole = "owner"
			}
			ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": bob.id, "role": actorRole})

			tx, err := e.pool.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(t.Context()) //nolint:errcheck // no-op after commit
			if _, err := tx.Exec(t.Context(), `SELECT 1 FROM teams WHERE id = $1 FOR UPDATE`, team); err != nil {
				t.Fatal(err)
			}
			if tc.role == "" {
				_, err = tx.Exec(t.Context(), `DELETE FROM team_members WHERE team_id = $1 AND user_id = $2`, team, bob.id)
			} else {
				_, err = tx.Exec(t.Context(), `UPDATE team_members SET role = $3 WHERE team_id = $1 AND user_id = $2`, team, bob.id, tc.role)
			}
			if err != nil {
				t.Fatal(err)
			}

			status := make(chan int)
			go func() { status <- tc.do(bob, team, carol.id) }()
			time.Sleep(300 * time.Millisecond) // the request is waiting for the team lock
			if err := tx.Commit(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := <-status; got != tc.status {
				t.Fatalf("status %d, want %d", got, tc.status)
			}
			ada.expect(http.StatusOK, "GET", "/api/teams/"+team, nil) // the team is still there
		})
	}
}
