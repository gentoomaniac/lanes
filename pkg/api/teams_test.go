package api_test

import (
	"net/http"
	"testing"
)

func TestTeamLifecycleAndRoles(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	owner := e.register("owner")
	member := e.register("member")
	outsider := e.register("outsider")

	created := owner.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"})
	teamPath := "/api/teams/" + id(created)
	if created["my_role"] != "owner" {
		t.Fatalf("creator should own the team: %v", created)
	}

	owner.expect(http.StatusCreated, "POST", teamPath+"/members", obj{"email": "member@example.com", "role": "member"})
	owner.expect(http.StatusConflict, "POST", teamPath+"/members", obj{"user_id": member.id, "role": "member"})

	if got := len(listOf(t, member.expect(http.StatusOK, "GET", teamPath, nil), "members")); got != 2 {
		t.Fatalf("want 2 members, got %d", got)
	}
	outsider.expect(http.StatusNotFound, "GET", teamPath, nil)
	if got := member.expectList(http.StatusOK, "GET", "/api/teams", nil); len(got) != 1 {
		t.Fatalf("member should see one team, got %v", got)
	}

	member.expect(http.StatusForbidden, "PATCH", teamPath, obj{"name": "Hijacked"})
	member.expect(http.StatusForbidden, "POST", teamPath+"/members", obj{"user_id": outsider.id, "role": "member"})
	owner.expect(http.StatusOK, "PATCH", teamPath, obj{"name": "Platform team"})

	owner.expect(http.StatusConflict, "DELETE", teamPath+"/members/"+owner.id, nil)
	owner.expect(http.StatusOK, "PATCH", teamPath+"/members/"+member.id, obj{"role": "admin"})
	member.expect(http.StatusForbidden, "PATCH", teamPath+"/members/"+owner.id, obj{"role": "member"})
	member.expect(http.StatusForbidden, "DELETE", teamPath+"/members/"+owner.id, nil)
	member.expectStatus(http.StatusNoContent, "DELETE", teamPath+"/members/"+member.id, nil)
	member.expect(http.StatusNotFound, "GET", teamPath, nil)

	owner.expect(http.StatusNotFound, "DELETE", "/api/teams/not-a-team", nil)
	owner.expectStatus(http.StatusNoContent, "DELETE", teamPath, nil)
}
