package api_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// adminGroup is the mapping of a group to instance admin: it has neither a team nor a role.
func adminGroup(group string) obj { return obj{"group": group, "team_id": "", "role": ""} }

// allowGroupAdmins turns the admin switch on and maps the group "ops" to instance admin.
func (e *groupsEnv) allowGroupAdmins(t *testing.T) {
	t.Helper()
	e.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"oidc_groups_grant_admin": true})
	e.setMappings(t, adminGroup("ops"))
}

type adminRight struct{ isAdmin, isFromGroups bool }

func (e *groupsEnv) expectAdminRight(t *testing.T, userID string, want adminRight) {
	t.Helper()
	var got adminRight
	err := e.pool.QueryRow(t.Context(), `SELECT is_admin, admin_from_groups FROM users WHERE id = $1`, userID).Scan(&got.isAdmin, &got.isFromGroups)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("admin right of %s: %+v, want %+v", userID, got, want)
	}
}

func (e *groupsEnv) hasAdminExclusion(t *testing.T, userID string) bool {
	t.Helper()
	var isExcluded bool
	err := e.pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM oidc_group_exclusions WHERE user_id = $1 AND team_id IS NULL)`, userID).Scan(&isExcluded)
	if err != nil {
		t.Fatal(err)
	}
	return isExcluded
}

// expectIsAdmin checks what the session of the client can do: the page's flag and an admin route.
func expectIsAdmin(t *testing.T, c *client, isAdmin bool) {
	t.Helper()
	if got := c.expect(http.StatusOK, "GET", "/api/me", nil)["is_admin"]; got != isAdmin {
		t.Fatalf("is_admin of the session: %v, want %v", got, isAdmin)
	}
	status := http.StatusForbidden
	if isAdmin {
		status = http.StatusOK
	}
	c.expectStatus(status, "GET", "/api/admin/users", nil)
}

func TestGroupAdminIsAnAdminInSessionsOfTheProviderOnly(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	e.allowGroupAdmins(t)

	ops, opsID := e.browserSignedInWith(t, "ops", []string{"ops"})
	e.expectAdminRight(t, opsID, adminRight{true, true})
	expectIsAdmin(t, ops, true)
	if synced := e.auditDetails(t, "oidc.groups_synced"); len(synced) != 1 || synced[0]["admin"] != "granted" {
		t.Fatalf("audit of the grant: %v", synced)
	}
	var listed obj
	for _, u := range ops.expectList(http.StatusOK, "GET", "/api/admin/users", nil) {
		if id(u) == opsID {
			listed = u
		}
	}
	if listed["is_admin"] != true || listed["admin_via_sso"] != true {
		t.Fatalf("the user list shows %v", listed)
	}

	// An API token never carries admin rights, the person's other sessions lack the provider.
	token := createToken(t, ops, "ci", nil)
	if status, _ := e.withToken(token, "GET", "/api/admin/users", nil); status == http.StatusOK {
		t.Fatal("an API token of a group admin reached an admin route")
	}
	if _, err := e.pool.Exec(t.Context(), `DELETE FROM session_oidc`); err != nil {
		t.Fatal(err)
	}
	expectIsAdmin(t, ops, false)
	ops.expectStatus(http.StatusForbidden, "PUT", "/api/admin/oidc/group-mappings", obj{"mappings": []obj{}})
}

func TestGroupAdminNeedsASessionOfTheConfiguredIssuer(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	e.allowGroupAdmins(t)
	ops, opsID := e.browserSignedInWith(t, "ops", []string{"ops"})
	expectIsAdmin(t, ops, true)

	// A session of another issuer (the setting changed since) is no admin session.
	if _, err := e.pool.Exec(t.Context(), `UPDATE session_oidc SET issuer = 'https://other.example.com'`); err != nil {
		t.Fatal(err)
	}
	expectIsAdmin(t, ops, false)

	// A password session of the same person is an ordinary user, its answers say so too.
	e.admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+opsID, obj{"password": "temporary-password-1"})
	pw := e.newClient()
	login := pw.expect(http.StatusOK, "POST", "/api/auth/login", obj{"email": "ops@example.com", "password": "temporary-password-1"})
	if login["is_admin"] != false {
		t.Fatalf("a password login answers %v", login)
	}
	updated := pw.expect(http.StatusOK, "PATCH", "/api/me", obj{"current_password": "temporary-password-1", "password": "another-password-2"})
	if updated["is_admin"] != false {
		t.Fatalf("PATCH /api/me in a password session answers %v", updated)
	}
	expectIsAdmin(t, pw, false)
	e.expectAdminRight(t, opsID, adminRight{true, true})
}

func TestGroupAdminLeavesWithTheGroup(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	e.allowGroupAdmins(t)
	ops, opsID := e.browserSignedInWith(t, "ops", []string{"ops"})

	e.signInWith(t, "ops", []string{"staff"})
	e.expectAdminRight(t, opsID, adminRight{false, false})
	expectIsAdmin(t, ops, false)
	synced := e.auditDetails(t, "oidc.groups_synced")
	if len(synced) != 2 || synced[1]["admin"] != "revoked" {
		t.Fatalf("audit of the revocation: %v", synced)
	}
	// An unchanged login writes nothing.
	e.signInWith(t, "ops", []string{"staff"})
	if len(e.auditDetails(t, "oidc.groups_synced")) != 2 {
		t.Fatal("a login that changed nothing was audited")
	}
}

func TestGroupSyncNeverTouchesAManualAdmin(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	e.allowGroupAdmins(t)
	sam := e.signInWith(t, "sam", []string{"staff"})
	e.admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+sam, obj{"is_admin": true})

	e.signInWith(t, "sam", []string{"ops"})
	e.expectAdminRight(t, sam, adminRight{true, false})
	e.signInWith(t, "sam", []string{})
	e.expectAdminRight(t, sam, adminRight{true, false})
	if len(e.auditDetails(t, "oidc.groups_synced")) != 0 {
		t.Fatal("the sync wrote an audit row for a manual admin")
	}
}

func TestAdminWhoIsDemotedByHandStaysDemotedWhileTheGroupGivesTheRight(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	e.allowGroupAdmins(t)
	ops := e.signInWith(t, "ops", []string{"ops"})

	e.admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+ops, obj{"is_admin": false})
	e.expectAdminRight(t, ops, adminRight{false, false})
	if !e.hasAdminExclusion(t, ops) {
		t.Fatal("a demotion by hand left no exclusion")
	}
	e.signInWith(t, "ops", []string{"ops"})
	e.expectAdminRight(t, ops, adminRight{false, false})

	// Once the group no longer gives the right the exclusion goes, and a later join works again.
	e.signInWith(t, "ops", []string{})
	if e.hasAdminExclusion(t, ops) {
		t.Fatal("the exclusion outlived the group")
	}
	e.signInWith(t, "ops", []string{"ops"})
	e.expectAdminRight(t, ops, adminRight{true, true})
}

func TestAdminWhoIsPromotedByHandKeepsTheRightAndNeedsSudo(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	e.allowGroupAdmins(t)
	ops := e.signInWith(t, "ops", []string{"ops"})

	e.endSudo()
	e.admin.expectStatus(http.StatusForbidden, "PATCH", "/api/admin/users/"+ops, obj{"is_admin": true})
	e.admin.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": e.admin.password})
	e.admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+ops, obj{"is_admin": true})
	e.expectAdminRight(t, ops, adminRight{true, false})
	if e.hasAdminExclusion(t, ops) {
		t.Fatal("a promotion by hand left an exclusion")
	}
	e.signInWith(t, "ops", []string{})
	e.expectAdminRight(t, ops, adminRight{true, false})
}

func TestGroupAdminsNeverCountForTheLastAdminRule(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	e.allowGroupAdmins(t)
	ops, opsID := e.browserSignedInWith(t, "ops", []string{"ops"})

	// The one local admin cannot go, whoever asks, while a group admin exists.
	e.admin.expectStatus(http.StatusConflict, "PATCH", "/api/admin/users/"+e.admin.id, obj{"deactivated": true})
	e.admin.expectStatus(http.StatusConflict, "PATCH", "/api/admin/users/"+e.admin.id, obj{"is_admin": false})
	// A group admin does the work of an admin, also on the admin's own account settings.
	ops.expect(http.StatusOK, "PATCH", "/api/admin/users/"+opsID, obj{"storage_limit_mb": 5})
	// A group admin can be deactivated: it is no loss of the last admin.
	e.admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+opsID, obj{"deactivated": true})
	e.expectAdminRight(t, opsID, adminRight{true, true})
}

// expectLocalAdminOnly checks that the request is refused with the message that names the rule.
func expectLocalAdminOnly(t *testing.T, c *client, method, path string, body any) {
	t.Helper()
	var answer obj
	if status := c.do(method, path, body, &answer); status != http.StatusForbidden || !strings.Contains(fmt.Sprint(answer["error"]), "only a local admin can") {
		t.Fatalf("%s %s: status %d, %v", method, path, status, answer)
	}
}

func TestGroupAdminsMayNotChangeWhatOutlastsTheGroup(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	e.allowGroupAdmins(t)
	ops, opsID := e.browserSignedInWith(t, "ops", []string{"ops"})
	other, otherID := e.browserSignedInWith(t, "other", []string{"staff"})
	_ = other
	team := e.createTeam(t, "One")

	// Permanent admins: neither made, nor removed, not even their own right.
	expectLocalAdminOnly(t, ops, "PATCH", "/api/admin/users/"+otherID, obj{"is_admin": true})
	expectLocalAdminOnly(t, ops, "PATCH", "/api/admin/users/"+opsID, obj{"is_admin": true})
	expectLocalAdminOnly(t, ops, "PATCH", "/api/admin/users/"+opsID, obj{"is_admin": false})
	expectLocalAdminOnly(t, ops, "PATCH", "/api/admin/users/"+e.admin.id, obj{"is_admin": false})
	// The credentials and sessions of another admin.
	expectLocalAdminOnly(t, ops, "PATCH", "/api/admin/users/"+e.admin.id, obj{"password": "a-new-password-1"})
	expectLocalAdminOnly(t, ops, "PATCH", "/api/admin/users/"+e.admin.id, obj{"deactivated": true})
	// The sign-in settings and the mappings.
	for _, change := range []obj{
		{"oidc_scopes": "openid email groups"},
		{"oidc_groups_claim": "roles"},
		{"oidc_groups_grant_admin": false},
		{"google_client_id": "x"},
		{"github_client_id": "x"},
		// Where the reset mails of a local admin go decides who can take their account.
		{"smtp_host": "smtp.evil.example"},
		{"public_url": "https://evil.example"},
		{"smtp_from_address": "a@evil.example"},
		// The audit log may not be shortened.
		{"audit_retention_days": 1},
	} {
		expectLocalAdminOnly(t, ops, "PATCH", "/api/admin/settings", change)
	}
	// Boards: no joining, taking over or opening up a board with a right that the provider can take away.
	board := id(e.admin.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Private"}))
	expectLocalAdminOnly(t, ops, "POST", "/api/admin/boards/"+board+"/join", nil)
	expectLocalAdminOnly(t, ops, "PATCH", "/api/admin/boards/"+board, obj{"owner_user_id": opsID})
	// Opening a board to more people is such access too; closing it and archiving are not.
	expectLocalAdminOnly(t, ops, "PATCH", "/api/admin/boards/"+board, obj{"visibility": "instance"})
	expectLocalAdminOnly(t, ops, "PATCH", "/api/admin/boards/"+board, obj{"visibility": "world"})
	e.admin.expect(http.StatusOK, "PATCH", "/api/admin/boards/"+board, obj{"visibility": "instance"})
	expectLocalAdminOnly(t, ops, "PATCH", "/api/admin/boards/"+board, obj{"visibility": "world"})
	ops.expect(http.StatusOK, "PATCH", "/api/admin/boards/"+board, obj{"visibility": "members"})
	ops.expect(http.StatusOK, "PATCH", "/api/admin/boards/"+board, obj{"archived": true})
	ops.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"audit_retention_days": 400})
	expectLocalAdminOnly(t, ops, "PUT", "/api/admin/oidc/group-mappings", obj{"mappings": []obj{adminGroup("ops"), mapping("staff", team, "member")}})
	e.expectAdminRight(t, opsID, adminRight{true, true})

	// The rest of the admin's work is theirs: reading, other people's accounts and other settings.
	ops.expect(http.StatusOK, "GET", "/api/admin/oidc/group-mappings", nil)
	ops.expect(http.StatusOK, "GET", "/api/admin/settings", nil)
	ops.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"max_upload_mb": 3})
	ops.expect(http.StatusOK, "PATCH", "/api/admin/users/"+otherID, obj{"storage_limit_mb": 5})
	// Nobody's password, whether they are an admin or not: whoever sets it controls the account.
	expectLocalAdminOnly(t, ops, "PATCH", "/api/admin/users/"+otherID, obj{"password": "a-new-password-1"})
	// An invite into a team is a team admin's, whom the right of an admin does not make; an invite
	// without a team gives a login with no team or private-board membership.
	ops.expectStatus(http.StatusNotFound, "POST", "/api/invites", obj{"team_id": team})
	ops.expect(http.StatusCreated, "POST", "/api/invites", obj{})
	own := id(ops.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Ops own"}))
	ops.expect(http.StatusCreated, "POST", "/api/invites", obj{"team_id": own})
	invite := e.admin.expect(http.StatusCreated, "POST", "/api/invites", obj{"team_id": team})
	// Only creating needs the role: they can list and revoke what is there.
	if got := ops.expectList(http.StatusOK, "GET", "/api/invites?team_id="+team, nil); len(got) != 1 {
		t.Fatalf("invites of the team: %v", got)
	}
	ops.expectStatus(http.StatusNoContent, "DELETE", "/api/invites/"+id(invite), nil)
	// A name that a deleted board left behind is released by a local admin.
	expectLocalAdminOnly(t, ops, "DELETE", "/api/admin/board-slugs/GONE", nil)
	// A local admin changes all of it.
	e.admin.expect(http.StatusOK, "PUT", "/api/admin/oidc/group-mappings", obj{"mappings": []obj{adminGroup("ops"), mapping("staff", team, "member")}})
}

func TestAPersonCannotMakeThemselvesAdmin(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	e.allowGroupAdmins(t)
	pat, patID := e.browserSignedInWith(t, "pat", []string{"staff"})

	// Not even a group admin makes their own right permanent, which would outlast the group.
	ops, opsID := e.browserSignedInWith(t, "ops", []string{"ops"})
	ops.expectStatus(http.StatusForbidden, "PATCH", "/api/admin/users/"+opsID, obj{"is_admin": true})
	e.expectAdminRight(t, opsID, adminRight{true, true})

	pat.expectStatus(http.StatusForbidden, "PATCH", "/api/admin/users/"+patID, obj{"is_admin": true})
	pat.expectStatus(http.StatusForbidden, "PUT", "/api/admin/oidc/group-mappings", obj{"mappings": []obj{adminGroup("staff")}})
	pat.expectStatus(http.StatusForbidden, "PATCH", "/api/admin/settings", obj{"oidc_groups_grant_admin": true})
	e.expectAdminRight(t, patID, adminRight{false, false})
}

func TestAdminMappingNeedsTheSwitchAndSudo(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	body := obj{"mappings": []obj{adminGroup("ops")}}
	e.admin.expectStatus(http.StatusBadRequest, "PUT", "/api/admin/oidc/group-mappings", body)
	// Without the switch a group in the claim gives nothing.
	ops := e.signInWith(t, "ops", []string{"ops"})
	e.expectAdminRight(t, ops, adminRight{false, false})

	e.endSudo()
	e.admin.expectStatus(http.StatusForbidden, "PATCH", "/api/admin/settings", obj{"oidc_groups_grant_admin": true})
	e.admin.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": e.admin.password})
	settings := e.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"oidc_groups_grant_admin": true})
	if settings["oidc_groups_grant_admin"] != true {
		t.Fatalf("settings: %v", settings)
	}
	for _, field := range listOf(t, settings, "oidc_env_fields") {
		if field == "groups_grant_admin" {
			t.Fatal("the admin switch can be fixed by the environment")
		}
	}
	e.endSudo()
	e.admin.expectStatus(http.StatusForbidden, "PUT", "/api/admin/oidc/group-mappings", body)
	e.admin.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": e.admin.password})
	saved := e.admin.expect(http.StatusOK, "PUT", "/api/admin/oidc/group-mappings", body)
	if mappings := objsOf(t, saved, "mappings"); len(mappings) != 1 || mappings[0]["team_id"] != "" || mappings[0]["role"] != "" {
		t.Fatalf("saved: %v", saved)
	}
	// A mapping has a team and a role, or neither.
	for _, half := range []obj{{"group": "a", "team_id": e.createTeam(t, "One"), "role": ""}, {"group": "a", "team_id": "", "role": "member"}} {
		e.admin.expectStatus(http.StatusBadRequest, "PUT", "/api/admin/oidc/group-mappings", obj{"mappings": []obj{half}})
	}
	// The same group twice for instance admin.
	e.admin.expectStatus(http.StatusBadRequest, "PUT", "/api/admin/oidc/group-mappings", obj{"mappings": []obj{adminGroup("a"), adminGroup("a")}})

	e.signInWith(t, "ops", []string{"ops"})
	e.expectAdminRight(t, ops, adminRight{true, true})
}

func TestTurningTheAdminSwitchOffTakesTheRightAndTheMapping(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	e.allowGroupAdmins(t)
	team := e.createTeam(t, "One")
	e.setMappings(t, adminGroup("ops"), mapping("staff", team, "member"))
	ops, opsID := e.browserSignedInWith(t, "ops", []string{"ops"})
	demoted := e.signInWith(t, "pat", []string{"ops"})
	e.admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+demoted, obj{"is_admin": false})

	e.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"oidc_groups_grant_admin": false})
	e.expectAdminRight(t, opsID, adminRight{false, false})
	expectIsAdmin(t, ops, false)
	if e.hasAdminExclusion(t, demoted) {
		t.Fatal("an admin exclusion outlived the switch")
	}
	saved := e.admin.expect(http.StatusOK, "GET", "/api/admin/oidc/group-mappings", nil)
	if mappings := objsOf(t, saved, "mappings"); len(mappings) != 1 || mappings[0]["group"] != "staff" {
		t.Fatalf("mappings after the switch went off: %v", saved)
	}
	var revoked []obj
	for _, row := range e.auditDetails(t, "user.updated") {
		if row["reason"] == "admin_switch_off" {
			revoked = append(revoked, row)
		}
	}
	if len(revoked) != 1 {
		t.Fatalf("audit rows of the revocation: %v", revoked)
	}
	if rows := e.auditDetails(t, "oidc.group_mappings_changed"); len(rows) != 3 {
		t.Fatalf("audit rows of the mappings: %v", rows)
	}
	// The mapping table can be saved while the switch is off, and a login gives no right.
	e.setMappings(t, mapping("staff", team, "member"))
	e.signInWith(t, "ops", []string{"ops"})
	e.expectAdminRight(t, opsID, adminRight{false, false})
}

func TestRemovingTheAdminMappingTakesTheRight(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	e.allowGroupAdmins(t)
	ops, opsID := e.browserSignedInWith(t, "ops", []string{"ops"})
	// A manual admin is not touched.
	sam := e.signInWith(t, "sam", []string{})
	e.admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+sam, obj{"is_admin": true})

	e.setMappings(t)
	e.expectAdminRight(t, opsID, adminRight{false, false})
	e.expectAdminRight(t, sam, adminRight{true, false})
	expectIsAdmin(t, ops, false)
}

func TestEmptyingTheClaimTakesTheGroupAdminRight(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	e.allowGroupAdmins(t)
	_, opsID := e.browserSignedInWith(t, "ops", []string{"ops"})
	e.admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+e.signInWith(t, "pat", []string{"ops"}), obj{"is_admin": false})

	e.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"oidc_groups_claim": ""})
	e.expectAdminRight(t, opsID, adminRight{false, false})
	var reasons []any
	for _, row := range e.auditDetails(t, "user.updated") {
		reasons = append(reasons, row["reason"])
	}
	if len(reasons) != 2 || reasons[1] != "groups_claim_emptied" {
		t.Fatalf("revocation reasons: %v", reasons)
	}
	// Switching it on again does not bring the right back before a login does.
	e.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"oidc_groups_claim": "groups"})
	e.expectAdminRight(t, opsID, adminRight{false, false})
}

// TestAdminMappingRemovedWhileALoginWaitsGivesNoRight: the login planned the grant with the
// mapping, then waits for the provider lock that the change of the mappings holds.
func TestAdminMappingRemovedWhileALoginWaitsGivesNoRight(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	e.allowGroupAdmins(t)

	change := e.begin(t, providerLockSQL)
	b := e.browser()
	claims := map[string]any{"sub": "ops", "email": "ops@example.com", "groups": []string{"ops"}}
	location := callbackAsync(b, e.startLogin(t, b, loginOptions{claims: claims}))
	e.waitForWaiters(t, 1)
	if _, err := change.Exec(t.Context(), `DELETE FROM oidc_group_mappings`); err != nil {
		t.Fatal(err)
	}
	if err := change.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	me := e.expectSignedIn(t, b, <-location)
	e.expectAdminRight(t, strOf(t, me, "id"), adminRight{false, false})
	e.expectNoDeadlock(t)
}

func TestOnlyTheRequesterOfAGroupRightSeesIsAdminViaSSO(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	e.allowGroupAdmins(t)
	ops, opsID := e.browserSignedInWith(t, "ops", []string{"ops"})

	if ops.expect(http.StatusOK, "GET", "/api/me", nil)["is_admin_via_sso"] != true {
		t.Fatal("a group admin's /api/me does not say the right comes from a group")
	}
	if e.admin.expect(http.StatusOK, "GET", "/api/me", nil)["is_admin_via_sso"] == true {
		t.Fatal("a local admin's /api/me says the right comes from a group")
	}
	// Nobody else's JSON says it, whoever looks.
	for _, u := range e.admin.expectList(http.StatusOK, "GET", "/api/admin/users", nil) {
		if u["is_admin_via_sso"] == true {
			t.Fatalf("the user list says %v is an admin via SSO: %v", id(u), u)
		}
	}
	team := e.createTeam(t, "One")
	e.admin.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": opsID, "role": "member"})
	for _, m := range objsOf(t, ops.expect(http.StatusOK, "GET", "/api/teams/"+team, nil), "members") {
		if m["is_admin_via_sso"] == true {
			t.Fatalf("a team member says it: %v", m)
		}
	}
}
