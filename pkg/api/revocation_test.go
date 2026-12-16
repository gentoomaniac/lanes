package api_test

import (
	"net/http"
	"testing"
)

func TestDeactivationAndResetEndOpenStreams(t *testing.T) {
	t.Parallel()
	for _, change := range []obj{{"deactivated": true}, {"password": "reset-password"}} {
		e := newEnv(t)
		admin := e.register("ada")
		bob := e.register("bob")
		onBoard := bob.mustOpenStream(createBoard(bob, obj{"title": "Bob's"}))
		offBoard := bob.mustOpenStream("")

		admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+bob.id, change)

		onBoard.expectClosed()
		offBoard.expectClosed()
	}
}

func TestReactivationDoesNotRevivePreviousSessions(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("ada")
	bob := e.register("bob")

	admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+bob.id, obj{"deactivated": true})
	admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+bob.id, obj{"deactivated": false})

	bob.expect(http.StatusUnauthorized, "GET", "/api/me", nil)
}

func TestPasswordChangeMustDifferAndNeedsLiveSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("ada")
	created := admin.expect(http.StatusCreated, "POST", "/api/admin/users",
		obj{"email": "eve@example.com", "name": "Eve", "password": "temporary-pass"})
	eve := e.newClient()
	eve.expect(http.StatusOK, "POST", "/api/auth/login", obj{"email": "eve@example.com", "password": "temporary-pass"})

	eve.expect(http.StatusBadRequest, "PATCH", "/api/me", obj{"password": "temporary-pass", "current_password": "temporary-pass"})
	eve.expect(http.StatusForbidden, "GET", "/api/teams", nil)

	// A reset that lands between login and password change leaves the old session unusable.
	admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+id(created), obj{"password": "second-temporary"})
	eve.expect(http.StatusUnauthorized, "PATCH", "/api/me", obj{"password": "my-own-password", "current_password": "temporary-pass"})
}
