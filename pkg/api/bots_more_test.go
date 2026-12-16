package api_test

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestBotsGetNoPasswordMail(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	ada := m.admin
	botID, _ := newBot(t, m.env, ada, "Triage", "")
	var email string
	if err := m.pool.QueryRow(t.Context(), `SELECT email FROM users WHERE id = $1`, botID).Scan(&email); err != nil {
		t.Fatal(err)
	}

	m.admin.expectStatus(http.StatusNotFound, "POST", "/api/admin/users/"+botID+"/reset-link", nil)
	m.forgot(email)
	time.Sleep(200 * time.Millisecond) // the mail, if any, is sent in the background
	if messages := m.smtp.Messages(); len(messages) != 0 {
		t.Fatalf("mail for a bot: %+v", messages)
	}
}

// chatChannelOfTeam finds the chat channel of the team in the client's list.
func chatChannelOfTeam(t *testing.T, c *client, teamID string) string {
	t.Helper()
	for _, channel := range c.expectList(http.StatusOK, "GET", "/api/chat/channels", nil) {
		if channel["team_id"] == teamID {
			return id(channel)
		}
	}
	t.Fatal("no channel for the team")
	return ""
}

func TestDeletedBotKeepsWhatItWrote(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("root")
	ada := e.register("ada")
	botID, token := newBot(t, e, ada, "Triage", "")
	team := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": botID, "role": "member"})
	board := id(ada.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Team board", "owner_team_id": team}))
	list := id(ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/lists", obj{"title": "Todo"}))
	card := id(ada.expect(http.StatusCreated, "POST", "/api/lists/"+list+"/cards", obj{"title": "Card"}))
	ada.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/members/"+botID, nil)

	channel := chatChannelOfTeam(t, ada, team)
	status, message := e.withToken(token, "POST", "/api/chat/channels/"+channel+"/messages", obj{"body": "from the bot"})
	if status != http.StatusCreated {
		t.Fatalf("bot posts: %d %v", status, message)
	}
	ada.expect(http.StatusCreated, "POST", "/api/chat/channels/"+channel+"/messages", obj{"body": "a reply", "parent_id": id(message)})
	if status, _ := e.withToken(token, "POST", "/api/cards/"+card+"/comments", obj{"body": "bot comment"}); status != http.StatusCreated {
		t.Fatalf("bot comments: %d", status)
	}

	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/bots/"+botID, nil)

	if status, _ := e.withToken(token, "GET", "/api/me", nil); status != http.StatusUnauthorized {
		t.Fatalf("token of the deleted bot: %d", status)
	}
	// What people and the bot wrote is still there, replies included.
	var replies, comments int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM chat_messages WHERE parent_id = $1 AND deleted_at IS NULL`, id(message)).Scan(&replies); err != nil || replies != 1 {
		t.Fatalf("replies under the bot's message: %d %v", replies, err)
	}
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM comments WHERE card_id = $1`, card).Scan(&comments); err != nil || comments != 1 {
		t.Fatalf("comments on the card: %d %v", comments, err)
	}
	// It is gone from every list and cannot be brought back.
	if list := ada.expectList(http.StatusOK, "GET", "/api/bots", nil); len(list) != 0 {
		t.Fatalf("bots after the delete: %v", list)
	}
	for _, m := range ada.expect(http.StatusOK, "GET", "/api/teams/"+team, nil)["members"].([]any) {
		if m.(map[string]any)["user_id"] == botID {
			t.Errorf("deleted bot still in the team: %v", m)
		}
	}
	if found := ada.expectList(http.StatusOK, "GET", "/api/users?q=Triage", nil); len(found) != 0 {
		t.Fatalf("search finds the deleted bot: %v", found)
	}
	for _, u := range admin.expectList(http.StatusOK, "GET", "/api/admin/users", nil) {
		if id(u) == botID {
			t.Errorf("admin list shows the deleted bot: %v", u)
		}
	}
	admin.expectStatus(http.StatusNotFound, "PATCH", "/api/admin/users/"+botID, obj{"deactivated": false})
	ada.expectStatus(http.StatusNotFound, "PATCH", "/api/bots/"+botID, obj{"disabled": false})
	// Its slot is free again.
	ada.expectStatus(http.StatusCreated, "POST", "/api/bots", obj{"name": "Triage"})
}

func TestDeletingATeamKeepsWhatItsBotsWrote(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	team := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"}))
	botID, token := newBot(t, e, ada, "Deploy", team)
	board := id(ada.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Elsewhere"}))
	list := id(ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/lists", obj{"title": "Todo"}))
	card := id(ada.expect(http.StatusCreated, "POST", "/api/lists/"+list+"/cards", obj{"title": "Card"}))
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/members", obj{"user_id": botID, "role": "editor"})
	if status, _ := e.withToken(token, "POST", "/api/cards/"+card+"/comments", obj{"body": "deployed"}); status != http.StatusCreated {
		t.Fatalf("bot comments: %d", status)
	}

	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+team, nil)

	if status, _ := e.withToken(token, "GET", "/api/me", nil); status != http.StatusUnauthorized {
		t.Fatalf("team bot token after the team was deleted: %d", status)
	}
	var comments, members int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM comments WHERE card_id = $1`, card).Scan(&comments); err != nil || comments != 1 {
		t.Fatalf("comments of the team bot on another board: %d %v", comments, err)
	}
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM board_members WHERE user_id = $1`, botID).Scan(&members); err != nil || members != 0 {
		t.Fatalf("board memberships of the deleted team bot: %d %v", members, err)
	}
}

func TestBotsCannotUseTheTrelloImport(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	_, token := newBot(t, e, ada, "Importer", "")
	for _, call := range []struct{ method, path string }{
		{"POST", "/api/import/trello"},
		{"POST", "/api/import/trello/preview"},
		{"POST", "/api/import/trello/members"},
		{"GET", "/api/import/trello/boards"},
		{"GET", "/api/import/trello/account"},
		{"POST", "/api/import/trello/connect-state"},
		{"PUT", "/api/import/trello/connection"},
		{"DELETE", "/api/import/trello/connection"},
		{"POST", "/api/import/trello/imports"},
		{"GET", "/api/import/trello/imports/latest"},
	} {
		if status, _ := e.withToken(token, call.method, call.path, nil); status != http.StatusForbidden {
			t.Errorf("%s %s with a bot token: %d, want 403", call.method, call.path, status)
		}
	}
}

func TestBotsWithOneNameAreToldApartByTheirOwner(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, bob, carol := e.register("ada"), e.register("bob"), e.register("carol")
	adaBot, _ := newBot(t, e, ada, "Deploy", "")
	team := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"}))
	teamBot, _ := newBot(t, e, ada, "Deploy", team)
	bobBot, _ := newBot(t, e, bob, "Deploy", "")

	type owner struct{ kind, label any }
	search := func(c *client) map[string]owner {
		owners := map[string]owner{}
		for _, u := range c.expectList(http.StatusOK, "GET", "/api/users?q=Deploy", nil) {
			owners[id(u)] = owner{u["bot_owner_kind"], u["bot_owner"]}
		}
		return owners
	}
	// The owner sees which bots are hers, and whose the others are, with the email of a person.
	got := search(ada)
	if len(got) != 3 || got[adaBot] != (owner{"you", "ada <ada@example.com>"}) || got[teamBot] != (owner{"your_team", "Platform"}) ||
		got[bobBot] != (owner{"person", "bob <bob@example.com>"}) {
		t.Fatalf("owners as Ada sees them: %v", got)
	}
	// A team's name is for its members: a stranger only learns that a team owns it.
	got = search(carol)
	if got[teamBot] != (owner{"team", "a team"}) || got[adaBot] != (owner{"person", "ada <ada@example.com>"}) {
		t.Fatalf("owners as Carol sees them: %v", got)
	}

	ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": bobBot, "role": "member"})
	for _, m := range ada.expect(http.StatusOK, "GET", "/api/teams/"+team, nil)["members"].([]any) {
		if m := m.(map[string]any); m["user_id"] == bobBot && (m["bot_owner"] != "bob <bob@example.com>" || m["bot_owner_kind"] != "person") {
			t.Errorf("team member without its owner: %v", m)
		}
	}
	board := id(ada.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Plans"}))
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/members", obj{"user_id": teamBot, "role": "viewer"})
	ada.expect(http.StatusOK, "PATCH", "/api/boards/"+board, obj{"visibility": "world"})
	ownerOnBoard := func(c *client) (string, string) {
		for _, m := range c.expect(http.StatusOK, "GET", "/api/boards/"+board, nil)["members"].([]any) {
			if m := m.(map[string]any); m["user_id"] == teamBot {
				kind, _ := m["bot_owner_kind"].(string)
				label, _ := m["bot_owner"].(string)
				return kind, label
			}
		}
		t.Fatal("bot not on the board")
		return "", ""
	}
	if kind, label := ownerOnBoard(ada); kind != "your_team" || label != "Platform" {
		t.Errorf("board member as a team member: %q %q", kind, label)
	}
	if kind, label := ownerOnBoard(carol); kind != "team" || label != "a team" {
		t.Errorf("board member as a stranger: %q %q", kind, label)
	}
	// Somebody who is not logged in learns nothing about owners.
	if kind, label := ownerOnBoard(e.newClient()); kind != "" || label != "" {
		t.Errorf("board member as a visitor: %q %q", kind, label)
	}
}

func TestBotIdentityCannotBeChanged(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	botID, _ := newBot(t, e, ada, "Triage", "")
	for name, query := range map[string]string{
		"person to bot": `UPDATE users SET is_bot = true, bot_owner_user_id = $2 WHERE id = $1`,
		"bot to person": `UPDATE users SET is_bot = false, bot_owner_user_id = NULL WHERE id = $2 AND $1 <> ''`,
	} {
		target := ada.id
		if name == "bot to person" {
			target = botID
		}
		if _, err := e.pool.Exec(t.Context(), query, ada.id, target); err == nil {
			t.Errorf("%s: the database allowed it", name)
		}
	}
}

func TestBotOfADeactivatedOwnerStaysDisabledForAdminsToo(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("root")
	ada := e.register("ada")
	botID, _ := newBot(t, e, ada, "Triage", "")
	admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+ada.id, obj{"deactivated": true})
	admin.expectStatus(http.StatusConflict, "PATCH", "/api/admin/users/"+botID, obj{"deactivated": false})
	admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+ada.id, obj{"deactivated": false})
	admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+botID, obj{"deactivated": false})
}

// A request authenticated before its credential ended must not change anything once the body is
// in: the transaction checks the account and the token again. The test holds the body back,
// ends the credential, and then lets the body complete.
func TestEndedCredentialsStopRequestsThatAreStillSending(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("root")
	ada := e.register("ada")
	botID := id(ada.expect(http.StatusCreated, "POST", "/api/bots", obj{"name": "Writer"}))
	board := id(ada.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Plans"}))
	list := id(ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/lists", obj{"title": "Todo"}))
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/members", obj{"user_id": botID, "role": "editor"})

	tests := []struct {
		name string
		// credential makes the token to test; end ends it.
		credential func() (token, tokenID string)
		end        func(tokenID string)
	}{
		{"disabled bot", func() (string, string) {
			created := ada.expect(http.StatusCreated, "POST", "/api/bots/"+botID+"/tokens", obj{"name": "a"})
			return created["token"].(string), id(created)
		}, func(string) { ada.expect(http.StatusOK, "PATCH", "/api/bots/"+botID, obj{"disabled": true}) }},
		{"revoked token", func() (string, string) {
			created := ada.expect(http.StatusCreated, "POST", "/api/me/tokens", obj{"name": "b"})
			return created["token"].(string), id(created)
		}, func(tokenID string) { ada.expectStatus(http.StatusNoContent, "DELETE", "/api/me/tokens/"+tokenID, nil) }},
		{"deactivated person", func() (string, string) {
			created := ada.expect(http.StatusCreated, "POST", "/api/me/tokens", obj{"name": "c"})
			return created["token"].(string), id(created)
		}, func(string) {
			admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+ada.id, obj{"deactivated": true})
		}},
	}
	for _, tc := range tests {
		token, tokenID := tc.credential()
		bodyReader, body := io.Pipe()
		req, err := http.NewRequest("POST", e.url+"/api/lists/"+list+"/cards", bodyReader)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		status := make(chan int, 1)
		go func() {
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				status <- 0
				return
			}
			resp.Body.Close()
			status <- resp.StatusCode
		}()
		// The server has authenticated the request once it records the use of the token.
		deadline := time.Now().Add(5 * time.Second)
		for {
			var used bool
			err := e.pool.QueryRow(t.Context(), `SELECT last_used_at IS NOT NULL FROM api_tokens WHERE id = $1`, tokenID).Scan(&used)
			if err == nil && used {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: the server never saw the request", tc.name)
			}
			time.Sleep(10 * time.Millisecond)
		}
		tc.end(tokenID)
		if _, err := io.Copy(body, strings.NewReader(`{"title": "too late"}`)); err != nil {
			t.Fatal(err)
		}
		body.Close()
		if got := <-status; got != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401", tc.name, got)
		}
		var cards int
		if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM cards WHERE list_id = $1`, list).Scan(&cards); err != nil || cards != 0 {
			t.Fatalf("%s: cards created after the credential ended: %d %v", tc.name, cards, err)
		}
	}
}

func TestDeletedBotsCannotBeAddedAgain(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	botID, _ := newBot(t, e, ada, "Triage", "")
	var email string
	if err := e.pool.QueryRow(t.Context(), `SELECT email FROM users WHERE id = $1`, botID).Scan(&email); err != nil {
		t.Fatal(err)
	}
	team := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"}))
	board := id(ada.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Plans", "visibility": "instance"}))
	list := id(ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/lists", obj{"title": "Todo"}))
	card := id(ada.expect(http.StatusCreated, "POST", "/api/lists/"+list+"/cards", obj{"title": "Card"}))
	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/bots/"+botID, nil)

	for _, who := range []obj{{"user_id": botID}, {"email": email}} {
		who["role"] = "member"
		ada.expectStatus(http.StatusBadRequest, "POST", "/api/teams/"+team+"/members", who)
		who["role"] = "viewer"
		ada.expectStatus(http.StatusBadRequest, "POST", "/api/boards/"+board+"/members", who)
	}
	// Not even as a reader of an instance board, which is open to every account.
	ada.expectStatus(http.StatusBadRequest, "PUT", "/api/cards/"+card+"/members/"+botID, nil)
	var places int
	err := e.pool.QueryRow(t.Context(),
		`SELECT (SELECT count(*) FROM team_members WHERE user_id = $1) + (SELECT count(*) FROM board_members WHERE user_id = $1)
		        + (SELECT count(*) FROM card_members WHERE user_id = $1)`, botID).Scan(&places)
	if err != nil || places != 0 {
		t.Fatalf("places of the deleted bot: %d %v", places, err)
	}
}

// Two requests that change the same row at the same time take turns. A deadlock is retried and
// stays invisible in the answers, but Postgres only finds it after deadlock_timeout (1 s), so a
// pair that takes that long has deadlocked.
func TestConcurrentChangesOfOneRowDoNotDeadlock(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	botID, _ := newBot(t, e, ada, "Triage", "")

	tests := map[string]func(name string) int{
		"rename the same bot": func(name string) int {
			return ada.do("PATCH", "/api/bots/"+botID, obj{"name": name}, nil)
		},
		"change the own profile": func(name string) int {
			return ada.do("PATCH", "/api/me", obj{"name": name}, nil)
		},
	}
	for test, request := range tests {
		results := make(chan int, 8)
		start := make(chan struct{})
		for worker := range 2 {
			go func() {
				<-start
				for i := range 4 {
					results <- request(path("%s %d.%d", test, worker, i))
				}
			}()
		}
		began := time.Now()
		close(start)
		for range 8 {
			if status := <-results; status != http.StatusOK {
				t.Errorf("%s: status %d", test, status)
			}
		}
		if took := time.Since(began); took > 800*time.Millisecond {
			t.Errorf("%s: took %v, a deadlock waits for a second", test, took)
		}
	}
}

// The credential ends while the write is already waiting for its locks: the disabling transaction
// has the bot's row but has not committed, the request has been authenticated and waits for the
// same row in its own transaction. When the disabling commits, the request must fail.
func TestCredentialThatEndsWhileTheWriteWaitsStopsIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	botID, token := newBot(t, e, ada, "Writer", "")
	board := id(ada.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Plans"}))
	list := id(ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/lists", obj{"title": "Todo"}))
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/members", obj{"user_id": botID, "role": "editor"})
	// The first request of the bot writes last_active_at and last_used_at; later ones within the
	// minute do not touch the row before the transaction.
	if status, _ := e.withToken(token, "GET", "/api/me", nil); status != http.StatusOK {
		t.Fatalf("first request: %d", status)
	}

	disabling, err := e.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer disabling.Rollback(t.Context()) //nolint:errcheck // no-op after commit
	if _, err := disabling.Exec(t.Context(), `UPDATE users SET deactivated = true WHERE id = $1`, botID); err != nil {
		t.Fatal(err)
	}
	status := make(chan int, 1)
	go func() {
		got, _ := e.withToken(token, "POST", "/api/lists/"+list+"/cards", obj{"title": "too late"})
		status <- got
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var waiting int
		err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND datname = current_database()`).Scan(&waiting)
		if err == nil && waiting > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the request never waited for the row")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := disabling.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := <-status; got != http.StatusUnauthorized {
		t.Errorf("write of a bot disabled while it waited: %d, want 401", got)
	}
	var cards int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM cards WHERE list_id = $1`, list).Scan(&cards); err != nil || cards != 0 {
		t.Fatalf("cards: %d %v", cards, err)
	}
}
