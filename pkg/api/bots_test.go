package api_test

import (
	"net/http"
	"strings"
	"testing"
)

// newBot makes a bot for the client's user (or for the team) and returns its id and a token.
func newBot(t *testing.T, e *env, owner *client, name string, teamID string) (botID, token string) {
	t.Helper()
	body := obj{"name": name}
	if teamID != "" {
		body["team_id"] = teamID
	}
	botID = id(owner.expect(http.StatusCreated, "POST", "/api/bots", body))
	token = owner.expect(http.StatusCreated, "POST", "/api/bots/"+botID+"/tokens", obj{"name": "ci"})["token"].(string)
	return botID, token
}

func TestBotLifecycleAndTokens(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_ = e.register("root") // the first account is the instance admin
	ada := e.register("ada")

	created := ada.expect(http.StatusCreated, "POST", "/api/bots", obj{"name": "  Triage  "})
	botID := id(created)
	if created["name"] != "Triage" || created["owner_user_id"] != ada.id || created["owner_team_id"] != nil || created["disabled"] != false {
		t.Fatalf("created bot: %v", created)
	}
	token := ada.expect(http.StatusCreated, "POST", "/api/bots/"+botID+"/tokens", obj{"name": "ci", "scope": "write"})["token"].(string)

	// The token acts as the bot: a bot account, no admin, its own id.
	status, me := e.withToken(token, "GET", "/api/me", nil)
	if status != http.StatusOK || me["id"] != botID || me["is_bot"] != true || me["is_admin"] != false {
		t.Fatalf("GET /api/me with a bot token: %d %v", status, me)
	}

	// It is listed as a bot in the search used for adding members, and in the owner's list.
	found := ada.expectList(http.StatusOK, "GET", "/api/users?q=Triage", nil)
	if len(found) != 1 || found[0]["is_bot"] != true {
		t.Fatalf("user search: %v", found)
	}
	if list := ada.expectList(http.StatusOK, "GET", "/api/bots", nil); len(list) != 1 || id(list[0]) != botID {
		t.Fatalf("list of bots: %v", list)
	}
	tokens := ada.expectList(http.StatusOK, "GET", "/api/bots/"+botID+"/tokens", nil)
	if len(tokens) != 1 || tokens[0]["scope"] != "write" {
		t.Fatalf("tokens of the bot: %v", tokens)
	}

	renamed := ada.expect(http.StatusOK, "PATCH", "/api/bots/"+botID, obj{"name": "Sorter"})
	if renamed["name"] != "Sorter" {
		t.Fatalf("rename: %v", renamed)
	}
	ada.expectStatus(http.StatusBadRequest, "PATCH", "/api/bots/"+botID, obj{"name": " "})
	ada.expectStatus(http.StatusBadRequest, "POST", "/api/bots", obj{"name": strings.Repeat("x", 101)})

	// Revoking one token ends only that one; deleting the bot ends the rest.
	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/bots/"+botID+"/tokens/"+id(tokens[0]), nil)
	if status, _ := e.withToken(token, "GET", "/api/me", nil); status != http.StatusUnauthorized {
		t.Fatalf("revoked bot token: %d", status)
	}
	token = ada.expect(http.StatusCreated, "POST", "/api/bots/"+botID+"/tokens", obj{"name": "again"})["token"].(string)
	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/bots/"+botID, nil)
	if status, _ := e.withToken(token, "GET", "/api/me", nil); status != http.StatusUnauthorized {
		t.Fatalf("token of a deleted bot: %d", status)
	}
	if list := ada.expectList(http.StatusOK, "GET", "/api/bots", nil); len(list) != 0 {
		t.Fatalf("bots after the delete: %v", list)
	}
}

func TestBotCannotLogIn(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("root")
	ada := e.register("ada")
	botID, _ := newBot(t, e, ada, "Triage", "")

	var email, passwordHash string
	err := e.pool.QueryRow(t.Context(), `SELECT email, password_hash FROM users WHERE id = $1`, botID).Scan(&email, &passwordHash)
	if err != nil {
		t.Fatal(err)
	}
	// Whatever is typed, including the stored placeholder, the login says what it says for any
	// unknown address.
	for _, password := range []string{"", "!", passwordHash, "password-ada", "a-long-enough-password"} {
		e.newClient().expectStatus(http.StatusUnauthorized, "POST", "/api/auth/login", obj{"email": email, "password": password})
	}
	var sessions int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM sessions WHERE user_id = $1`, botID).Scan(&sessions); err != nil || sessions != 0 {
		t.Fatalf("sessions of the bot: %d %v", sessions, err)
	}
	// An admin cannot give it a password or make it an instance admin either (a reset link is
	// refused in TestBotsGetNoPasswordMail, which has mail on).
	admin.expectStatus(http.StatusBadRequest, "PATCH", "/api/admin/users/"+botID, obj{"password": "a-new-password"})
	admin.expectStatus(http.StatusBadRequest, "PATCH", "/api/admin/users/"+botID, obj{"is_admin": true})
}

func TestOnlyTheOwnerManagesAPersonalBot(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("root")
	ada, bob := e.register("ada"), e.register("bob")
	botID, _ := newBot(t, e, ada, "Triage", "")
	tokenID := id(ada.expectList(http.StatusOK, "GET", "/api/bots/"+botID+"/tokens", nil)[0])

	// Everybody else gets a 404, an instance admin included: admins disable bots in the user list.
	for name, c := range map[string]*client{"another user": bob, "instance admin": admin} {
		c.expectStatus(http.StatusNotFound, "PATCH", "/api/bots/"+botID, obj{"name": "mine"})
		c.expectStatus(http.StatusNotFound, "PATCH", "/api/bots/"+botID, obj{"disabled": true})
		c.expectStatus(http.StatusNotFound, "DELETE", "/api/bots/"+botID, nil)
		c.expectStatus(http.StatusNotFound, "GET", "/api/bots/"+botID+"/tokens", nil)
		c.expectStatus(http.StatusNotFound, "POST", "/api/bots/"+botID+"/tokens", obj{"name": "stolen"})
		c.expectStatus(http.StatusNotFound, "DELETE", "/api/bots/"+botID+"/tokens/"+tokenID, nil)
		if list := c.expectList(http.StatusOK, "GET", "/api/bots", nil); len(list) != 0 {
			t.Errorf("%s sees bots: %v", name, list)
		}
	}
	// The bot is untouched.
	if got := ada.expectList(http.StatusOK, "GET", "/api/bots/"+botID+"/tokens", nil); len(got) != 1 {
		t.Fatalf("tokens after the attempts: %v", got)
	}
	// Somebody else's team is not reachable through the team_id of the list either.
	team := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"}))
	bob.expectStatus(http.StatusNotFound, "GET", "/api/bots?team_id="+team, nil)
	bob.expectStatus(http.StatusNotFound, "POST", "/api/bots", obj{"name": "intruder", "team_id": team})
}

func TestBotTokensNeedAConfirmedPassword(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	botID := id(ada.expect(http.StatusCreated, "POST", "/api/bots", obj{"name": "Triage"}))
	e.endSudo()
	ada.expectStatus(http.StatusForbidden, "POST", "/api/bots/"+botID+"/tokens", obj{"name": "ci"})
	ada.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": ada.password})
	ada.expectStatus(http.StatusCreated, "POST", "/api/bots/"+botID+"/tokens", obj{"name": "ci"})
}

func TestBotManagementNeedsALoginSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	botID, botToken := newBot(t, e, ada, "Triage", "")
	personal := createToken(t, ada, "mine", nil)

	// A stolen personal token or the bot's own token cannot make bots, tokens or more power.
	for name, token := range map[string]string{"personal token": personal, "bot token": botToken} {
		for _, call := range []struct{ method, path string }{
			{"GET", "/api/bots"},
			{"POST", "/api/bots"},
			{"PATCH", "/api/bots/" + botID},
			{"DELETE", "/api/bots/" + botID},
			{"POST", "/api/bots/" + botID + "/tokens"},
			{"GET", "/api/bots/" + botID + "/tokens"},
			{"POST", "/api/me/tokens"},
		} {
			if status, _ := e.withToken(token, call.method, call.path, obj{"name": "x"}); status != http.StatusForbidden {
				t.Errorf("%s: %s %s: %d, want 403", name, call.method, call.path, status)
			}
		}
	}
}

func TestDisabledBotTokensStopAtOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("root")
	ada := e.register("ada")
	botID, token := newBot(t, e, ada, "Triage", "")
	if status, _ := e.withToken(token, "GET", "/api/me", nil); status != http.StatusOK {
		t.Fatalf("token before disabling: %d", status)
	}

	disabled := ada.expect(http.StatusOK, "PATCH", "/api/bots/"+botID, obj{"disabled": true})
	if disabled["disabled"] != true || disabled["disabled_by_admin"] != false {
		t.Fatalf("disabled bot: %v", disabled)
	}
	if status, _ := e.withToken(token, "GET", "/api/me", nil); status != http.StatusUnauthorized {
		t.Fatalf("token of a disabled bot: %d", status)
	}
	// A disabled bot gets no new token; enabling it does not bring the old one back.
	ada.expectStatus(http.StatusConflict, "POST", "/api/bots/"+botID+"/tokens", obj{"name": "late"})
	ada.expect(http.StatusOK, "PATCH", "/api/bots/"+botID, obj{"disabled": false})
	if status, _ := e.withToken(token, "GET", "/api/me", nil); status != http.StatusUnauthorized {
		t.Fatalf("old token after enabling: %d", status)
	}
	fresh := ada.expect(http.StatusCreated, "POST", "/api/bots/"+botID+"/tokens", obj{"name": "fresh"})["token"].(string)
	if status, _ := e.withToken(fresh, "GET", "/api/me", nil); status != http.StatusOK {
		t.Fatalf("new token: %d", status)
	}

	// An instance admin disables it from the user list; the owner cannot undo that.
	adminView := admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+botID, obj{"deactivated": true})
	if adminView["is_bot"] != true || adminView["deactivated"] != true || adminView["bot_owner"] != "ada" {
		t.Fatalf("admin view of the bot: %v", adminView)
	}
	if status, _ := e.withToken(fresh, "GET", "/api/me", nil); status != http.StatusUnauthorized {
		t.Fatalf("token of a bot disabled by an admin: %d", status)
	}
	ada.expectStatus(http.StatusForbidden, "PATCH", "/api/bots/"+botID, obj{"disabled": false})
	// Renaming still works, and does not unlock it.
	ada.expectStatus(http.StatusOK, "PATCH", "/api/bots/"+botID, obj{"name": "Renamed"})
	locked := ada.expectList(http.StatusOK, "GET", "/api/bots", nil)[0]
	if locked["disabled"] != true || locked["disabled_by_admin"] != true {
		t.Fatalf("bot after the rename: %v", locked)
	}
	admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+botID, obj{"deactivated": false})
	ada.expect(http.StatusOK, "PATCH", "/api/bots/"+botID, obj{"disabled": false})
}

func TestBotsOfADeactivatedOwnerAreDisabled(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("root")
	ada := e.register("ada")
	botID, token := newBot(t, e, ada, "Triage", "")

	admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+ada.id, obj{"deactivated": true})
	if status, _ := e.withToken(token, "GET", "/api/me", nil); status != http.StatusUnauthorized {
		t.Fatalf("bot token of a deactivated owner: %d", status)
	}
	// Bringing the owner back does not bring the bot back: the owner decides.
	admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+ada.id, obj{"deactivated": false})
	if status, _ := e.withToken(token, "GET", "/api/me", nil); status != http.StatusUnauthorized {
		t.Fatalf("old bot token after reactivation: %d", status)
	}
	back := e.login("ada")
	back.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": back.password})
	list := back.expectList(http.StatusOK, "GET", "/api/bots", nil)
	if len(list) != 1 || list[0]["disabled"] != true || list[0]["disabled_by_admin"] != false {
		t.Fatalf("bots after the reactivation: %v", list)
	}
	back.expect(http.StatusOK, "PATCH", "/api/bots/"+botID, obj{"disabled": false})
}

func TestTeamBotsAreManagedByTeamAdmins(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_ = e.register("root")
	ada, bob, carol, dave := e.register("ada"), e.register("bob"), e.register("carol"), e.register("dave")
	team := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": bob.id, "role": "admin"})
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": carol.id, "role": "member"})

	// Members and strangers cannot make, list or manage team bots.
	carol.expectStatus(http.StatusForbidden, "POST", "/api/bots", obj{"name": "x", "team_id": team})
	carol.expectStatus(http.StatusForbidden, "GET", "/api/bots?team_id="+team, nil)
	dave.expectStatus(http.StatusNotFound, "POST", "/api/bots", obj{"name": "x", "team_id": team})

	botID, token := newBot(t, e, bob, "Deploy", team) // an admin makes it
	made := ada.expectList(http.StatusOK, "GET", "/api/bots?team_id="+team, nil)
	if len(made) != 1 || id(made[0]) != botID || made[0]["owner_team_id"] != team || made[0]["owner_user_id"] != nil {
		t.Fatalf("team bots: %v", made)
	}
	// It is not in bob's personal list.
	if list := bob.expectList(http.StatusOK, "GET", "/api/bots", nil); len(list) != 0 {
		t.Fatalf("personal list of the creator: %v", list)
	}
	// A plain member is told off, a stranger does not learn that the bot exists.
	for c, want := range map[*client]int{carol: http.StatusForbidden, dave: http.StatusNotFound} {
		c.expectStatus(want, "PATCH", "/api/bots/"+botID, obj{"disabled": true})
		c.expectStatus(want, "DELETE", "/api/bots/"+botID, nil)
		c.expectStatus(want, "GET", "/api/bots/"+botID+"/tokens", nil)
		c.expectStatus(want, "POST", "/api/bots/"+botID+"/tokens", obj{"name": "x"})
	}
	// Another admin of the team manages it, and the bot outlives the person who made it.
	ada.expect(http.StatusOK, "PATCH", "/api/bots/"+botID, obj{"name": "Deploy 2"})
	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+team+"/members/"+bob.id, nil)
	if status, _ := e.withToken(token, "GET", "/api/me", nil); status != http.StatusOK {
		t.Fatalf("team bot token after its creator left: %d", status)
	}
	// The creator lost the right with the team membership.
	bob.expectStatus(http.StatusNotFound, "PATCH", "/api/bots/"+botID, obj{"disabled": true})
	bob.expectStatus(http.StatusNotFound, "GET", "/api/bots?team_id="+team, nil)

	// Demoting an admin takes the right away as well.
	ada.expect(http.StatusOK, "PATCH", "/api/teams/"+team+"/members/"+carol.id, obj{"role": "admin"})
	carol.expect(http.StatusOK, "PATCH", "/api/bots/"+botID, obj{"disabled": true})
	ada.expect(http.StatusOK, "PATCH", "/api/teams/"+team+"/members/"+carol.id, obj{"role": "member"})
	carol.expectStatus(http.StatusForbidden, "PATCH", "/api/bots/"+botID, obj{"disabled": false})

	// Deleting the team deletes its bots.
	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+team, nil)
	if status, _ := e.withToken(token, "GET", "/api/me", nil); status != http.StatusUnauthorized {
		t.Fatalf("team bot token after the team was deleted: %d", status)
	}
}

func TestBotAccessIsWhatPeopleGiveIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_ = e.register("root")
	ada, bob := e.register("ada"), e.register("bob")
	botID, token := newBot(t, e, bob, "Triage", "")
	board := id(ada.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Plans"}))
	list := id(ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/lists", obj{"title": "Todo"}))

	// Its owner's access does not carry over: without a membership the board does not exist.
	bob.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Bob's"})
	if status, _ := e.withToken(token, "GET", "/api/boards/"+board, nil); status != http.StatusNotFound {
		t.Fatalf("board without a membership: %d", status)
	}

	// Bob has no right to add anyone to Ada's board, so the bot stays out however he asks.
	bob.expectStatus(http.StatusNotFound, "POST", "/api/boards/"+board+"/members", obj{"user_id": botID, "role": "editor"})

	viewer := ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/members", obj{"user_id": botID, "role": "viewer"})
	if viewer["is_bot"] != true {
		t.Fatalf("board member: %v", viewer)
	}
	if status, _ := e.withToken(token, "GET", "/api/boards/"+board, nil); status != http.StatusOK {
		t.Fatalf("bot as a viewer reads: %d", status)
	}
	if status, _ := e.withToken(token, "POST", "/api/lists/"+list+"/cards", obj{"title": "No"}); status != http.StatusForbidden {
		t.Fatalf("bot as a viewer writes: %d", status)
	}
	ada.expect(http.StatusOK, "PATCH", "/api/boards/"+board+"/members/"+botID, obj{"role": "editor"})
	status, card := e.withToken(token, "POST", "/api/lists/"+list+"/cards", obj{"title": "From the bot"})
	if status != http.StatusCreated {
		t.Fatalf("bot as an editor writes: %d %v", status, card)
	}
	// An editor does not own the board: no visibility changes, no deletion, no members' removal of the owner.
	if status, _ := e.withToken(token, "PATCH", "/api/boards/"+board, obj{"visibility": "instance"}); status != http.StatusForbidden {
		t.Fatalf("bot changes the visibility: %d", status)
	}
	if status, _ := e.withToken(token, "DELETE", "/api/boards/"+board, nil); status != http.StatusForbidden {
		t.Fatalf("bot deletes the board: %d", status)
	}
	for _, m := range ada.expect(http.StatusOK, "GET", "/api/boards/"+board, nil)["members"].([]any) {
		if m := m.(map[string]any); m["user_id"] == botID && m["is_bot"] != true {
			t.Errorf("board member list does not mark the bot: %v", m)
		}
	}
	// Removing the membership removes the access at once.
	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+board+"/members/"+botID, nil)
	if status, _ := e.withToken(token, "GET", "/api/boards/"+board, nil); status != http.StatusNotFound {
		t.Fatalf("bot after the removal: %d", status)
	}
}

func TestBotsCannotBeInChargeOfAnything(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("root")
	ada := e.register("ada")
	botID, token := newBot(t, e, ada, "Triage", "")
	team := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"}))
	board := id(ada.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Plans"}))

	// In a team a bot is a plain member, never an admin or an owner, by any way of asking.
	ada.expectStatus(http.StatusBadRequest, "POST", "/api/teams/"+team+"/members", obj{"user_id": botID, "role": "admin"})
	ada.expectStatus(http.StatusBadRequest, "POST", "/api/teams/"+team+"/members", obj{"user_id": botID, "role": "owner"})
	team2 := ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": botID, "role": "member"})
	for _, m := range team2["members"].([]any) {
		if m.(map[string]any)["user_id"] == botID && m.(map[string]any)["is_bot"] != true {
			t.Errorf("team member list does not mark the bot: %v", m)
		}
	}
	ada.expectStatus(http.StatusBadRequest, "PATCH", "/api/teams/"+team+"/members/"+botID, obj{"role": "admin"})
	ada.expectStatus(http.StatusBadRequest, "PATCH", "/api/teams/"+team+"/members/"+botID, obj{"role": "owner"})

	// Nor owns it a board, by transfer or by creating one, or makes a team or imports boards.
	ada.expectStatus(http.StatusBadRequest, "POST", "/api/boards/"+board+"/transfer", obj{"user_id": botID})
	if status, _ := e.withToken(token, "POST", "/api/boards", obj{"title": "Mine now"}); status != http.StatusForbidden {
		t.Fatalf("bot creates a personal board: %d", status)
	}
	if status, _ := e.withToken(token, "POST", "/api/teams", obj{"name": "Bots"}); status != http.StatusForbidden {
		t.Fatalf("bot creates a team: %d", status)
	}
	// As a team member it may make a board of the team, which the team owns.
	if status, _ := e.withToken(token, "POST", "/api/boards", obj{"title": "Team board", "owner_team_id": team}); status != http.StatusCreated {
		t.Fatalf("bot creates a team board: %d", status)
	}
	// It stays a non-admin even when an instance admin asks.
	admin.expectStatus(http.StatusBadRequest, "PATCH", "/api/admin/users/"+botID, obj{"is_admin": true})
	if status, _ := e.withToken(token, "GET", "/api/admin/users", nil); status != http.StatusForbidden {
		t.Fatalf("bot token on an admin route: %d", status)
	}

	// The database refuses it as well, whatever code asks.
	_, err := e.pool.Exec(t.Context(), `UPDATE team_members SET role = 'admin' WHERE team_id = $1 AND user_id = $2`, team, botID)
	if err == nil {
		t.Error("the database lets a bot become a team admin")
	}
	_, err = e.pool.Exec(t.Context(), `UPDATE boards SET owner_team_id = NULL, owner_user_id = $2 WHERE id = $1`, board, botID)
	if err == nil {
		t.Error("the database lets a bot own a board")
	}
	_, err = e.pool.Exec(t.Context(), `UPDATE users SET is_admin = true WHERE id = $1`, botID)
	if err == nil {
		t.Error("the database lets a bot be an instance admin")
	}
}

func TestBotReadTokenOnlyReads(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	botID := id(ada.expect(http.StatusCreated, "POST", "/api/bots", obj{"name": "Watcher"}))
	board := id(ada.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Plans"}))
	list := id(ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/lists", obj{"title": "Todo"}))
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/members", obj{"user_id": botID, "role": "editor"})
	token := ada.expect(http.StatusCreated, "POST", "/api/bots/"+botID+"/tokens", obj{"name": "ro", "scope": "read"})["token"].(string)

	if status, _ := e.withToken(token, "GET", "/api/boards/"+board, nil); status != http.StatusOK {
		t.Fatalf("read token reads: %d", status)
	}
	if status, _ := e.withToken(token, "POST", "/api/lists/"+list+"/cards", obj{"title": "No"}); status != http.StatusForbidden {
		t.Fatalf("read token of an editor bot writes: %d", status)
	}
}

func TestBotLimitPerOwner(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	for i := range 20 {
		ada.expect(http.StatusCreated, "POST", "/api/bots", obj{"name": path("bot %d", i)})
	}
	ada.expectStatus(http.StatusConflict, "POST", "/api/bots", obj{"name": "one too many"})
}

func TestAdminUserListMarksBots(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("root")
	ada := e.register("ada")
	botID, _ := newBot(t, e, ada, "Triage", "")
	team := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"}))
	teamBotID, _ := newBot(t, e, ada, "Deploy", team)

	owners := map[string]any{}
	for _, u := range admin.expectList(http.StatusOK, "GET", "/api/admin/users", nil) {
		if u["is_bot"] == true {
			owners[id(u)] = u["bot_owner"]
		} else if u["bot_owner"] != "" {
			t.Errorf("a person with a bot owner: %v", u)
		}
	}
	if len(owners) != 2 || owners[botID] != "ada" || owners[teamBotID] != "Platform" {
		t.Fatalf("bots in the admin user list: %v", owners)
	}
}

func TestPersonalBotsLeaveATeamWithTheirOwner(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_ = e.register("root")
	ada, bob := e.register("ada"), e.register("bob")
	botID, token := newBot(t, e, bob, "Triage", "")
	otherBot, _ := newBot(t, e, ada, "Ada's", "")
	team := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": bob.id, "role": "member"})
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": botID, "role": "member"})
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": otherBot, "role": "member"})
	board := id(ada.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Team board", "owner_team_id": team}))
	if status, _ := e.withToken(token, "GET", "/api/boards/"+board, nil); status != http.StatusOK {
		t.Fatalf("team bot reads the team board: %d", status)
	}

	bob.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+team+"/members/"+bob.id, nil)

	if status, _ := e.withToken(token, "GET", "/api/boards/"+board, nil); status != http.StatusNotFound {
		t.Fatalf("bot of a person who left, on the team board: %d", status)
	}
	var members int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM team_members WHERE team_id = $1`, team).Scan(&members); err != nil || members != 2 {
		t.Fatalf("members left: %d %v (want Ada and her bot)", members, err)
	}
}
