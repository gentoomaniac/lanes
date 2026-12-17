package api_test

import (
	"net/http"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/config"
)

// newGroupsEnvViaSettings is a groups environment whose provider is set up in the settings, which
// a test can change again (the environment would fix the provider), with the admin group "ops".
func newGroupsEnvViaSettings(t *testing.T) *groupsEnv {
	t.Helper()
	idp := newFakeIdP(t)
	e := &oidcEnv{env: newEnv(t, withConfig(config.Config{RegistrationMode: config.RegistrationOpen})), idp: idp}
	admin := e.register("admin")
	e.configureOIDC(admin)
	admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"oidc_groups_claim": "groups", "oidc_groups_grant_admin": true})
	g := &groupsEnv{oidcEnv: e, admin: admin}
	g.setMappings(t, adminGroup("ops"))
	return g
}

func TestOnlyTheLoginThatGaveTheRightMakesAnAdminSession(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	e.allowGroupAdmins(t)

	// A session of the same person that was made without the group is no admin session, also
	// when a later login gives the right.
	notMapped, opsID := e.browserSignedInWith(t, "ops", []string{"staff"})
	mapped, _ := e.browserSignedInWith(t, "ops", []string{"ops"})
	e.expectAdminRight(t, opsID, adminRight{true, true})
	expectIsAdmin(t, mapped, true)
	expectIsAdmin(t, notMapped, false)
}

func TestSessionsFromBeforeTheSwitchAreNeverAdminSessions(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	before, _ := e.browserSignedInWith(t, "ops", []string{"ops"})
	e.allowGroupAdmins(t)
	after, opsID := e.browserSignedInWith(t, "ops", []string{"ops"})
	e.expectAdminRight(t, opsID, adminRight{true, true})
	expectIsAdmin(t, after, true)
	expectIsAdmin(t, before, false)
}

func TestChangingTheAdminGroupsEndsTheAdminSessionsAndKeepsTheMembersOfTheRest(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	e.allowGroupAdmins(t)
	e.setMappings(t, adminGroup("ops"), adminGroup("ops2"))
	opsSession, opsID := e.browserSignedInWith(t, "ops", []string{"ops"})
	ops2Session, ops2ID := e.browserSignedInWith(t, "ops2", []string{"ops2"})
	expectIsAdmin(t, opsSession, true)
	expectIsAdmin(t, ops2Session, true)

	// Without ops2 only the people of ops keep the right, and nobody's session is an admin
	// session until they sign in again.
	e.setMappings(t, adminGroup("ops"))
	e.expectAdminRight(t, opsID, adminRight{true, true})
	e.expectAdminRight(t, ops2ID, adminRight{false, false})
	expectIsAdmin(t, opsSession, false)
	expectIsAdmin(t, ops2Session, false)
	opsAgain, _ := e.browserSignedInWith(t, "ops", []string{"ops"})
	expectIsAdmin(t, opsAgain, true)

	// A mapping that is removed and added again does not bring the old sessions back.
	e.setMappings(t)
	e.setMappings(t, adminGroup("ops"))
	expectIsAdmin(t, opsAgain, false)
	opsLast, _ := e.browserSignedInWith(t, "ops", []string{"ops"})
	expectIsAdmin(t, opsLast, true)

	// A person with no stored groups loses the right when a mapping changes.
	if _, err := e.pool.Exec(t.Context(), `UPDATE session_oidc SET groups = NULL`); err != nil {
		t.Fatal(err)
	}
	e.setMappings(t, adminGroup("ops"), adminGroup("other"))
	e.expectAdminRight(t, opsID, adminRight{false, false})
}

func TestGroupAdminLosesTheRightWhenTheClaimCannotBeRead(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	e.allowGroupAdmins(t)
	team := e.createTeam(t, "One")
	e.setMappings(t, adminGroup("ops"), mapping("staff", team, "member"))
	first, opsID := e.browserSignedInWith(t, "ops", []string{"ops", "staff"})
	expectIsAdmin(t, first, true)

	// An overage marker or a claim of the wrong type: the teams stay as they are, the right goes.
	for _, claim := range []any{map[string]any{"not": "a list"}, []any{"ops", 5}} {
		second, _ := e.browserSignedInWith(t, "ops", claim)
		expectIsAdmin(t, second, false)
		e.expectAdminRight(t, opsID, adminRight{false, false})
		e.expectMembership(t, opsID, team, &membership{"member", true, false})
		e.signInWith(t, "ops", []string{"ops", "staff"})
		e.expectAdminRight(t, opsID, adminRight{true, true})
	}
	revoked := 0
	for _, row := range e.auditDetails(t, "oidc.groups_unreadable") {
		if row["admin"] == "revoked" {
			revoked++
		}
	}
	if revoked != 2 {
		t.Fatalf("the audit rows of the unreadable claims say the right was revoked %d times, want 2", revoked)
	}
}

// TestChangesOfTheProviderEndTheAdminSessionsForGood: whatever makes the provider another one or
// not work ends the admin sessions, also at the moment of the request, and coming back to the old
// setting does not bring them back.
func TestChangesOfTheProviderEndTheAdminSessionsForGood(t *testing.T) {
	t.Parallel()
	changes := map[string]struct{ away, back obj }{
		"the issuer":            {obj{"oidc_issuer": ""}, nil},
		"the client id":         {obj{"oidc_client_id": ""}, obj{"oidc_client_id": fakeClientID}},
		"the public url":        {obj{"public_url": ""}, obj{"public_url": "http://lanes.test"}},
		"another issuer":        {obj{"oidc_issuer": "https://other.example.com"}, nil},
		"the admin switch only": {obj{"oidc_groups_grant_admin": false}, obj{"oidc_groups_grant_admin": true}},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newGroupsEnvViaSettings(t)
			ops, opsID := e.browserSignedInWith(t, "ops", []string{"ops"})
			expectIsAdmin(t, ops, true)

			e.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", change.away)
			expectIsAdmin(t, ops, false)
			if change.back == nil {
				e.configureOIDC(e.admin)
			} else {
				e.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", change.back)
			}
			if name == "the admin switch only" {
				e.setMappings(t, adminGroup("ops"))
			}
			// The setting is as it was, the session is not an admin session.
			expectIsAdmin(t, ops, false)
			again, _ := e.browserSignedInWith(t, "ops", []string{"ops"})
			e.expectAdminRight(t, opsID, adminRight{true, true})
			expectIsAdmin(t, again, true)
			expectIsAdmin(t, ops, false)
		})
	}
}

// TestIssuerChangeMakesAGroupAdminsRequestWaitAndThenRefusesIt: the change locks the group admins
// before it waits for the provider lock, so a request that a group admin starts meanwhile waits
// for the change and then finds that the right has ended.
func TestIssuerChangeMakesAGroupAdminsRequestWaitAndThenRefusesIt(t *testing.T) {
	t.Parallel()
	e := newGroupsEnvViaSettings(t)
	ops, opsID := e.browserSignedInWith(t, "ops", []string{"ops"})
	expectIsAdmin(t, ops, true)

	held := e.begin(t, providerLockSQL)
	change := make(chan int, 1)
	go func() { change <- e.admin.do("PATCH", "/api/admin/settings", obj{"oidc_issuer": ""}, nil) }()
	e.waitForWaiters(t, 1)
	request := make(chan int, 1)
	go func() { request <- ops.do("PATCH", "/api/admin/users/"+opsID, obj{"storage_limit_mb": 5}, nil) }()
	e.waitForWaiters(t, 2)
	select {
	case status := <-request:
		t.Fatalf("the request of the group admin did not wait for the change (status %d)", status)
	default:
	}
	if err := held.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if status := <-change; status != http.StatusOK {
		t.Fatalf("the change: status %d", status)
	}
	if status := <-request; status != http.StatusForbidden {
		t.Fatalf("the request after the change: status %d, want 403", status)
	}
	e.expectNoDeadlock(t)
}

// TestSessionsStampedBeforeTheRightEndedDoNotComeBack: whatever ended the person's right, a later
// login that gives it again does not make the older sessions admin sessions.
func TestSessionsStampedBeforeTheRightEndedDoNotComeBack(t *testing.T) {
	t.Parallel()
	endings := map[string]any{
		"a login without the group":      []string{"staff"},
		"a login with an unreadable one": map[string]any{"not": "a list"},
	}
	for name, claim := range endings {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newGroupsEnv(t)
			e.allowGroupAdmins(t)
			first, opsID := e.browserSignedInWith(t, "ops", []string{"ops"})
			expectIsAdmin(t, first, true)

			e.signInWith(t, "ops", claim)
			e.expectAdminRight(t, opsID, adminRight{false, false})
			expectIsAdmin(t, first, false)

			again, _ := e.browserSignedInWith(t, "ops", []string{"ops"})
			e.expectAdminRight(t, opsID, adminRight{true, true})
			expectIsAdmin(t, again, true)
			expectIsAdmin(t, first, false)
		})
	}

	t.Run("a demotion by hand", func(t *testing.T) {
		t.Parallel()
		e := newGroupsEnv(t)
		e.allowGroupAdmins(t)
		first, opsID := e.browserSignedInWith(t, "ops", []string{"ops"})
		e.admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+opsID, obj{"is_admin": false})
		e.signInWith(t, "ops", []string{})
		e.signInWith(t, "ops", []string{"ops"})
		e.expectAdminRight(t, opsID, adminRight{true, true})
		expectIsAdmin(t, first, false)
	})
}

// TestServerWithAnotherProviderThanTheRecordedOneGivesNoAdminSessions: a server whose own issuer
// or enabled state is not what the generation was recorded for (an old environment in a rolling
// change) neither makes admin sessions nor accepts them.
func TestServerWithAnotherProviderThanTheRecordedOneGivesNoAdminSessions(t *testing.T) {
	t.Parallel()
	for name, stale := range map[string]string{
		"another issuer": `UPDATE oidc_admin_config SET issuer = 'https://newer.example.com'`,
		"not enabled":    `UPDATE oidc_admin_config SET is_enabled = false`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newGroupsEnv(t)
			e.allowGroupAdmins(t)
			ops, opsID := e.browserSignedInWith(t, "ops", []string{"ops"})
			expectIsAdmin(t, ops, true)

			var recorded string
			if err := e.pool.QueryRow(t.Context(), `SELECT issuer FROM oidc_admin_config`).Scan(&recorded); err != nil || recorded == "" {
				t.Fatalf("the issuer of the generation: %q (%v)", recorded, err)
			}
			e.exec(stale)
			expectIsAdmin(t, ops, false)
			made, _ := e.browserSignedInWith(t, "ops", []string{"ops"})
			e.expectAdminRight(t, opsID, adminRight{true, true})
			expectIsAdmin(t, made, false)
			if e.count(`SELECT count(*) FROM session_oidc WHERE admin_generation IS NOT NULL`) != 1 {
				t.Fatal("a session was stamped for a provider the generation was not made for")
			}
		})
	}
}

// TestShorteningTheAuditRetentionIsJudgedAgainstTheValueThatStandsUnderTheLock: a local admin sets
// 0 (keep everything) while a group admin's "raise" to 400 waits for the lock of the setting; once
// the 0 stands, 400 is a shortening and is refused.
func TestShorteningTheAuditRetentionIsJudgedAgainstTheValueThatStandsUnderTheLock(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	e.allowGroupAdmins(t)
	ops, _ := e.browserSignedInWith(t, "ops", []string{"ops"})
	e.admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"audit_retention_days": 100})

	holder := e.begin(t, `SELECT pg_advisory_xact_lock(hashtextextended('server_setting:' || $1, 0))`, "audit_retention_days")
	request := make(chan int, 1)
	go func() { request <- ops.do("PATCH", "/api/admin/settings", obj{"audit_retention_days": 400}, nil) }()
	e.waitForWaiters(t, 1)
	if _, err := holder.Exec(t.Context(), `UPDATE server_settings SET value = '0' WHERE key = 'audit_retention_days'`); err != nil {
		t.Fatal(err)
	}
	if err := holder.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if status := <-request; status != http.StatusForbidden {
		t.Fatalf("a group admin's change that is a shortening when it runs: status %d, want 403", status)
	}
	var days string
	if err := e.pool.QueryRow(t.Context(), `SELECT value::text FROM server_settings WHERE key = 'audit_retention_days'`).Scan(&days); err != nil || days != "0" {
		t.Fatalf("the retention is %s (%v), want 0", days, err)
	}
}

// TestStartOfAServerWithAnotherIssuerEndsTheAdminSessions: the start records the issuer it finds,
// which starts a new generation, so the sessions of the groups' admins stop being admin sessions.
func TestStartOfAServerWithAnotherIssuerEndsTheAdminSessions(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	e.allowGroupAdmins(t)
	ops, _ := e.browserSignedInWith(t, "ops", []string{"ops"})
	expectIsAdmin(t, ops, true)
	var before int
	if err := e.pool.QueryRow(t.Context(), `SELECT generation FROM oidc_admin_config`).Scan(&before); err != nil {
		t.Fatal(err)
	}

	e.startAnotherServer(t.Context(), t, config.Config{
		RegistrationMode: config.RegistrationOpen, PublicURL: "http://lanes.test", OIDCIssuer: "https://other.example.com",
		OIDCClientID: fakeClientID, OIDCClientSecret: fakeClientSecret,
	})
	var after int
	var issuer string
	if err := e.pool.QueryRow(t.Context(), `SELECT generation, issuer FROM oidc_admin_config`).Scan(&after, &issuer); err != nil {
		t.Fatal(err)
	}
	if after != before+1 || issuer != "https://other.example.com" {
		t.Fatalf("generation %d -> %d, issuer %q after the start", before, after, issuer)
	}
	expectIsAdmin(t, ops, false)
}
