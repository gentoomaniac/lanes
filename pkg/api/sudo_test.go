package api_test

import (
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"testing"
)

// checksPerHour mirrors passwordChecksPerUserPerHour.
const checksPerHour = 10

// sudoGatedActions are what a login session may only do right after confirming its password.
// Each one builds its own board or team owned by ada and returns the action: do(c, isAllowed) runs
// it as the client, expects success or 403, and undoes it when it worked.
var sudoGatedActions = map[string]func(e *env, ada *client) (do func(c *client, isAllowed bool)){
	"publish a board": func(e *env, ada *client) func(*client, bool) {
		path := "/api/boards/" + createBoard(ada, obj{"title": "Roadmap"})
		return func(c *client, isAllowed bool) {
			c.expect(statusOf(isAllowed, http.StatusOK), "PATCH", path, obj{"visibility": "world"})
			ada.expectStatus(http.StatusOK, "PATCH", path, obj{"visibility": "members"})
		}
	},
	"create an API token": func(e *env, ada *client) func(*client, bool) {
		return func(c *client, isAllowed bool) {
			c.expect(statusOf(isAllowed, http.StatusCreated), "POST", "/api/me/tokens", obj{"name": "agent"})
		}
	},
	"add a team admin": func(e *env, ada *client) func(*client, bool) {
		team := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"}))
		return func(c *client, isAllowed bool) {
			newcomer := e.register(fmt.Sprintf("newcomer%d", e.nextAccount()))
			c.expect(statusOf(isAllowed, http.StatusCreated), "POST", "/api/teams/"+team+"/members", obj{"user_id": newcomer.id, "role": "admin"})
		}
	},
	"make a team member admin": func(e *env, ada *client) func(*client, bool) {
		team := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"}))
		member := e.register(fmt.Sprintf("member%d", e.nextAccount()))
		ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": member.id, "role": "member"})
		return func(c *client, isAllowed bool) {
			c.expect(statusOf(isAllowed, http.StatusOK), "PATCH", "/api/teams/"+team+"/members/"+member.id, obj{"role": "admin"})
			ada.expectStatus(http.StatusOK, "PATCH", "/api/teams/"+team+"/members/"+member.id, obj{"role": "member"})
		}
	},
	"make somebody an instance admin": func(e *env, ada *client) func(*client, bool) {
		user := e.register(fmt.Sprintf("promoted%d", e.nextAccount()))
		return func(c *client, isAllowed bool) {
			c.expect(statusOf(isAllowed, http.StatusOK), "PATCH", "/api/admin/users/"+user.id, obj{"is_admin": true})
			ada.expectStatus(http.StatusOK, "PATCH", "/api/admin/users/"+user.id, obj{"is_admin": false})
		}
	},
	"set another user's password": func(e *env, ada *client) func(*client, bool) {
		user := e.register(fmt.Sprintf("reset%d", e.nextAccount()))
		return func(c *client, isAllowed bool) {
			c.expect(statusOf(isAllowed, http.StatusOK), "PATCH", "/api/admin/users/"+user.id, obj{"password": "temporary-pass"})
		}
	},
	"reactivate a user": func(e *env, ada *client) func(*client, bool) {
		user := e.register(fmt.Sprintf("away%d", e.nextAccount()))
		ada.expect(http.StatusOK, "PATCH", "/api/admin/users/"+user.id, obj{"deactivated": true})
		return func(c *client, isAllowed bool) {
			c.expect(statusOf(isAllowed, http.StatusOK), "PATCH", "/api/admin/users/"+user.id, obj{"deactivated": false})
			ada.expectStatus(http.StatusOK, "PATCH", "/api/admin/users/"+user.id, obj{"deactivated": true})
		}
	},
	"change the SMTP host": func(e *env, ada *client) func(*client, bool) {
		return func(c *client, isAllowed bool) {
			c.expectStatus(statusOf(isAllowed, http.StatusOK), "PATCH", "/api/admin/settings", obj{"smtp_host": "mail.example.com"})
		}
	},
	"change the public URL": func(e *env, ada *client) func(*client, bool) {
		return func(c *client, isAllowed bool) {
			c.expectStatus(statusOf(isAllowed, http.StatusOK), "PATCH", "/api/admin/settings", obj{"public_url": "https://lanes.example.com"})
		}
	},
	"change the registration mode": func(e *env, ada *client) func(*client, bool) {
		return func(c *client, isAllowed bool) {
			c.expectStatus(statusOf(isAllowed, http.StatusOK), "PATCH", "/api/admin/settings", obj{"registration_mode": "invite"})
		}
	},
	"transfer a board": func(e *env, ada *client) func(*client, bool) {
		board := createBoard(ada, obj{"title": "Roadmap"})
		receiver := e.register(fmt.Sprintf("receiver%d", e.nextAccount()))
		return func(c *client, isAllowed bool) {
			c.expect(statusOf(isAllowed, http.StatusOK), "POST", "/api/boards/"+board+"/transfer", obj{"user_id": receiver.id})
			if isAllowed {
				receiver.expect(http.StatusOK, "POST", "/api/boards/"+board+"/transfer", obj{"user_id": ada.id})
			}
		}
	},
}

// statusOf is the status of an action that is allowed or refused for lack of sudo mode.
func statusOf(isAllowed bool, success int) int {
	if isAllowed {
		return success
	}
	return http.StatusForbidden
}

func TestSudoGatedActionsNeedAFreshPasswordConfirmation(t *testing.T) {
	t.Parallel()
	for name, setup := range sudoGatedActions {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			ada := e.register("ada")
			do := setup(e, ada)
			session := e.login("ada") // a session that never confirmed its password

			do(session, false)
			if got := session.expect(http.StatusForbidden, "POST", "/api/me/tokens", obj{"name": "x"})["code"]; got != "password_required" {
				t.Fatalf("code %v", got)
			}
			session.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": session.password})
			do(session, true)
			e.endSudo()
			do(session, false)
		})
	}
}

func TestMilderChangesNeedNoSudo(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, bob := e.register("ada"), e.register("bob")
	session := e.login("ada")
	path := "/api/boards/" + createBoard(ada, obj{"title": "Roadmap"})
	team := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"}))

	session.expect(http.StatusOK, "PATCH", path, obj{"visibility": "instance"})
	session.expect(http.StatusOK, "PATCH", path, obj{"visibility": "members"})
	session.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": bob.id, "role": "member"})
}

func TestAPITokensNeedNoSudoToPublishButCannotEnterIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	path := "/api/boards/" + createBoard(ada, obj{"title": "Roadmap"})
	token := createToken(t, ada, "agent", nil)
	e.endSudo()

	if status, _ := e.withToken(token, "PATCH", path, obj{"visibility": "world"}); status != http.StatusOK {
		t.Errorf("a token publishes the board: %d", status)
	}
	if status, _ := e.withToken(token, "POST", "/api/me/tokens", obj{"name": "more"}); status != http.StatusForbidden {
		t.Errorf("a token mints a token: %d", status)
	}
	if status, _ := e.withToken(token, "POST", "/api/me/sudo", obj{"password": ada.password}); status != http.StatusForbidden {
		t.Errorf("a token enters sudo mode: %d", status)
	}
}

func TestAdminChangesNeedSudoOnlyToPublishOrTransfer(t *testing.T) {
	t.Parallel()
	f := newAdminBoardsFixture(t)
	admin := f.e.login("ada")

	admin.expect(http.StatusOK, "PATCH", f.boardPath, obj{"visibility": "instance"})
	admin.expect(http.StatusOK, "PATCH", f.boardPath, obj{"visibility": "members"})
	admin.expect(http.StatusOK, "PATCH", f.boardPath, obj{"archived": true})
	admin.expect(http.StatusForbidden, "PATCH", f.boardPath, obj{"visibility": "world"})
	admin.expect(http.StatusForbidden, "PATCH", f.boardPath, obj{"owner_user_id": f.eve.id})

	admin.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": admin.password})
	admin.expect(http.StatusOK, "PATCH", f.boardPath, obj{"visibility": "world"})
	admin.expect(http.StatusOK, "PATCH", f.boardPath, obj{"owner_user_id": f.eve.id})
}

func TestPasswordChangeEndsTheSudoWindow(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	ada.expect(http.StatusOK, "PATCH", "/api/me", obj{"password": "a-new-password", "current_password": ada.password})
	ada.expect(http.StatusForbidden, "POST", "/api/me/tokens", obj{"name": "agent"})
}

func TestWrongPasswordsCountPerAccountAcrossRoutes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada") // its sudo confirmation was the first check
	for range 5 {
		ada.expect(http.StatusForbidden, "POST", "/api/me/sudo", obj{"password": "guess"})
	}
	for range checksPerHour - 6 {
		ada.expect(http.StatusForbidden, "PATCH", "/api/me", obj{"password": "another-password", "current_password": "guess"})
	}
	ada.expect(http.StatusTooManyRequests, "POST", "/api/me/sudo", obj{"password": ada.password})
	ada.expect(http.StatusTooManyRequests, "PATCH", "/api/me", obj{"password": "another-password", "current_password": ada.password})
	e.register("bob") // another account has its own allowance
}

func TestAnEmptyPasswordIsNotACheck(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	for range 2 * checksPerHour {
		ada.expect(http.StatusBadRequest, "POST", "/api/me/sudo", obj{"password": ""})
	}
	ada.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": ada.password})
}

func TestOtherAdminSettingsNeedNoSudo(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.register("ada")
	session := e.login("ada")
	session.expectStatus(http.StatusOK, "PATCH", "/api/admin/settings", obj{"max_upload_mb": 5})
}

// sessionSecret is the value of the session cookie the client holds.
func sessionSecret(t *testing.T, e *env, c *client) string {
	t.Helper()
	base, _ := url.Parse(e.url)
	for _, cookie := range c.http.Jar.Cookies(base) {
		if cookie.Name == "lanes_session" {
			return cookie.Value
		}
	}
	t.Fatal("no session cookie")
	return ""
}

// withSecret is a new browser that holds the given session secret.
func (e *env) withSecret(secret string) *client {
	c := e.newClient()
	base, _ := url.Parse(e.url)
	c.http.Jar.SetCookies(base, []*http.Cookie{{Name: "lanes_session", Value: secret, Path: "/"}})
	return c
}

func TestEnteringSudoReplacesTheSessionSecretAndKeepsTheOldOneForAGrace(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.register("ada")
	session := e.login("ada")
	oldSecret := sessionSecret(t, e, session)

	session.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": session.password})

	if sessionSecret(t, e, session) == oldSecret {
		t.Fatal("the session secret did not change")
	}
	session.expect(http.StatusOK, "GET", "/api/me", nil)
	session.expect(http.StatusCreated, "POST", "/api/me/tokens", obj{"name": "agent"})

	// A request that left with the old secret still works, but never as sudo mode.
	late := e.withSecret(oldSecret)
	late.expect(http.StatusOK, "GET", "/api/me", nil)
	if got := late.expect(http.StatusForbidden, "POST", "/api/me/tokens", obj{"name": "agent"})["code"]; got != "password_required" {
		t.Errorf("the old secret mints a token: code %v", got)
	}
	late.expect(http.StatusUnauthorized, "POST", "/api/me/sudo", obj{"password": session.password})

	// Past the grace the old secret is dead.
	if _, err := e.pool.Exec(t.Context(), `UPDATE sessions SET prev_valid_until = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	late.expect(http.StatusUnauthorized, "GET", "/api/me", nil)
	session.expect(http.StatusOK, "GET", "/api/me", nil)
}

func TestLoggingOutWithEitherSecretEndsTheSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.register("ada")
	session := e.login("ada")
	oldSecret := sessionSecret(t, e, session)
	session.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": session.password})

	e.withSecret(oldSecret).expectStatus(http.StatusNoContent, "POST", "/api/auth/logout", nil)
	session.expect(http.StatusUnauthorized, "GET", "/api/me", nil)
}

func TestALogoutRacingSudoLeavesNoLiveSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.register("ada")
	for range 8 {
		session := e.login("ada")
		leaving := e.withSecret(sessionSecret(t, e, session))
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			session.do("POST", "/api/me/sudo", obj{"password": session.password}, nil)
		}()
		go func() {
			defer wg.Done()
			leaving.do("POST", "/api/auth/logout", nil, nil)
		}()
		wg.Wait()
		// Whichever came first, the session is gone: the secret the sudo response may have set is dead.
		session.expect(http.StatusUnauthorized, "GET", "/api/me", nil)
	}
}

func TestSudoRacingAPasswordChangeNeverLeavesAWindowTheOldPasswordOpened(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for i := range 5 {
		name := fmt.Sprintf("racer%d", i)
		c := e.register(name)
		var sudoStatus, changeStatus int
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			sudoStatus = c.do("POST", "/api/me/sudo", obj{"password": c.password}, nil)
		}()
		go func() {
			defer wg.Done()
			changeStatus = c.do("PATCH", "/api/me", obj{"password": "a-new-password", "current_password": c.password}, nil)
		}()
		wg.Wait()
		// The password may only change after the window opened (which then ends with the change)
		// or before it, when the old password is refused: never leave a window the old password opened.
		if sudoStatus == http.StatusOK && changeStatus == http.StatusOK {
			c.expect(http.StatusForbidden, "POST", "/api/me/tokens", obj{"name": "agent"})
		}
	}
}

func TestTeamGrantsAndAdminUserChangesDoNotDeadlock(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	member := e.register("member")
	team := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": member.id, "role": "member"})
	other := e.login("ada")
	other.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": other.password})

	var wg sync.WaitGroup
	statuses := make(chan int, 80)
	for _, role := range []string{"admin", "member"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				statuses <- ada.do("PATCH", "/api/teams/"+team+"/members/"+member.id, obj{"role": role}, nil)
			}
		}()
	}
	for _, isAdmin := range []bool{true, false} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				statuses <- other.do("PATCH", "/api/admin/users/"+member.id, obj{"is_admin": isAdmin}, nil)
			}
		}()
	}
	wg.Wait()
	close(statuses)
	for status := range statuses {
		if status != http.StatusOK {
			t.Fatalf("a concurrent change failed with %d", status)
		}
	}
}
