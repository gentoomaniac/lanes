package api_test

import (
	"fmt"
	"net/http"
	"slices"
	"testing"
)

func groupNamesOf(t *testing.T, answer obj) []string {
	t.Helper()
	names := []string{}
	for _, name := range listOf(t, answer, "groups") {
		names = append(names, name.(string))
	}
	return names
}

func TestMyGroupsAreTheGroupsOfTheAdminsOwnSSOSession(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	e.allowGroupAdmins(t)
	ops, _ := e.browserSignedInWith(t, "ops", []string{"ops", "staff"})
	if got := groupNamesOf(t, ops.expect(http.StatusOK, "GET", "/api/admin/oidc/my-groups", nil)); !slices.Equal(got, []string{"ops", "staff"}) {
		t.Fatalf("my groups: %v", got)
	}
	// A password session has none, and nobody sees the groups of another session.
	if got := groupNamesOf(t, e.admin.expect(http.StatusOK, "GET", "/api/admin/oidc/my-groups", nil)); len(got) != 0 {
		t.Fatalf("groups of a password session: %v", got)
	}
	// An ordinary person gets nothing, whatever their groups are.
	pat, _ := e.browserSignedInWith(t, "pat", []string{"staff"})
	pat.expectStatus(http.StatusForbidden, "GET", "/api/admin/oidc/my-groups", nil)
	e.newClient().expectStatus(http.StatusUnauthorized, "GET", "/api/admin/oidc/my-groups", nil)
	// The groups go with the session.
	e.exec(`DELETE FROM sessions`)
	if e.count(`SELECT count(*) FROM session_oidc`) != 0 {
		t.Fatal("the groups outlived the session")
	}
}

func TestMyGroupsKeepTheFirst200AndNothingForAnUnreadableClaim(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	e.allowGroupAdmins(t)
	many := make([]string, 250)
	for i := range many {
		many[i] = fmt.Sprintf("group-%03d", i)
	}
	ops, _ := e.browserSignedInWith(t, "ops", append([]string{"ops"}, many...))
	got := groupNamesOf(t, ops.expect(http.StatusOK, "GET", "/api/admin/oidc/my-groups", nil))
	if len(got) != 200 || got[0] != "ops" {
		t.Fatalf("%d groups kept, the first %q", len(got), got[0])
	}

	// An unreadable claim stores nothing, and the admin right is not kept on it: there is no
	// admin session to ask for the groups.
	unreadable, _ := e.browserSignedInWith(t, "ops", map[string]any{"not": "a list"})
	unreadable.expectStatus(http.StatusForbidden, "GET", "/api/admin/oidc/my-groups", nil)
	if e.count(`SELECT count(*) FROM session_oidc WHERE groups IS NULL`) != 1 {
		t.Fatal("an unreadable claim left groups with its session")
	}
	// Emptying the claim ends the right, and a later session keeps no groups.
	e.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"oidc_groups_claim": ""})
	later, _ := e.browserSignedInWith(t, "ops", []string{"ops"})
	later.expectStatus(http.StatusForbidden, "GET", "/api/admin/oidc/my-groups", nil)
}

func TestTeamMembersShowWhichMembershipTheGroupsGave(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	team := e.createTeam(t, "One")
	e.setMappings(t, mapping("staff", team, "member"))
	pat := e.signInWith(t, "pat", []string{"staff"})
	viaSSO := map[string]bool{}
	for _, member := range objsOf(t, e.admin.expect(http.StatusOK, "GET", "/api/teams/"+team, nil), "members") {
		viaSSO[strOf(t, member, "user_id")] = member["via_sso"] == true
	}
	if !viaSSO[pat] || viaSSO[e.admin.id] {
		t.Fatalf("via_sso by member: %v", viaSSO)
	}
	// A role set by hand makes it an ordinary membership.
	e.admin.expect(http.StatusOK, "PATCH", "/api/teams/"+team+"/members/"+pat, obj{"role": "admin"})
	for _, member := range objsOf(t, e.admin.expect(http.StatusOK, "GET", "/api/teams/"+team, nil), "members") {
		if member["via_sso"] == true {
			t.Fatalf("a membership changed by hand is still via SSO: %v", member)
		}
	}
}

func TestNoticeOfAGroupGivenMembershipSaysSoAndOthersDoNot(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	team := e.createTeam(t, "One")
	e.setMappings(t, mapping("staff", team, "member"))
	pat, _ := e.browserSignedInWith(t, "pat", []string{"staff"})
	entries := notificationsOf(pat, "")
	if len(entries) != 1 || entries[0]["kind"] != "team_member_added" || entries[0]["actor"] != nil {
		t.Fatalf("notifications of the group-given member: %v", entries)
	}
	if data, _ := entries[0]["data"].(map[string]any); data["via"] != "groups" {
		t.Fatalf("the notice does not say where the membership came from: %v", entries[0])
	}

	// A person added by an admin has an actor and no "via".
	sam := e.register("sam")
	e.admin.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": sam.id, "role": "member"})
	entries = notificationsOf(sam, "")
	if len(entries) != 1 || entries[0]["actor"] == nil {
		t.Fatalf("notifications of the member added by hand: %v", entries)
	}
	if data, _ := entries[0]["data"].(map[string]any); data["via"] != nil {
		t.Fatalf("a membership added by hand says it came from the groups: %v", entries[0])
	}
}
