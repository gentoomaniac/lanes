package api_test

import (
	"net/http"
	"testing"
)

func TestAdminUserEndpointsAreAdminOnly(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.register("ada")
	bob := e.register("bob")

	bob.expect(http.StatusForbidden, "GET", "/api/admin/users", nil)
	bob.expect(http.StatusForbidden, "POST", "/api/admin/users",
		obj{"email": "eve@example.com", "name": "Eve", "password": "temporary-pass"})
	bob.expect(http.StatusForbidden, "PATCH", "/api/admin/users/"+bob.id, obj{"is_admin": true})
	e.newClient().expect(http.StatusUnauthorized, "GET", "/api/admin/users", nil)
}

func TestAdminListsUsers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("ada")
	e.register("bob")

	users := admin.expectList(http.StatusOK, "GET", "/api/admin/users", nil)
	if len(users) != 2 || users[0]["name"] != "ada" || users[0]["is_admin"] != true ||
		users[1]["deactivated"] != false || users[0]["last_login_at"] == nil {
		t.Fatalf("user list: %v", users)
	}
}

func TestAdminCreatedUserMustChangePassword(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("ada")

	created := admin.expect(http.StatusCreated, "POST", "/api/admin/users",
		obj{"email": "Eve@Example.com", "name": "Eve", "password": "temporary-pass"})
	if created["must_change_password"] != true || created["email"] != "eve@example.com" || created["is_admin"] != false {
		t.Fatalf("created user: %v", created)
	}
	admin.expect(http.StatusConflict, "POST", "/api/admin/users",
		obj{"email": "eve@example.com", "name": "Eve", "password": "temporary-pass"})
	admin.expect(http.StatusBadRequest, "POST", "/api/admin/users",
		obj{"email": "x@example.com", "name": "X", "password": "short"})

	eve := e.newClient()
	me := eve.expect(http.StatusOK, "POST", "/api/auth/login", obj{"email": "eve@example.com", "password": "temporary-pass"})
	if me["must_change_password"] != true {
		t.Fatalf("login should report the pending change: %v", me)
	}

	// Until the password is changed, only the profile, the password change and logout work.
	eve.expect(http.StatusOK, "GET", "/api/me", nil)
	eve.expect(http.StatusForbidden, "GET", "/api/teams", nil)
	eve.expect(http.StatusForbidden, "POST", "/api/teams", obj{"name": "Sneaky"})
	eve.expect(http.StatusForbidden, "PATCH", "/api/me", obj{"name": "Eve E."})
	eve.expect(http.StatusBadRequest, "PATCH", "/api/me", obj{"password": "short", "current_password": "temporary-pass"})
	eve.expect(http.StatusForbidden, "PATCH", "/api/me", obj{"password": "my-own-password", "current_password": "wrong"})

	changed := eve.expect(http.StatusOK, "PATCH", "/api/me", obj{"password": "my-own-password", "current_password": "temporary-pass"})
	if changed["must_change_password"] != false {
		t.Fatalf("password change should lift the restriction: %v", changed)
	}
	eve.expectList(http.StatusOK, "GET", "/api/teams", nil)
}

func TestPasswordResetForcesChangeAndEndsSessions(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("ada")
	bob := e.register("bob")

	reset := admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+bob.id, obj{"password": "reset-password"})
	if reset["must_change_password"] != true {
		t.Fatalf("reset user: %v", reset)
	}
	bob.expect(http.StatusUnauthorized, "GET", "/api/me", nil)
	e.newClient().expect(http.StatusUnauthorized, "POST", "/api/auth/login", obj{"email": "bob@example.com", "password": "password-bob"})
	again := e.newClient()
	if again.expect(http.StatusOK, "POST", "/api/auth/login", obj{"email": "bob@example.com", "password": "reset-password"})["must_change_password"] != true {
		t.Fatal("reset password must have to be changed")
	}
	again.expect(http.StatusForbidden, "GET", "/api/teams", nil)
}

func TestDeactivatedUserCannotLogInAndLosesSessions(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("ada")
	bob := e.register("bob")

	deactivated := admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+bob.id, obj{"deactivated": true})
	if deactivated["deactivated"] != true {
		t.Fatalf("patched user: %v", deactivated)
	}
	bob.expect(http.StatusUnauthorized, "GET", "/api/me", nil)
	e.newClient().expect(http.StatusForbidden, "POST", "/api/auth/login", obj{"email": "bob@example.com", "password": "password-bob"})
	if found := admin.expectList(http.StatusOK, "GET", "/api/users?q=bob", nil); len(found) != 0 {
		t.Fatalf("deactivated users should not show up in the people search: %v", found)
	}

	admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+bob.id, obj{"deactivated": false})
	e.newClient().expect(http.StatusOK, "POST", "/api/auth/login", obj{"email": "bob@example.com", "password": "password-bob"})
}

func TestLastActiveAdminCannotBeRemoved(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("ada")
	bob := e.register("bob")
	adminPath := "/api/admin/users/" + admin.id

	admin.expect(http.StatusConflict, "PATCH", adminPath, obj{"is_admin": false})
	admin.expect(http.StatusConflict, "PATCH", adminPath, obj{"deactivated": true})

	admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+bob.id, obj{"is_admin": true})
	bob.expect(http.StatusOK, "PATCH", adminPath, obj{"deactivated": true})
	// Ada is deactivated now, so bob is the last active admin.
	bob.expect(http.StatusConflict, "PATCH", "/api/admin/users/"+bob.id, obj{"is_admin": false})
	bob.expect(http.StatusNotFound, "PATCH", "/api/admin/users/00000000-0000-0000-0000-000000000000", obj{"is_admin": true})
}

func TestPatchUserTypeErrorNamesNoGoType(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("ada")

	got := admin.expect(http.StatusBadRequest, "PATCH", "/api/admin/users/"+admin.id, obj{"is_admin": "x"})
	want := "invalid JSON body: json: cannot unmarshal string into Go struct field .is_admin of type bool"
	if got["error"] != want {
		t.Fatalf("error = %q, want %q", got["error"], want)
	}
}
