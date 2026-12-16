package api_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/config"
)

func (e *env) setRegistrationMode(admin *client, mode string) {
	e.t.Helper()
	admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"registration_mode": mode})
}

// signup tries to register "<name>@example.com" with the invite token (may be empty).
func (e *env) signup(status int, name, token string) *client {
	e.t.Helper()
	c := e.newClient()
	body := obj{"email": name + "@example.com", "name": name, "password": "password-" + name}
	if token != "" {
		body["invite_token"] = token
	}
	c.expect(status, "POST", "/api/auth/register", body)
	return c
}

func TestRegistrationModes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("ada")
	anonymous := e.newClient()

	registration := anonymous.expect(http.StatusOK, "GET", "/api/auth/registration", nil)
	if registration["mode"] != "open" || registration["is_first_account"] != false {
		t.Fatalf("registration info: %v", registration)
	}

	e.setRegistrationMode(admin, "invite")
	e.signup(http.StatusForbidden, "bob", "")
	e.signup(http.StatusForbidden, "bob", "not-a-real-token")
	token := strOf(t, admin.expect(http.StatusCreated, "POST", "/api/invites", obj{}), "token")
	e.signup(http.StatusCreated, "bob", token)

	e.setRegistrationMode(admin, "admin")
	longInvite := strOf(t, admin.expect(http.StatusCreated, "POST", "/api/invites", obj{"max_uses": 5}), "token")
	e.signup(http.StatusForbidden, "carol", "")
	e.signup(http.StatusForbidden, "carol", longInvite)

	// Open registration accepts links too, but a bad one is refused.
	e.setRegistrationMode(admin, "open")
	e.signup(http.StatusCreated, "carol", "")
	e.signup(http.StatusCreated, "dave", longInvite)
	e.signup(http.StatusForbidden, "erin", "not-a-real-token")
}

func TestFirstAccountRegistersInEveryMode(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"open", "invite", "admin"} {
		e := newEnv(t, withConfig(config.Config{RegistrationMode: mode}))
		anonymous := e.newClient()
		if got := anonymous.expect(http.StatusOK, "GET", "/api/auth/registration", nil); got["mode"] != mode || got["is_first_account"] != true {
			t.Fatalf("%s: registration info %v", mode, got)
		}
		first := e.signup(http.StatusCreated, "ada", "")
		if first.expect(http.StatusOK, "GET", "/api/me", nil)["is_admin"] != true {
			t.Fatalf("%s: the first account must be admin", mode)
		}
	}
}

func TestInviteUsesExpiryAndRevoke(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("ada")
	e.setRegistrationMode(admin, "invite")

	// Default: one use.
	single := admin.expect(http.StatusCreated, "POST", "/api/invites", obj{})
	if single["max_uses"] != float64(1) || single["status"] != "active" || single["team_id"] != nil {
		t.Fatalf("defaults: %v", single)
	}
	e.signup(http.StatusCreated, "bob", strOf(t, single, "token"))
	e.signup(http.StatusForbidden, "carol", strOf(t, single, "token"))

	// A sign-up that fails does not use up the link.
	multi := strOf(t, admin.expect(http.StatusCreated, "POST", "/api/invites", obj{"max_uses": 2}), "token")
	e.newClient().expect(http.StatusConflict, "POST", "/api/auth/register",
		obj{"email": "bob@example.com", "name": "Bob", "password": "password-bob", "invite_token": multi})
	e.signup(http.StatusCreated, "carol", multi)
	e.signup(http.StatusCreated, "dave", multi)
	e.signup(http.StatusForbidden, "erin", multi)

	expiring := admin.expect(http.StatusCreated, "POST", "/api/invites", obj{"expires_in_hours": 2})
	if _, err := e.pool.Exec(context.Background(), `UPDATE invites SET expires_at = now() - interval '1 minute' WHERE id = $1`, id(expiring)); err != nil {
		t.Fatal(err)
	}
	e.signup(http.StatusForbidden, "erin", strOf(t, expiring, "token"))

	revoked := admin.expect(http.StatusCreated, "POST", "/api/invites", obj{})
	admin.expectStatus(http.StatusNoContent, "DELETE", "/api/invites/"+id(revoked), nil)
	e.signup(http.StatusForbidden, "erin", strOf(t, revoked, "token"))

	statuses := map[string]string{}
	for _, inv := range admin.expectList(http.StatusOK, "GET", "/api/invites", nil) {
		statuses[id(inv)] = strOf(t, inv, "status")
		if inv["token"] != nil {
			t.Fatal("the list must not expose tokens")
		}
	}
	if statuses[id(single)] != "used" || statuses[id(expiring)] != "expired" || statuses[id(revoked)] != "revoked" || len(statuses) != 4 {
		t.Fatalf("statuses: %v", statuses)
	}

	admin.expect(http.StatusBadRequest, "POST", "/api/invites", obj{"max_uses": 0})
	admin.expect(http.StatusBadRequest, "POST", "/api/invites", obj{"expires_in_hours": 0})
}

func TestInviteInfoIsPublic(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("ada")
	team := admin.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"})
	anonymous := e.newClient()

	invite := admin.expect(http.StatusCreated, "POST", "/api/invites", obj{"team_id": id(team)})
	info := anonymous.expect(http.StatusOK, "GET", "/api/invites/"+strOf(t, invite, "token"), nil)
	if info["valid"] != true || info["team_name"] != "Platform" {
		t.Fatalf("info: %v", info)
	}
	if info := anonymous.expect(http.StatusOK, "GET", "/api/invites/unknown", nil); info["valid"] != false || info["team_name"] != nil {
		t.Fatalf("unknown token: %v", info)
	}
	admin.expectStatus(http.StatusNoContent, "DELETE", "/api/invites/"+id(invite), nil)
	if info := anonymous.expect(http.StatusOK, "GET", "/api/invites/"+strOf(t, invite, "token"), nil); info["valid"] != false || info["team_name"] != nil {
		t.Fatalf("revoked token must not leak the team: %v", info)
	}
}

func TestInviteAddsNewUserToTeam(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("ada")
	e.setRegistrationMode(admin, "invite")
	team := admin.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"})

	invite := admin.expect(http.StatusCreated, "POST", "/api/invites", obj{"team_id": id(team)})
	if invite["team_name"] != "Platform" {
		t.Fatalf("invite: %v", invite)
	}
	bob := e.signup(http.StatusCreated, "bob", strOf(t, invite, "token"))

	teams := bob.expectList(http.StatusOK, "GET", "/api/teams", nil)
	if len(teams) != 1 || teams[0]["name"] != "Platform" || teams[0]["my_role"] != "member" {
		t.Fatalf("bob's teams: %v", teams)
	}
}

func TestWhoMayCreateAndRevokeInvites(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("ada")
	teamAdmin := e.register("tia")
	member := e.register("max")
	outsider := e.register("olga")
	platform := admin.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"})
	other := admin.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Other"})
	for user, role := range map[*client]string{teamAdmin: "admin", member: "member"} {
		admin.expect(http.StatusCreated, "POST", "/api/teams/"+id(platform)+"/members", obj{"user_id": user.id, "role": role})
	}
	invitesOf := func(teamID string) string { return "/api/invites?team_id=" + teamID }

	// Team admins manage the invites of their team and nothing else.
	own := teamAdmin.expect(http.StatusCreated, "POST", "/api/invites", obj{"team_id": id(platform)})
	teamAdmin.expect(http.StatusForbidden, "POST", "/api/invites", obj{})
	teamAdmin.expect(http.StatusNotFound, "POST", "/api/invites", obj{"team_id": id(other)})
	if got := teamAdmin.expectList(http.StatusOK, "GET", invitesOf(id(platform)), nil); len(got) != 1 {
		t.Fatalf("team admin's list: %v", got)
	}
	teamAdmin.expect(http.StatusForbidden, "GET", "/api/invites", nil)
	teamAdmin.expect(http.StatusNotFound, "GET", invitesOf(id(other)), nil)

	// Plain members, outsiders and anonymous visitors cannot.
	member.expect(http.StatusForbidden, "POST", "/api/invites", obj{"team_id": id(platform)})
	member.expect(http.StatusForbidden, "GET", invitesOf(id(platform)), nil)
	outsider.expect(http.StatusNotFound, "POST", "/api/invites", obj{"team_id": id(platform)})
	e.newClient().expect(http.StatusUnauthorized, "POST", "/api/invites", obj{"team_id": id(platform)})
	member.expect(http.StatusForbidden, "DELETE", "/api/invites/"+id(own), nil)

	// Revoking follows the same rule; instance admins may revoke anything.
	instanceWide := admin.expect(http.StatusCreated, "POST", "/api/invites", obj{})
	teamAdmin.expect(http.StatusForbidden, "DELETE", "/api/invites/"+id(instanceWide), nil)
	teamAdmin.expectStatus(http.StatusNoContent, "DELETE", "/api/invites/"+id(own), nil)
	admin.expectStatus(http.StatusNoContent, "DELETE", "/api/invites/"+id(instanceWide), nil)
	admin.expect(http.StatusNotFound, "POST", "/api/invites", obj{"team_id": "00000000-0000-0000-0000-000000000000"})
	admin.expect(http.StatusNotFound, "DELETE", "/api/invites/00000000-0000-0000-0000-000000000000", nil)
}
