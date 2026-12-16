package api_test

import (
	"net/http"
	"testing"
)

// botOf returns the "bot" object of a summary, nil when it is null.
func botOf(t *testing.T, summary obj) obj {
	t.Helper()
	bot, ok := summary["bot"]
	if !ok {
		t.Fatalf("no bot key in %v", summary)
	}
	if bot == nil {
		return nil
	}
	return bot.(obj)
}

func TestBotSummariesNameTheOwnerAndTheTeamForThoseWhoMayKnow(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_ = e.register("root")
	ada, bob, eve := e.register("ada"), e.register("bob"), e.register("eve")
	team := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Platform"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": bob.id, "role": "member"})
	personalBot, personalToken := newBot(t, e, ada, "Triage", "")
	teamBot, teamToken := newBot(t, e, ada, "Deploy", team)

	board := createBoard(ada, obj{"title": "Work"})
	for _, member := range []string{bob.id, personalBot, teamBot} {
		ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/members", obj{"user_id": member, "role": "editor"})
	}
	list := id(ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/lists", obj{"title": "To do"}))
	card := id(ada.expect(http.StatusCreated, "POST", "/api/lists/"+list+"/cards", obj{"title": "Ship"}))
	ada.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/members/"+personalBot, nil)
	for _, token := range []string{personalToken, teamToken} {
		if status, out := e.withToken(token, "POST", "/api/cards/"+card+"/comments", obj{"body": "on it"}); status != http.StatusCreated {
			t.Fatalf("bot comment: %d %v", status, out)
		}
	}
	ada.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "thanks"})

	// A person's comment has no bot; the personal bot's names its owner (no email), the team bot
	// the team, for a member of it.
	check := func(viewer *client, wantTeamName any) {
		t.Helper()
		comments := viewer.expect(http.StatusOK, "GET", "/api/cards/"+card+"/comments", nil)["comments"].([]any)
		byName := map[string]obj{}
		for _, c := range comments {
			byName[c.(obj)["user_name"].(string)] = c.(obj)
		}
		if botOf(t, byName["ada"]) != nil {
			t.Errorf("a person with a bot badge: %v", byName["ada"])
		}
		personal := botOf(t, byName["Triage"])
		owner, _ := personal["owner"].(obj)
		if personal["kind"] != "person" || owner["id"] != ada.id || owner["name"] != "ada" || owner["email"] != nil || personal["team_name"] != nil {
			t.Errorf("personal bot badge: %v", personal)
		}
		shared := botOf(t, byName["Deploy"])
		if shared["kind"] != "team" || shared["owner"] != nil || shared["team_name"] != wantTeamName {
			t.Errorf("team bot badge: %v", shared)
		}
	}
	check(ada, "Platform")
	check(bob, "Platform")
	// The comments are readable by those who can read the card; a reader outside the team
	// learns the owner of a personal bot, as from the user search, but not the team's name.
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/members", obj{"user_id": eve.id, "role": "viewer"})
	check(eve, nil)

	// Every other place a bot shows up carries it: the card, its activity, the board, the user search.
	detail := bob.expect(http.StatusOK, "GET", "/api/cards/"+card, nil)
	if members := detail["members"].([]any); len(members) != 1 || botOf(t, members[0].(obj))["kind"] != "person" {
		t.Errorf("card members: %v", members)
	}
	feed := bob.expect(http.StatusOK, "GET", "/api/cards/"+card+"/activity", nil)["items"].([]any)
	bots := 0
	for _, item := range feed {
		if botOf(t, item.(obj)) != nil {
			bots++
		}
	}
	if bots != 2 {
		t.Errorf("%d bot items in the card activity, want 2", bots)
	}
	for _, member := range bob.expect(http.StatusOK, "GET", "/api/boards/"+board, nil)["members"].([]any) {
		m := member.(obj)
		if (botOf(t, m) != nil) != (m["is_bot"] == true) {
			t.Errorf("board member %v", m)
		}
	}
	found := bob.expectList(http.StatusOK, "GET", "/api/users?q=Triage", nil)
	if len(found) != 1 || botOf(t, found[0])["kind"] != "person" {
		t.Errorf("user search: %v", found)
	}
	boardFeed := bob.expect(http.StatusOK, "GET", "/api/boards/"+board+"/activity", nil)["items"].([]any)
	if len(boardFeed) == 0 {
		t.Fatal("no board activity")
	}
	for _, item := range boardFeed {
		if _, ok := item.(obj)["bot"]; !ok {
			t.Errorf("board activity item without bot key: %v", item)
		}
	}
}

func TestVisitorsSeeABotWithoutItsOwner(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_ = e.register("root")
	ada := e.register("ada")
	botID, token := newBot(t, e, ada, "Triage", "")
	board := createBoard(ada, obj{"title": "Public"})
	ada.expect(http.StatusOK, "PATCH", "/api/boards/"+board, ada.makeWorld())
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/members", obj{"user_id": botID, "role": "editor"})
	list := id(ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/lists", obj{"title": "To do"}))
	card := id(ada.expect(http.StatusCreated, "POST", "/api/lists/"+list+"/cards", obj{"title": "Ship"}))
	e.withToken(token, "POST", "/api/cards/"+card+"/comments", obj{"body": "hello"})

	comments := e.newClient().expect(http.StatusOK, "GET", "/api/cards/"+card+"/comments", nil)["comments"].([]any)
	badge := botOf(t, comments[0].(obj))
	if badge["kind"] != "person" || badge["owner"] != nil {
		t.Errorf("badge for a visitor: %v", badge)
	}
}

func TestBotBadgeInBoardActivityChatNotificationsAndAdminList(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	root := e.register("root")
	ada, bob := e.register("ada"), e.register("bob")
	botID, token := newBot(t, e, ada, "Triage", "")
	board := createBoard(ada, obj{"title": "Work"})
	ada.expect(http.StatusOK, "PATCH", "/api/boards/"+board, ada.makeWorld())
	for _, member := range []string{bob.id, botID} {
		ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/members", obj{"user_id": member, "role": "editor"})
	}
	todo := id(ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/lists", obj{"title": "To do"}))
	done := id(ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/lists", obj{"title": "Done"}))
	card := id(ada.expect(http.StatusCreated, "POST", "/api/lists/"+todo+"/cards", obj{"title": "Ship"}))
	bob.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/watch", nil)
	if status, out := e.withToken(token, "POST", "/api/cards/"+card+"/move", obj{"list_id": done, "index": 0}); status != http.StatusOK {
		t.Fatalf("bot move: %d %v", status, out)
	}
	channel := bob.channelNamed("Work")
	if status, out := e.withToken(token, "POST", "/api/chat/channels/"+channel+"/messages", obj{"body": "hello"}); status != http.StatusCreated {
		t.Fatalf("bot chat message: %d %v", status, out)
	}

	wantPerson := func(where string, badge obj) {
		t.Helper()
		owner, _ := badge["owner"].(obj)
		if badge["kind"] != "person" || owner["id"] != ada.id || owner["name"] != "ada" || badge["team_name"] != nil {
			t.Errorf("%s: badge %v", where, badge)
		}
	}
	// Board activity: the bot's move carries the badge, the person's changes none.
	var moves int
	for _, item := range bob.expect(http.StatusOK, "GET", "/api/boards/"+board+"/activity", nil)["items"].([]any) {
		if item.(obj)["kind"] == "card_moved" {
			moves++
			wantPerson("board activity", botOf(t, item.(obj)))
		} else if botOf(t, item.(obj)) != nil {
			t.Errorf("a person's change with a badge: %v", item)
		}
	}
	if moves != 1 {
		t.Fatalf("%d moves in the board activity", moves)
	}
	// Chat messages.
	messages := bob.expect(http.StatusOK, "GET", "/api/chat/channels/"+channel+"/messages", nil)["messages"].([]any)
	if len(messages) != 1 {
		t.Fatalf("chat messages: %v", messages)
	}
	wantPerson("chat message", botOf(t, messages[0].(obj)))
	// Notifications of the person who watches the card.
	var notified int
	for _, entry := range notificationsOf(bob, "") {
		if actor, _ := entry["actor"].(obj); actor["id"] == botID {
			notified++
			wantPerson("notification", botOf(t, actor))
		}
	}
	if notified == 0 {
		t.Error("no notification by the bot")
	}
	// The admin list names the owner of every bot.
	for _, user := range root.expectList(http.StatusOK, "GET", "/api/admin/users", nil) {
		if user["id"] == botID {
			wantPerson("admin list", botOf(t, user))
		} else if botOf(t, user) != nil {
			t.Errorf("a person with a badge in the admin list: %v", user)
		}
	}
	// A visitor reading the world board learns no owner from its member list either.
	sawBot := false
	for _, member := range e.newClient().expect(http.StatusOK, "GET", "/api/boards/"+board, nil)["members"].([]any) {
		if badge := botOf(t, member.(obj)); badge != nil {
			sawBot = true
			if badge["owner"] != nil {
				t.Errorf("owner shown to a visitor: %v", badge)
			}
		}
	}
	if !sawBot {
		t.Error("the visitor does not see the bot among the members")
	}
}

func TestComment201OfABotCarriesItsBadge(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	botID, token := newBot(t, e, ada, "Triage", "")
	board := createBoard(ada, obj{"title": "Work"})
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/members", obj{"user_id": botID, "role": "editor"})
	list := id(ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/lists", obj{"title": "To do"}))
	card := id(ada.expect(http.StatusCreated, "POST", "/api/lists/"+list+"/cards", obj{"title": "Ship"}))
	status, created := e.withToken(token, "POST", "/api/cards/"+card+"/comments", obj{"body": "hi"})
	if status != http.StatusCreated {
		t.Fatalf("comment: %d %v", status, created)
	}
	if badge := botOf(t, created); badge == nil || badge["kind"] != "person" {
		t.Errorf("badge in the 201: %v", created)
	}
	status, edited := e.withToken(token, "PATCH", "/api/comments/"+id(created), obj{"body": "hi again"})
	if status != http.StatusOK || botOf(t, edited) == nil {
		t.Errorf("badge in the edit answer: %d %v", status, edited)
	}
}
