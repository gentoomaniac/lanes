package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// groupsEnv is a server with the groups claim "groups" switched on, and its admin.
type groupsEnv struct {
	*oidcEnv
	admin *client
}

func newGroupsEnv(t *testing.T) *groupsEnv {
	t.Helper()
	e := newOIDCEnv(t)
	admin := e.register("admin")
	admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"oidc_groups_claim": "groups"})
	return &groupsEnv{oidcEnv: e, admin: admin}
}

func (e *groupsEnv) createTeam(t *testing.T, name string) string {
	t.Helper()
	return id(e.admin.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": name}))
}

func mapping(group, teamID, role string) obj {
	return obj{"group": group, "team_id": teamID, "role": role}
}

func (e *groupsEnv) setMappings(t *testing.T, mappings ...obj) {
	t.Helper()
	if mappings == nil {
		mappings = []obj{}
	}
	e.admin.expect(http.StatusOK, "PUT", "/api/admin/oidc/group-mappings", obj{"mappings": mappings})
}

// signInWith logs the person (sub) in with the groups claim, which is absent for nil, and returns
// their user id.
func (e *groupsEnv) signInWith(t *testing.T, sub string, groups any) string {
	t.Helper()
	_, userID := e.browserSignedInWith(t, sub, groups)
	return userID
}

// browserSignedInWith is signInWith that also returns the browser of the new session.
func (e *groupsEnv) browserSignedInWith(t *testing.T, sub string, groups any) (*client, string) {
	t.Helper()
	b := e.browser()
	claims := map[string]any{"sub": sub, "email": sub + "@example.com", "groups": groups}
	me := e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{claims: claims}))
	return b, strOf(t, me, "id")
}

type membership struct {
	role              string
	isGranted, isKept bool
}

// membershipOf is the person's row in the team, nil for none.
func (e *groupsEnv) membershipOf(t *testing.T, userID, teamID string) *membership {
	t.Helper()
	var m membership
	err := e.pool.QueryRow(t.Context(), `SELECT role, oidc_granted, oidc_kept FROM team_members WHERE team_id = $1 AND user_id = $2`,
		teamID, userID).Scan(&m.role, &m.isGranted, &m.isKept)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return &m
}

func (e *groupsEnv) expectMembership(t *testing.T, userID, teamID string, want *membership) {
	t.Helper()
	got := e.membershipOf(t, userID, teamID)
	if (got == nil) != (want == nil) || (got != nil && *got != *want) {
		t.Fatalf("membership %+v, want %+v", got, want)
	}
}

func (e *groupsEnv) hasExclusion(t *testing.T, userID, teamID string) bool {
	t.Helper()
	var isExcluded bool
	err := e.pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM oidc_group_exclusions WHERE user_id = $1 AND team_id = $2)`, userID, teamID).Scan(&isExcluded)
	if err != nil {
		t.Fatal(err)
	}
	return isExcluded
}

// auditDetails are the details of the audit rows of the kind, oldest first.
func (e *groupsEnv) auditDetails(t *testing.T, kind string) []obj {
	t.Helper()
	rows, err := e.pool.Query(t.Context(), `SELECT details FROM audit_log WHERE kind = $1 ORDER BY id`, kind)
	if err != nil {
		t.Fatal(err)
	}
	raws, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		t.Fatal(err)
	}
	var details []obj
	for _, raw := range raws {
		var d obj
		if err := json.Unmarshal(raw, &d); err != nil {
			t.Fatal(err)
		}
		details = append(details, d)
	}
	return details
}

func TestGroupSyncAddsChangesAndRemovesWhatTheGroupsGive(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	t1, t2 := e.createTeam(t, "One"), e.createTeam(t, "Two")
	e.setMappings(t,
		mapping("staff", t1, "member"), mapping("staff", t2, "admin"),
		mapping("leads", t1, "owner"))

	userID := e.signInWith(t, "pat", []string{"staff"})
	e.expectMembership(t, userID, t1, &membership{"member", true, false})
	e.expectMembership(t, userID, t2, &membership{"admin", true, false})
	synced := e.auditDetails(t, "oidc.groups_synced")
	if len(synced) != 1 || len(listOf(t, synced[0], "added")) != 2 || synced[0]["provider"] != "oidc" {
		t.Fatalf("audit of the first login: %v", synced)
	}
	// The group names are not copied into the audit row.
	if raw, _ := json.Marshal(synced[0]); strings.Contains(string(raw), "staff") {
		t.Fatalf("the audit row names a group: %s", raw)
	}

	// Several groups for one team give the highest role; a change goes up and down.
	e.signInWith(t, "pat", []string{"staff", "leads"})
	e.expectMembership(t, userID, t1, &membership{"owner", true, false})
	e.signInWith(t, "pat", []string{"staff"})
	e.expectMembership(t, userID, t1, &membership{"member", true, false})

	// What the groups stop giving is taken back; what they still give stays.
	e.signInWith(t, "pat", []string{"other"})
	e.expectMembership(t, userID, t1, nil)
	e.expectMembership(t, userID, t2, nil)
	if e.hasExclusion(t, userID, t1) || e.hasExclusion(t, userID, t2) {
		t.Fatal("a removal by the sync leaves an exclusion")
	}
	if got := e.auditDetails(t, "oidc.groups_synced"); len(got) != 4 {
		t.Fatalf("%d audit rows, want one for each of the four logins that changed something", len(got))
	}

	// A login that changes nothing writes nothing.
	e.signInWith(t, "pat", []string{"other"})
	if got := e.auditDetails(t, "oidc.groups_synced"); len(got) != 4 {
		t.Fatalf("%d audit rows after a login that changed nothing", len(got))
	}
}

func TestGroupSyncTreatsAnAbsentClaimAsNoGroupsAndReadsOneString(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	team := e.createTeam(t, "One")
	e.setMappings(t, mapping("staff", team, "member"))

	// One group as a plain string, as some providers send it.
	userID := e.signInWith(t, "pat", "staff")
	e.expectMembership(t, userID, team, &membership{"member", true, false})
	// A provider that leaves the claim out for a person without groups must not keep the grant.
	e.signInWith(t, "pat", nil)
	e.expectMembership(t, userID, team, nil)
}

func TestGroupSyncSkipsAClaimItCannotRead(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	team := e.createTeam(t, "One")
	e.setMappings(t, mapping("staff", team, "member"))
	userID := e.signInWith(t, "pat", []string{"staff"})

	tooMany := make([]string, 1001)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("g%d", i)
	}
	unreadable := map[string]map[string]any{
		"type":     {"groups": map[string]any{"staff": true}},
		"too_many": {"groups": tooMany},
		"overage":  {"groups": nil, "_claim_names": map[string]any{"groups": "src1"}, "_claim_sources": map[string]any{"src1": map[string]any{"endpoint": "https://graph.example/groups"}}},
		"hasgroup": {"groups": nil, "hasgroups": true},
		"null":     {"groups": []any{nil}},
		"mixed":    {"groups": []any{"staff", nil}},
	}
	reasons := map[string]string{"type": "type", "too_many": "too_many", "overage": "overage", "hasgroup": "overage", "null": "type", "mixed": "type"}
	var want []string
	for name, claims := range unreadable {
		claims["sub"], claims["email"] = "pat", "pat@example.com"
		b := e.browser()
		e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{claims: claims}))
		e.expectMembership(t, userID, team, &membership{"member", true, false})
		want = append(want, reasons[name])
	}
	var got []string
	for _, details := range e.auditDetails(t, "oidc.groups_unreadable") {
		got = append(got, strOf(t, details, "reason"))
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("unreadable reasons %v, want %v", got, want)
	}
}

func TestGroupSyncIsOffWithoutTheClaimAndOnlyForLogins(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	team := e.createTeam(t, "One")
	e.setMappings(t, mapping("staff", team, "member"))
	b := e.browser()
	claims := map[string]any{"groups": []string{"staff"}}
	me := e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{claims: claims}))
	userID := strOf(t, me, "id")
	e.expectMembership(t, userID, team, &membership{"member", true, false})

	// A re-authentication does not sync, whatever its token says.
	authURL, _ := e.startBound(t, b, "/api/me/sudo/oidc")
	e.callback(t, b, e.authorize(t, b, authURL, loginOptions{claims: map[string]any{"groups": []string{}}}))
	e.expectMembership(t, userID, team, &membership{"member", true, false})
	// Neither does linking the provider to an account that signed up with a password.
	var otherTeam string
	if err := e.pool.QueryRow(t.Context(), `INSERT INTO teams (name) VALUES ('Other') RETURNING id`).Scan(&otherTeam); err != nil {
		t.Fatal(err)
	}
	e.setMappings(t, mapping("staff", team, "member"), mapping("staff", otherTeam, "member"))
	e.admin.noRedirects()
	authURL, _ = e.startBound(t, e.admin, "/api/me/identities/oidc/link")
	e.callback(t, e.admin, e.authorize(t, e.admin, authURL, loginOptions{claims: map[string]any{"sub": "admin-sub", "groups": []string{"staff"}}}))
	e.expectMembership(t, e.admin.id, otherTeam, nil)
	e.setMappings(t, mapping("staff", team, "member"))

	// The claim emptied: nothing is synced any more.
	e.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"oidc_groups_claim": ""})
	other := e.signInWith(t, "sam", []string{"staff"})
	e.expectMembership(t, other, team, nil)
}

func TestGroupSyncNeverChangesAManualMembership(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	team := e.createTeam(t, "One")
	e.setMappings(t, mapping("leads", team, "owner"))

	// A manual member stays a manual member, though a group would give a higher role.
	userID := e.signInWith(t, "pat", nil)
	e.admin.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": userID, "role": "member"})
	e.signInWith(t, "pat", []string{"leads"})
	e.expectMembership(t, userID, team, &membership{"member", false, false})
	// And it stays when the groups go away.
	e.signInWith(t, "pat", []string{})
	e.expectMembership(t, userID, team, &membership{"member", false, false})

	// A role changed by hand takes a group-given row over.
	other := e.signInWith(t, "sam", []string{"leads"})
	e.expectMembership(t, other, team, &membership{"owner", true, false})
	e.admin.expect(http.StatusOK, "PATCH", "/api/teams/"+team+"/members/"+other, obj{"role": "admin"})
	e.expectMembership(t, other, team, &membership{"admin", false, false})
	e.signInWith(t, "sam", []string{"leads"})
	e.expectMembership(t, other, team, &membership{"admin", false, false})
}

func TestRemovingAGroupGivenMemberByHandLeavesAnExclusion(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	team := e.createTeam(t, "One")
	e.setMappings(t, mapping("staff", team, "member"))

	// By a team admin.
	userID := e.signInWith(t, "pat", []string{"staff"})
	e.admin.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+team+"/members/"+userID, nil)
	e.expectMembership(t, userID, team, nil)
	if !e.hasExclusion(t, userID, team) {
		t.Fatal("no exclusion after the removal of a group-given member")
	}
	// The sync honours it while the group still gives the team ...
	e.signInWith(t, "pat", []string{"staff"})
	e.expectMembership(t, userID, team, nil)
	if !e.hasExclusion(t, userID, team) {
		t.Fatal("the exclusion went while the group still gives the team")
	}
	// ... clears it when the group no longer does, and a person who rejoins gets the team again.
	e.signInWith(t, "pat", []string{})
	if e.hasExclusion(t, userID, team) {
		t.Fatal("the exclusion outlived the group")
	}
	e.signInWith(t, "pat", []string{"staff"})
	e.expectMembership(t, userID, team, &membership{"member", true, false})

	// By the person leaving.
	b := e.browser()
	claims := map[string]any{"sub": "pat", "email": "pat@example.com", "groups": []string{"staff"}}
	e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{claims: claims}))
	b.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+team+"/members/"+userID, nil)
	if !e.hasExclusion(t, userID, team) {
		t.Fatal("no exclusion after a group-given member left")
	}

	// A manual membership that is removed leaves none: the mapping adds the person again.
	sam := e.signInWith(t, "sam", nil)
	e.admin.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": sam, "role": "member"})
	e.admin.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+team+"/members/"+sam, nil)
	if e.hasExclusion(t, sam, team) {
		t.Fatal("removing a manual member left an exclusion")
	}
	e.signInWith(t, "sam", []string{"staff"})
	e.expectMembership(t, sam, team, &membership{"member", true, false})
}

func TestGroupSyncKeepsTheLastOwnerAndSaysSoOnce(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	team := e.createTeam(t, "One")
	e.setMappings(t, mapping("leads", team, "owner"))
	// The admin who made the team leaves it, so that the group-given owner is the only one.
	pat, userID := e.browserSignedInWith(t, "pat", []string{"leads"})
	e.admin.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+team+"/members/"+e.admin.id, nil)

	for range 3 {
		e.signInWith(t, "pat", []string{})
		e.expectMembership(t, userID, team, &membership{"owner", true, true})
	}
	var kept []any
	for _, details := range e.auditDetails(t, "oidc.groups_synced") {
		if k, ok := details["kept"].([]any); ok {
			kept = append(kept, k...)
		}
	}
	if len(kept) != 1 || kept[0].(obj)["reason"] != "last_owner" || kept[0].(obj)["team_id"] != team {
		t.Fatalf("kept rows of the audit log: %v", kept)
	}

	// Once another owner exists the grant goes with the group.
	other := e.signInWith(t, "sam", nil)
	pat.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": other, "role": "owner"})
	e.signInWith(t, "pat", []string{})
	e.expectMembership(t, userID, team, nil)
}
