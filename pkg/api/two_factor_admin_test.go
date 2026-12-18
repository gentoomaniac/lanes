package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/api"
)

// adminUserOf finds the person in the admin's user list.
func adminUserOf(t *testing.T, admin *client, userID string) obj {
	t.Helper()
	for _, row := range admin.expectList(http.StatusOK, "GET", "/api/admin/users", nil) {
		if row["id"] == userID {
			return row
		}
	}
	t.Fatalf("user %s is not in the list", userID)
	return nil
}

func TestAnAdminTurnsOffTwoStepOfALockedOutPerson(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	m := newMailEnv(t, withClock(clock), withLimits(limitsOf(func(l *api.Limits) { l.TwoFactorWrongPerAccount = 1 })))
	ada := m.admin
	bob := m.register("bob")
	cleo := m.register("cleo")
	m.exec(`UPDATE users SET confirmed_email = email`)
	secret, _ := m.enableTwoFactor(t, bob.id)
	bot := strOf(t, bob.expect(http.StatusCreated, "POST", "/api/bots", obj{"name": "Triage"}), "id")

	if adminUserOf(t, ada, bob.id)["two_factor_enabled"] != true || adminUserOf(t, ada, cleo.id)["two_factor_enabled"] != false {
		t.Fatal("the user list does not say who has two-step on")
	}

	// The person is locked out by wrong codes, and has a login half done.
	locked := startSecondStep(m.env, "bob")
	sendCode(locked, "000000")
	if status, _ := sendCode(locked, totpAt(secret, clock.Now())); status != http.StatusTooManyRequests {
		t.Fatalf("the code after the limit: %d, want 429", status)
	}

	// Not everybody, and not every target.
	bob.expectStatus(http.StatusForbidden, "DELETE", "/api/admin/users/"+ada.id+"/two-factor", nil)
	ada.expectStatus(http.StatusConflict, "DELETE", "/api/admin/users/"+ada.id+"/two-factor", nil)
	ada.expectStatus(http.StatusConflict, "DELETE", "/api/admin/users/"+cleo.id+"/two-factor", nil)
	ada.expectStatus(http.StatusNotFound, "DELETE", "/api/admin/users/"+bot+"/two-factor", nil)
	ada.expectStatus(http.StatusNotFound, "DELETE", "/api/admin/users/00000000-0000-0000-0000-000000000000/two-factor", nil)
	m.endSudo()
	if got := ada.expect(http.StatusForbidden, "DELETE", "/api/admin/users/"+bob.id+"/two-factor", nil); got["code"] != "password_required" {
		t.Fatalf("without sudo: %v", got)
	}
	ada.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": ada.password})

	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/admin/users/"+bob.id+"/two-factor", nil)

	// Nothing of the second step is left, the session stays and the counters start over.
	for _, table := range []string{"user_two_factor", "two_factor_recovery_codes", "login_challenges"} {
		if n := m.count(`SELECT count(*) FROM `+table+` WHERE user_id = $1`, bob.id); n != 0 {
			t.Errorf("%d rows left in %s", n, table)
		}
	}
	bob.expectStatus(http.StatusOK, "GET", "/api/me", nil)
	m.login("bob")
	if adminUserOf(t, ada, bob.id)["two_factor_enabled"] != false {
		t.Error("the user list still says two-step is on")
	}
	secret, _ = m.enableTwoFactor(t, bob.id)
	browser := startSecondStep(m.env, "bob")
	if status, _ := sendCode(browser, totpAt(secret, clock.Now())); status != http.StatusOK {
		t.Errorf("the wrong codes before the reset still count: %d", status)
	}

	if m.count(`SELECT count(*) FROM audit_log WHERE kind = 'user.two_factor_reset' AND actor_id = $1 AND target_id = $2`, ada.id, bob.id) != 1 {
		t.Error("no audit row of the reset")
	}
	var found bool
	for _, message := range m.smtp.WaitForMessages(t, 1) {
		found = found || (message.To == "bob@example.com" && strings.Contains(message.Data, "An administrator turned off two-step verification"))
	}
	if !found {
		t.Error("the person was not mailed")
	}
}

func TestAGroupAdminCannotTurnOffTwoStepOfAnotherPerson(t *testing.T) {
	t.Parallel()
	e := newGroupsEnv(t)
	e.allowGroupAdmins(t)
	ops, _ := e.browserSignedInWith(t, "ops", []string{"ops"})
	bob := e.register("bob")
	e.enableTwoFactor(t, bob.id)

	expectLocalAdminOnly(t, ops, "DELETE", "/api/admin/users/"+bob.id+"/two-factor", nil)
	if e.count(`SELECT count(*) FROM user_two_factor WHERE user_id = $1`, bob.id) != 1 {
		t.Error("a group-given admin reset the second step")
	}
}

func TestWhatGivesAnotherLocalAdminLoginNeedsAFreshFactor(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	e := newOIDCEnv(t, withClock(clock))
	ada := e.register("admin")
	bob := e.register("bob")
	secret, _ := enrol(t, ada, clock)

	code := func() string { nextTOTPStep(clock); return totpAt(secret, clock.Now()) }
	type change struct {
		method, path string
		body         obj
	}
	// Each of these fails without a code or with a wrong one and works with the right one.
	for name, c := range map[string]change{
		"making an admin":        {"PATCH", "/api/admin/users/" + bob.id, obj{"is_admin": true}},
		"sign-in and mail setup": {"PATCH", "/api/admin/settings", obj{"smtp_host": "mail.example.com", "smtp_from_address": "lanes@example.com"}},
		"the group mappings":     {"PUT", "/api/admin/oidc/group-mappings", obj{"mappings": []obj{}}},
	} {
		if got := ada.expect(http.StatusForbidden, c.method, c.path, c.body); got["code"] != "code_required" {
			t.Errorf("%s without a code: %v", name, got)
		}
		wrong := obj{"code": "000000"}
		for key, value := range c.body {
			wrong[key] = value
		}
		if got := ada.expect(http.StatusUnauthorized, c.method, c.path, wrong); got["code"] != "wrong_code" {
			t.Errorf("%s with a wrong code: %v", name, got)
		}
		right := obj{"code": code()}
		for key, value := range c.body {
			right[key] = value
		}
		ada.expectStatus(http.StatusOK, c.method, c.path, right)
	}
	if bobIsAdmin := adminUserOf(t, ada, bob.id)["is_admin"]; bobIsAdmin != true {
		t.Fatal("the right code did not make an admin")
	}

	// The password of a local admin, and bringing an admin back, are the same kind of change.
	ada.expectStatus(http.StatusForbidden, "PATCH", "/api/admin/users/"+bob.id, obj{"password": "a-new-password-1"})
	ada.expectStatus(http.StatusOK, "PATCH", "/api/admin/users/"+bob.id, obj{"password": "a-new-password-1", "code": code()})
	ada.expectStatus(http.StatusOK, "PATCH", "/api/admin/users/"+bob.id, obj{"deactivated": true})
	ada.expectStatus(http.StatusForbidden, "PATCH", "/api/admin/users/"+bob.id, obj{"deactivated": false})
	ada.expectStatus(http.StatusOK, "PATCH", "/api/admin/users/"+bob.id, obj{"deactivated": false, "code": code()})

	// Everything else of the admin's work asks for nothing more.
	ada.expectStatus(http.StatusOK, "PATCH", "/api/admin/users/"+bob.id, obj{"storage_limit_mb": 5})
	ada.expectStatus(http.StatusOK, "PATCH", "/api/admin/settings", obj{"max_upload_mb": 3})
}

func TestAnAdminSessionFromBeforeTheEnrolmentCannotMakeAnotherAdmin(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	e := newEnv(t, withClock(clock))
	ada := e.register("ada")
	bob := e.register("bob")
	secret, _ := e.enableTwoFactor(t, ada.id) // the session of register is from before it

	got := ada.expect(http.StatusForbidden, "PATCH", "/api/admin/users/"+bob.id, obj{"is_admin": true, "code": totpAt(secret, clock.Now())})
	if got["code"] != "two_factor_required" {
		t.Fatalf("a stolen older session with a right code: %v", got)
	}
	if adminUserOf(t, ada, bob.id)["is_admin"] != false {
		t.Fatal("an admin was made")
	}
}

func TestResubmittingTheStoredGroupMappingsNeedsACodeToo(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	e := newOIDCEnv(t, withClock(clock))
	ada := e.register("admin")
	team := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "One"}))
	mappings := []obj{{"group": "staff", "team_id": team, "role": "member"}}
	ada.expectStatus(http.StatusOK, "PUT", "/api/admin/oidc/group-mappings", obj{"mappings": mappings})
	secret, _ := enrol(t, ada, clock)

	// The list is the stored one, so nothing changes, and the check still comes first.
	if got := ada.expect(http.StatusForbidden, "PUT", "/api/admin/oidc/group-mappings", obj{"mappings": mappings}); got["code"] != "code_required" {
		t.Fatalf("an unchanged list without a code: %v", got)
	}
	ada.expectStatus(http.StatusOK, "PUT", "/api/admin/oidc/group-mappings", obj{"mappings": mappings, "code": totpAt(secret, clock.Now())})
}
