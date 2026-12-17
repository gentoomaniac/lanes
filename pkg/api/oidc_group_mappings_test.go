package api_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestGroupMappingsAreReadAndReplacedAsAWhole(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	t1, t2 := e.createTeam(t, "One"), e.createTeam(t, "Two")

	if got := e.admin.expect(http.StatusOK, "GET", "/api/admin/oidc/group-mappings", nil); len(listOf(t, got, "mappings")) != 0 {
		t.Fatalf("mappings before any was saved: %v", got)
	}
	e.setMappings(t, mapping("b", t2, "admin"), mapping("a", t1, "member"), mapping("a", t2, "owner"))
	saved := e.admin.expect(http.StatusOK, "GET", "/api/admin/oidc/group-mappings", nil)
	mappings := objsOf(t, saved, "mappings")
	if len(mappings) != 3 || mappings[0]["group"] != "a" || mappings[2]["group"] != "b" {
		t.Fatalf("saved mappings: %v", saved)
	}
	if rows := e.auditDetails(t, "oidc.group_mappings_changed"); len(rows) != 1 || len(listOf(t, rows[0], "before")) != 0 || len(listOf(t, rows[0], "after")) != 3 {
		t.Fatalf("audit rows: %v", rows)
	}

	// The same list again changes nothing and records nothing; a shorter one replaces it.
	e.setMappings(t, mapping("a", t1, "member"), mapping("a", t2, "owner"), mapping("b", t2, "admin"))
	if rows := e.auditDetails(t, "oidc.group_mappings_changed"); len(rows) != 1 {
		t.Fatalf("a save that changed nothing was audited: %v", rows)
	}
	e.setMappings(t, mapping("a", t1, "member"))
	if got := objsOf(t, e.admin.expect(http.StatusOK, "GET", "/api/admin/oidc/group-mappings", nil), "mappings"); len(got) != 1 {
		t.Fatalf("replaced mappings: %v", got)
	}

	// A team that goes takes its mappings with it.
	e.admin.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+t1, nil)
	if got := objsOf(t, e.admin.expect(http.StatusOK, "GET", "/api/admin/oidc/group-mappings", nil), "mappings"); len(got) != 0 {
		t.Fatalf("mappings of a deleted team: %v", got)
	}
}

func TestGroupMappingsNeedAnAdminInSudoMode(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	team := e.createTeam(t, "One")
	body := obj{"mappings": []obj{mapping("a", team, "member")}}

	person := e.browser()
	e.expectSignedIn(t, person, e.signIn(t, person, loginOptions{}))
	person.expectStatus(http.StatusForbidden, "GET", "/api/admin/oidc/group-mappings", nil)
	person.expectStatus(http.StatusForbidden, "PUT", "/api/admin/oidc/group-mappings", body)
	e.newClient().expectStatus(http.StatusUnauthorized, "PUT", "/api/admin/oidc/group-mappings", body)

	e.endSudo()
	e.admin.expectStatus(http.StatusForbidden, "PUT", "/api/admin/oidc/group-mappings", body)
	e.admin.expect(http.StatusOK, "GET", "/api/admin/oidc/group-mappings", nil)
}

func TestGroupMappingsRefuseWhatCannotWork(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	team := e.createTeam(t, "One")
	unknownTeam := "8d4a8f0e-6f0e-4f55-9d0e-0c1c9e8f3a11"
	tooMany := make([]obj, 201)
	for i := range tooMany {
		tooMany[i] = mapping(fmt.Sprintf("g%d", i), team, "member")
	}
	refused := map[string][]obj{
		"an unknown team":        {mapping("a", unknownTeam, "member")},
		"no team id":             {mapping("a", "", "member")},
		"a bad team id":          {mapping("a", "not-an-id", "member")},
		"a bad role":             {mapping("a", team, "boss")},
		"no role":                {mapping("a", team, "")},
		"an empty group":         {mapping("", team, "member")},
		"a control character":    {mapping("a\nb", team, "member")},
		"a group over 255 bytes": {mapping(strings.Repeat("a", 256), team, "member")},
		"a mapping twice":        {mapping("a", team, "member"), mapping("a", team, "admin")},
		"more than 200 rows":     tooMany,
	}
	for name, mappings := range refused {
		e.admin.expectStatus(http.StatusBadRequest, "PUT", "/api/admin/oidc/group-mappings", obj{"mappings": mappings})
		if got := objsOf(t, e.admin.expect(http.StatusOK, "GET", "/api/admin/oidc/group-mappings", nil), "mappings"); len(got) != 0 {
			t.Fatalf("%s: something was saved: %v", name, got)
		}
	}
	// An admin mapping needs the admin switch of a later commit; without a team it is refused.
	e.admin.expectStatus(http.StatusBadRequest, "PUT", "/api/admin/oidc/group-mappings", obj{"mappings": []obj{{"group": "a"}}})
	// Exactly 255 bytes and exactly 200 rows are fine.
	e.setMappings(t, mapping(strings.Repeat("a", 255), team, "member"))
}

func TestGroupsClaimSettingIsValidatedAndHasNoEnvironmentVariable(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	for _, claim := range []string{"my groups", strings.Repeat("a", 101), "a\tb"} {
		e.admin.expectStatus(http.StatusBadRequest, "PATCH", "/api/admin/settings", obj{"oidc_groups_claim": claim})
	}
	// A claim name may be a URL or hold dots: there is no path syntax.
	settings := e.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"oidc_groups_claim": "https://example.com/claims/groups"})
	if settings["oidc_groups_claim"] != "https://example.com/claims/groups" {
		t.Fatalf("settings: %v", settings)
	}
	for _, field := range listOf(t, settings, "oidc_env_fields") {
		if field == "groups_claim" {
			t.Fatal("the groups claim can be fixed by the environment")
		}
	}
	// Changing the claim needs sudo, like every OIDC field.
	e.endSudo()
	e.admin.expectStatus(http.StatusForbidden, "PATCH", "/api/admin/settings", obj{"oidc_groups_claim": "groups"})
}

func TestEmptyingTheClaimTurnsGrantsIntoOrdinaryMemberships(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	t1, t2 := e.createTeam(t, "One"), e.createTeam(t, "Two")
	e.setMappings(t, mapping("staff", t1, "member"), mapping("leads", t2, "owner"))
	pat := e.signInWith(t, "pat", []string{"staff", "leads"})
	sam := e.signInWith(t, "sam", []string{"staff"})
	// A removed grant leaves an exclusion; a last owner leaves the kept mark.
	e.admin.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+t1+"/members/"+sam, nil)
	e.admin.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+t2+"/members/"+e.admin.id, nil)
	e.signInWith(t, "pat", []string{"staff"})
	e.expectMembership(t, pat, t2, &membership{"owner", true, true})
	if got := e.admin.expect(http.StatusOK, "GET", "/api/admin/oidc/group-mappings", nil); numOf(t, got, "granted_members") != 2 {
		t.Fatalf("granted members: %v", got)
	}

	e.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"oidc_groups_claim": ""})
	e.expectMembership(t, pat, t1, &membership{"member", false, false})
	e.expectMembership(t, pat, t2, &membership{"owner", false, false})
	if e.hasExclusion(t, sam, t1) {
		t.Fatal("an exclusion outlived the claim")
	}
	// Switching it on again cannot take back what became an ordinary membership.
	e.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"oidc_groups_claim": "groups"})
	e.signInWith(t, "pat", []string{})
	e.expectMembership(t, pat, t1, &membership{"member", false, false})
	e.expectMembership(t, pat, t2, &membership{"owner", false, false})
}

func TestGroupSyncLeavesTheInvitesTeamAnOrdinaryMembership(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	team := e.createTeam(t, "Crew")
	e.setMappings(t, mapping("staff", team, "admin"))
	invite := e.admin.expect(http.StatusCreated, "POST", "/api/invites", obj{"team_id": team})
	e.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"registration_mode": "invite"})

	b := e.browser()
	claims := map[string]any{"sub": "newbie", "email": "newbie@example.com", "groups": []string{"staff"}}
	me := e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{claims: claims, query: url.Values{"invite": {strOf(t, invite, "token")}}}))
	e.expectMembership(t, strOf(t, me, "id"), team, &membership{"member", false, false})
}

func TestGroupSyncDoesNotTouchADeactivatedPerson(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	team := e.createTeam(t, "One")
	e.setMappings(t, mapping("staff", team, "member"))
	userID := e.signInWith(t, "pat", []string{"staff"})
	e.admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+userID, obj{"deactivated": true})

	b := e.browser()
	claims := map[string]any{"sub": "pat", "email": "pat@example.com", "groups": []string{}}
	e.expectRefused(t, b, e.signIn(t, b, loginOptions{claims: claims}), "deactivated")
	e.expectMembership(t, userID, team, &membership{"member", true, false})
}
