package api_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// channelNamed returns the id of the channel with that name in c's channel list.
func (c *client) channelNamed(name string) string {
	c.t.Helper()
	for _, channel := range c.expectList(http.StatusOK, "GET", "/api/chat/channels", nil) {
		if channel["name"] == name {
			return id(channel)
		}
	}
	c.t.Fatalf("no channel %q in the channel list", name)
	return ""
}

func (c *client) say(channelID, body string) obj {
	c.t.Helper()
	return c.expect(http.StatusCreated, "POST", "/api/chat/channels/"+channelID+"/messages", obj{"body": body})
}

func (c *client) reply(channelID, parentID, body string) obj {
	c.t.Helper()
	return c.expect(http.StatusCreated, "POST", "/api/chat/channels/"+channelID+"/messages",
		obj{"body": body, "parent_id": parentID})
}

// bodies returns the bodies of a page of messages, oldest first.
func bodies(page obj) []string {
	var out []string
	for _, m := range page["messages"].([]any) {
		out = append(out, m.(obj)["body"].(string))
	}
	return out
}

func unreadOf(c *client, channelName string) (unread, mentions float64) {
	c.t.Helper()
	for _, channel := range c.expectList(http.StatusOK, "GET", "/api/chat/channels", nil) {
		if channel["name"] == channelName {
			return channel["unread"].(float64), channel["unread_mentions"].(float64)
		}
	}
	c.t.Fatalf("no channel %q", channelName)
	return 0, 0
}

// chatFixture is a team with an owner, a member, a board only the owner and the observer are
// on, and a team-visible board.
type chatFixture struct {
	ada, bob, cy, outsider *client
	teamID                 string
	teamChannel            string
	teamBoard              string
}

func newChatFixture(e *env) chatFixture {
	f := chatFixture{ada: e.register("ada"), bob: e.register("bob"), cy: e.register("cy"), outsider: e.register("outsider")}
	f.teamID = id(f.ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	f.ada.expect(http.StatusCreated, "POST", "/api/teams/"+f.teamID+"/members", obj{"user_id": f.bob.id, "role": "member"})
	f.teamBoard = createBoard(f.ada, obj{"title": "Sprint", "owner_team_id": f.teamID})
	f.teamChannel = f.ada.channelNamed("Crew")
	return f
}

func TestChatChannelsFollowTeamAndBoardMembership(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	privateBoard := createBoard(f.ada, obj{"title": "Secret"})
	f.ada.expect(http.StatusCreated, "POST", "/api/boards/"+privateBoard+"/members", obj{"user_id": f.cy.id, "role": "viewer"})
	createBoard(f.ada, obj{"title": "Open", "visibility": "world"})

	names := func(c *client) []string {
		var out []string
		for _, channel := range c.expectList(http.StatusOK, "GET", "/api/chat/channels", nil) {
			out = append(out, channel["name"].(string))
		}
		return out
	}
	cases := []struct {
		who  *client
		want string
	}{
		{f.ada, "[Crew Open Secret Sprint]"},
		{f.bob, "[Crew Sprint]"},
		{f.cy, "[Secret]"},
		{f.outsider, "[]"},
	}
	for _, c := range cases {
		if got := fmt.Sprint(names(c.who)); got != c.want {
			t.Errorf("channels of %s: %s, want %s", c.who.id, got, c.want)
		}
	}
	for _, channel := range f.cy.expectList(http.StatusOK, "GET", "/api/chat/channels", nil) {
		if channel["can_write"] != false {
			t.Errorf("observer can_write = %v", channel["can_write"])
		}
	}
}

func TestChatPermissions(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	boardID := createBoard(f.ada, obj{"title": "Secret"})
	f.ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/members", obj{"user_id": f.cy.id, "role": "viewer"})
	boardChannel := f.ada.channelNamed("Secret")
	message := id(f.ada.say(boardChannel, "hello board"))
	teamMessage := id(f.ada.say(f.teamChannel, "hello team"))
	anonymous := e.newClient()

	for _, path := range []string{
		"/api/chat/channels", "/api/chat/channels/" + boardChannel + "/messages",
		"/api/chat/messages/" + message, "/api/me/events",
	} {
		anonymous.expectStatus(http.StatusUnauthorized, "GET", path, nil)
	}
	anonymous.expectStatus(http.StatusUnauthorized, "POST", "/api/chat/channels/"+boardChannel+"/messages", obj{"body": "x"})

	// Not a member: the channel does not exist for them.
	f.bob.expectStatus(http.StatusNotFound, "GET", "/api/chat/channels/"+boardChannel+"/messages", nil)
	f.bob.expectStatus(http.StatusNotFound, "POST", "/api/chat/channels/"+boardChannel+"/messages", obj{"body": "x"})
	f.bob.expectStatus(http.StatusNotFound, "GET", "/api/chat/messages/"+message, nil)
	f.bob.expectStatus(http.StatusNotFound, "GET", "/api/chat/messages/"+message+"/replies", nil)
	f.bob.expectStatus(http.StatusNotFound, "PUT", "/api/chat/channels/"+boardChannel+"/read", nil)
	f.outsider.expectStatus(http.StatusNotFound, "GET", "/api/chat/channels/"+f.teamChannel+"/messages", nil)
	f.outsider.expectStatus(http.StatusNotFound, "POST", "/api/chat/channels/"+f.teamChannel+"/messages", obj{"body": "x"})
	f.outsider.expectStatus(http.StatusNotFound, "GET", "/api/chat/channels/"+f.teamChannel+"/members", nil)

	// Observer: reads, cannot write.
	f.cy.expectStatus(http.StatusOK, "GET", "/api/chat/channels/"+boardChannel+"/messages", nil)
	f.cy.expectStatus(http.StatusForbidden, "POST", "/api/chat/channels/"+boardChannel+"/messages", obj{"body": "x"})
	f.cy.expectStatus(http.StatusNoContent, "PUT", "/api/chat/channels/"+boardChannel+"/read", nil)

	// Only the author edits or deletes, and not after losing write access.
	f.bob.expectStatus(http.StatusForbidden, "PATCH", "/api/chat/messages/"+teamMessage, obj{"body": "mine now"})
	f.bob.expectStatus(http.StatusForbidden, "DELETE", "/api/chat/messages/"+teamMessage, nil)
	f.ada.expect(http.StatusOK, "PATCH", "/api/chat/messages/"+message, obj{"body": "edited"})

	f.ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/members", obj{"user_id": f.bob.id, "role": "editor"})
	bobsMessage := id(f.bob.say(boardChannel, "from bob"))
	f.ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID+"/members/"+f.bob.id, obj{"role": "viewer"})
	f.bob.expectStatus(http.StatusForbidden, "PATCH", "/api/chat/messages/"+bobsMessage, obj{"body": "late edit"})
	f.bob.expectStatus(http.StatusForbidden, "DELETE", "/api/chat/messages/"+bobsMessage, nil)
}

func TestChatPublicBoardChannelIsForRealMembersOnly(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	createBoard(f.ada, obj{"title": "Open", "visibility": "world"})
	channel := f.ada.channelNamed("Open")
	message := id(f.ada.say(channel, "welcome"))

	e.newClient().expectStatus(http.StatusUnauthorized, "GET", "/api/chat/channels/"+channel+"/messages", nil)
	for _, path := range []string{
		"/api/chat/channels/" + channel + "/messages", "/api/chat/channels/" + channel + "/members",
		"/api/chat/messages/" + message, "/api/chat/messages/" + message + "/replies",
	} {
		f.outsider.expectStatus(http.StatusNotFound, "GET", path, nil)
	}
	f.outsider.expectStatus(http.StatusNotFound, "PUT", "/api/chat/channels/"+channel+"/read", nil)
	f.outsider.expectStatus(http.StatusNotFound, "POST", "/api/chat/channels/"+channel+"/messages", obj{"body": "hi"})

	stream := f.outsider.mustOpenStream("")
	f.ada.say(channel, "second")
	stream.expectNoEvent()
}

func TestChatArchivedBoardChannelIsReadOnlyAndUnlisted(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	boardID := createBoard(f.ada, obj{"title": "Old"})
	channel := f.ada.channelNamed("Old")
	f.ada.say(channel, "history")
	f.ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"archived": true})

	for _, channelList := range f.ada.expectList(http.StatusOK, "GET", "/api/chat/channels", nil) {
		if channelList["name"] == "Old" {
			t.Error("archived board is listed")
		}
	}
	page := f.ada.expect(http.StatusOK, "GET", "/api/chat/channels/"+channel+"/messages", nil)
	if got := fmt.Sprint(bodies(page)); got != "[history]" {
		t.Errorf("history: %s", got)
	}
	f.ada.expectStatus(http.StatusForbidden, "POST", "/api/chat/channels/"+channel+"/messages", obj{"body": "more"})
}

func TestChatBeforeCursorMustBelongToTheChannel(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	// "here" is older than the foreign cursor, so an unscoped cursor would return it.
	f.ada.say(f.teamChannel, "here")
	other := id(f.ada.say(f.ada.channelNamed("Sprint"), "elsewhere"))

	page := f.ada.expect(http.StatusOK, "GET", "/api/chat/channels/"+f.teamChannel+"/messages?before="+other, nil)
	if len(page["messages"].([]any)) != 0 {
		t.Errorf("foreign cursor was used: %v", page)
	}
}

func TestChatHidesCardTitlesFromReadersWithoutAccess(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	secretBoard := createBoard(f.ada, obj{"title": "Hidden board"})
	secretCard := addCardTo(f.ada, secretBoard, "Layoff plan")
	teamCard := addCardTo(f.ada, f.teamBoard, "Visible work")
	channel := f.teamChannel
	f.ada.say(channel, fmt.Sprintf("see #card:%s and #card:%s, ping @user:%s", secretCard, teamCard, f.bob.id))

	readAs := func(c *client) (raw string, page obj) {
		var out obj
		c.do("GET", "/api/chat/channels/"+channel+"/messages", nil, &out)
		return fmt.Sprint(out), out
	}
	adaRaw, adaPage := readAs(f.ada)
	bobRaw, bobPage := readAs(f.bob)

	refsOf := func(page obj) obj { return page["messages"].([]any)[0].(obj)["refs"].(obj) }
	adaCards := refsOf(adaPage)["cards"].(obj)
	if adaCards[secretCard].(obj)["title"] != "Layoff plan" || adaCards[teamCard].(obj)["title"] != "Visible work" {
		t.Errorf("owner refs: %v", adaCards)
	}
	bobCards := refsOf(bobPage)["cards"].(obj)
	if v, present := bobCards[secretCard]; !present || v != nil {
		t.Errorf("hidden card must be present as null, got %v (present %v)", v, present)
	}
	if bobCards[teamCard].(obj)["board_id"] != f.teamBoard {
		t.Errorf("team card ref: %v", bobCards[teamCard])
	}
	if strings.Contains(bobRaw, "Layoff plan") {
		t.Errorf("hidden card title leaked: %s", bobRaw)
	}
	if !strings.Contains(adaRaw, "Layoff plan") {
		t.Error("control failed: owner does not see the title")
	}
	if got := refsOf(bobPage)["users"].(obj)[f.bob.id].(obj)["name"]; got != "bob" {
		t.Errorf("mentioned user: %v", got)
	}

	// The single-message and reply endpoints resolve per reader too.
	messageID := id(bobPage["messages"].([]any)[0].(obj))
	single := f.bob.expect(http.StatusOK, "GET", "/api/chat/messages/"+messageID, nil)
	if strings.Contains(fmt.Sprint(single), "Layoff plan") {
		t.Errorf("hidden card title leaked: %v", single)
	}
}

func TestChatPagingReturnsOldestFirstAndWalksBack(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	for i := 1; i <= 7; i++ {
		f.ada.say(f.teamChannel, fmt.Sprintf("m%d", i))
	}
	base := "/api/chat/channels/" + f.teamChannel + "/messages"

	newest := f.bob.expect(http.StatusOK, "GET", base+"?limit=3", nil)
	if got := fmt.Sprint(bodies(newest)); got != "[m5 m6 m7]" || newest["has_more"] != true {
		t.Fatalf("newest page: %s has_more=%v", got, newest["has_more"])
	}
	oldestOfPage := id(newest["messages"].([]any)[0].(obj))
	older := f.bob.expect(http.StatusOK, "GET", base+"?limit=3&before="+oldestOfPage, nil)
	if got := fmt.Sprint(bodies(older)); got != "[m2 m3 m4]" || older["has_more"] != true {
		t.Fatalf("older page: %s has_more=%v", got, older["has_more"])
	}
	last := f.bob.expect(http.StatusOK, "GET", base+"?limit=3&before="+id(older["messages"].([]any)[0].(obj)), nil)
	if got := fmt.Sprint(bodies(last)); got != "[m1]" || last["has_more"] != false {
		t.Fatalf("last page: %s has_more=%v", got, last["has_more"])
	}

	for _, query := range []string{"?limit=0", "?limit=51", "?limit=x", "?before=nope"} {
		f.bob.expectStatus(http.StatusBadRequest, "GET", base+query, nil)
	}
	if got := len(f.bob.expect(http.StatusOK, "GET", base, nil)["messages"].([]any)); got != 7 {
		t.Errorf("default page has %d messages", got)
	}
}

func TestChatThreadsKeepRepliesOutOfTheChannel(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	parent := id(f.ada.say(f.teamChannel, "question"))
	other := id(f.ada.say(f.teamChannel, "unrelated"))
	f.bob.reply(f.teamChannel, parent, "answer 1")
	second := f.ada.reply(f.teamChannel, parent, "answer 2")

	page := f.bob.expect(http.StatusOK, "GET", "/api/chat/channels/"+f.teamChannel+"/messages", nil)
	if got := fmt.Sprint(bodies(page)); got != "[question unrelated]" {
		t.Errorf("channel shows %s", got)
	}
	shown := page["messages"].([]any)[0].(obj)
	if shown["reply_count"] != 2.0 || shown["last_reply_at"] == nil {
		t.Errorf("thread summary: %v", shown)
	}
	if page["messages"].([]any)[1].(obj)["reply_count"] != 0.0 {
		t.Error("message without replies has a reply count")
	}

	replies := f.bob.expect(http.StatusOK, "GET", "/api/chat/messages/"+parent+"/replies", nil)["messages"].([]any)
	if len(replies) != 2 || replies[0].(obj)["body"] != "answer 1" || replies[1].(obj)["parent_id"] != parent {
		t.Errorf("replies: %v", replies)
	}

	// One level only, and only within the channel.
	f.bob.expectStatus(http.StatusBadRequest, "POST", "/api/chat/channels/"+f.teamChannel+"/messages",
		obj{"body": "nested", "parent_id": id(second)})
	otherChannel := f.ada.channelNamed("Sprint")
	f.ada.expectStatus(http.StatusBadRequest, "POST", "/api/chat/channels/"+otherChannel+"/messages",
		obj{"body": "elsewhere", "parent_id": other})

	// Deleting a reply lowers the count; deleting the parent keeps the thread.
	f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/chat/messages/"+id(second), nil)
	f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/chat/messages/"+parent, nil)
	page = f.bob.expect(http.StatusOK, "GET", "/api/chat/channels/"+f.teamChannel+"/messages", nil)
	deleted := page["messages"].([]any)[0].(obj)
	if deleted["deleted"] != true || deleted["body"] != "" || deleted["reply_count"] != 1.0 {
		t.Errorf("deleted parent: %v", deleted)
	}
	f.ada.expectStatus(http.StatusNotFound, "PATCH", "/api/chat/messages/"+parent, obj{"body": "revive"})
}

func TestChatEditSetsEditedAtAndValidatesBody(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	message := f.ada.say(f.teamChannel, "  first  ")
	if message["body"] != "first" || message["edited_at"] != nil {
		t.Fatalf("created: %v", message)
	}
	edited := f.ada.expect(http.StatusOK, "PATCH", "/api/chat/messages/"+id(message), obj{"body": "second"})
	if edited["body"] != "second" || edited["edited_at"] == nil {
		t.Errorf("edited: %v", edited)
	}
	post := "/api/chat/channels/" + f.teamChannel + "/messages"
	f.ada.expectStatus(http.StatusBadRequest, "POST", post, obj{"body": "   "})
	f.ada.expectStatus(http.StatusBadRequest, "POST", post, obj{"body": strings.Repeat("x", 4001)})
	f.ada.expectStatus(http.StatusBadRequest, "PATCH", "/api/chat/messages/"+id(message), obj{"body": ""})
}

func TestChatUnreadCountsAndMentions(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	// Listing the channels starts the read markers.
	unreadOf(f.bob, "Crew")
	f.ada.say(f.teamChannel, "plain")
	f.ada.say(f.teamChannel, "hey @user:"+f.bob.id)
	f.bob.say(f.teamChannel, "my own message")
	gone := id(f.ada.say(f.teamChannel, "oops"))
	f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/chat/messages/"+gone, nil)

	if unread, mentions := unreadOf(f.bob, "Crew"); unread != 2 || mentions != 1 {
		t.Errorf("bob: unread %v mentions %v, want 2 and 1", unread, mentions)
	}
	if unread, _ := unreadOf(f.bob, "Sprint"); unread != 0 {
		t.Errorf("other channel unread %v", unread)
	}
	if unread, _ := unreadOf(f.ada, "Crew"); unread != 1 {
		t.Errorf("ada sees %v unread (bob's message)", unread)
	}

	f.bob.expectStatus(http.StatusNoContent, "PUT", "/api/chat/channels/"+f.teamChannel+"/read", nil)
	if unread, mentions := unreadOf(f.bob, "Crew"); unread != 0 || mentions != 0 {
		t.Errorf("after reading: unread %v mentions %v", unread, mentions)
	}
	parent := id(f.ada.say(f.teamChannel, "thread"))
	f.ada.reply(f.teamChannel, parent, "a reply is unread too")
	if unread, _ := unreadOf(f.bob, "Crew"); unread != 2 {
		t.Errorf("replies count as unread: %v", unread)
	}
}

func TestChatNewMembersDoNotGetTheHistoryAsUnread(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	f.ada.say(f.teamChannel, "old")
	f.ada.expect(http.StatusCreated, "POST", "/api/teams/"+f.teamID+"/members", obj{"user_id": f.cy.id, "role": "member"})

	if unread, _ := unreadOf(f.cy, "Crew"); unread != 0 {
		t.Errorf("new member has %v unread", unread)
	}
}

func TestChatMembersAreThePeopleOfTheChannel(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	f.ada.expect(http.StatusCreated, "POST", "/api/boards/"+f.teamBoard+"/members", obj{"user_id": f.cy.id, "role": "viewer"})
	names := func(channel string) string {
		var out []string
		for _, m := range f.ada.expectList(http.StatusOK, "GET", "/api/chat/channels/"+channel+"/members", nil) {
			out = append(out, m["name"].(string))
		}
		return fmt.Sprint(out)
	}
	if got := names(f.teamChannel); got != "[ada bob]" {
		t.Errorf("team channel: %s", got)
	}
	if got := names(f.ada.channelNamed("Sprint")); got != "[ada bob cy]" {
		t.Errorf("board channel: %s", got)
	}
}

func TestDeletingBoardOrTeamRemovesItsChat(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	f.ada.say(f.teamChannel, "bye")
	f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+f.teamID, nil)

	var channels, messages int
	err := e.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM chat_channels), (SELECT count(*) FROM chat_messages)`).
		Scan(&channels, &messages)
	if err != nil || channels != 0 || messages != 0 {
		t.Errorf("channels %d messages %d err %v", channels, messages, err)
	}
}
