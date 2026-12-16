package api_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestDisplayNamesAreBoundedOnEveryPath(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("admin")
	atLimit := strings.Repeat("é", 100)
	tooLong := atLimit + "x"

	// Sign-up, by anyone.
	e.newClient().expectStatus(http.StatusBadRequest, "POST", "/api/auth/register",
		obj{"email": "long@example.com", "name": tooLong, "password": "password-long"})
	created := e.newClient().expect(http.StatusCreated, "POST", "/api/auth/register",
		obj{"email": "fit@example.com", "name": "  " + atLimit + "  ", "password": "password-fit"})
	if created["name"] != atLimit {
		t.Errorf("the name is trimmed, then counted in characters: %q", created["name"])
	}

	// An admin creating an account.
	admin.expectStatus(http.StatusBadRequest, "POST", "/api/admin/users",
		obj{"email": "made@example.com", "name": tooLong, "password": "password-made"})

	// The profile.
	me := e.login("fit")
	me.expectStatus(http.StatusBadRequest, "PATCH", "/api/me", obj{"name": tooLong})
	me.expectStatus(http.StatusBadRequest, "PATCH", "/api/me", obj{"name": "   "})
	if got := me.expect(http.StatusOK, "PATCH", "/api/me", obj{"name": "  Fitting  "}); got["name"] != "Fitting" {
		t.Errorf("profile name: %q", got["name"])
	}

	// Bots.
	admin.expectStatus(http.StatusBadRequest, "POST", "/api/bots", obj{"name": strings.Repeat("b", 101)})
}

func TestOIDCNamesAreCutNotRefused(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	e.register("admin")
	b := e.browser()
	me := e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{claims: map[string]any{"name": strings.Repeat("ü", 5000)}}))
	if me["name"] != strings.Repeat("ü", 100) {
		t.Errorf("name of %d characters", len([]rune(strOf(t, me, "name"))))
	}
}

func TestNoPathStoresALongName(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.register("ada")
	_, err := e.pool.Exec(t.Context(), `UPDATE users SET name = repeat('x', 101)`)
	if err == nil {
		t.Fatal("the database accepted a name of 101 characters")
	}
}
