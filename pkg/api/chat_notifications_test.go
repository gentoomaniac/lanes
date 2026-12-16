package api_test

import (
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// wantsChat turns on "chat messages in my channels" for the user and reads what they got so far,
// so that the tests count chat notifications only.
func wantsChat(u *client) {
	u.t.Helper()
	u.expect(http.StatusOK, "PATCH", "/api/me/notification-settings", obj{"browser_chat_messages": true})
	u.expectStatus(http.StatusNoContent, "POST", "/api/notifications/read-all", nil)
}

func TestChatMessagesAreListedOnlyForThoseWhoAskedForThem(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	f.ada.say(f.teamChannel, "nobody asked")
	e.expectKinds(f.bob, "team_member_added")

	wantsChat(f.bob)
	wantsChat(f.ada)
	wantsChat(f.outsider)
	first := f.ada.say(f.teamChannel, "hello team, see #card:00000000-0000-0000-0000-000000000000")
	f.bob.reply(f.teamChannel, id(first), "a reply")

	e.expectKinds(f.bob, "team_member_added", "chat_message")
	e.expectKinds(f.ada, "chat_message") // ada gets bob's reply, not her own message
	e.expectKinds(f.outsider)            // not in the channel
	e.expectKinds(f.cy)                  // did not ask
	entry := notificationsOf(f.bob, "")[0]
	data := objOf(t, entry, "data")
	if entry["reason"] != "chat" || entry["channel_id"] != f.teamChannel || objOf(t, entry, "actor")["name"] != "ada" ||
		objOf(t, entry, "team")["title"] != "Crew" || data["excerpt"] != "hello team, see a card" {
		t.Fatalf("entry: %v", entry)
	}
	if unreadCount(f.bob) != 1 || len(notificationsOf(f.bob, "?reason=chat")) != 1 || len(notificationsOf(f.bob, "?reason=mention")) != 0 {
		t.Fatal("the chat message should count and filter as chat")
	}
	f.bob.expectStatus(http.StatusBadRequest, "GET", "/api/notifications?reason=nonsense", nil)
}

func TestMentionedUserGetsTheMentionNotTheMessageToo(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	wantsChat(f.bob)
	f.ada.say(f.teamChannel, "ping @user:"+f.bob.id)
	e.expectKinds(f.bob, "team_member_added", "chat_mentioned")
	if got := objOf(t, notificationsOf(f.bob, "")[0], "data")["excerpt"]; got != "ping @bob" {
		t.Fatalf("excerpt: %v", got)
	}
}

func TestExcerptDoesNotReadAReplacedNameAsAReference(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	wantsChat(f.bob)
	cardRef := "#card:00000000-0000-0000-0000-000000000000"
	f.ada.expect(http.StatusOK, "PATCH", "/api/me", obj{"name": cardRef})
	f.ada.say(f.teamChannel, "ping @user:"+f.ada.id+" and "+cardRef)
	excerpts := notificationsOf(f.bob, "?reason=chat")
	if got := objOf(t, excerpts[0], "data")["excerpt"]; got != "ping @"+cardRef+" and a card" {
		t.Fatalf("excerpt: %v", got)
	}
}

func TestLosingTheChannelHidesItsChatNotifications(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	wantsChat(f.bob)
	f.ada.say(f.teamChannel, "one")
	if unreadCount(f.bob) != 1 {
		t.Fatalf("unread: %v", unreadCount(f.bob))
	}

	f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+f.teamID+"/members/"+f.bob.id, nil)
	if unreadCount(f.bob) != 0 || len(notificationsOf(f.bob, "")) != 0 || len(notificationsOf(f.bob, "?reason=chat")) != 0 {
		t.Fatal("chat notifications of a team the user left must be hidden")
	}
	f.ada.say(f.teamChannel, "two")
	e.expectKinds(f.bob, "team_member_added", "chat_message")
}

func TestBoardChannelNotificationsFollowTheBoardRole(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	viewer, reader := e.register("viewer"), e.register("reader")
	f.addBoardMember(viewer, "viewer")
	wantsChat(viewer)
	wantsChat(reader)
	channel := f.owner.channelNamed("Work")
	f.owner.say(channel, "board talk")
	e.expectKinds(viewer, "board_member_added", "chat_message")
	e.expectKinds(reader)

	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+f.boardID+"/members/"+viewer.id, nil)
	if unreadCount(viewer) != 0 || len(notificationsOf(viewer, "")) != 0 {
		t.Fatal("chat notifications of a board the user left must be hidden")
	}
}

func TestDeletedChatMessagesLeaveTheList(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	wantsChat(f.bob)
	message := f.ada.say(f.teamChannel, "oops")
	f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/chat/messages/"+id(message), nil)
	if unreadCount(f.bob) != 0 || len(notificationsOf(f.bob, "?reason=chat")) != 0 {
		t.Fatal("a deleted message must not stay in the list")
	}
}

func TestChatNotificationsBelongToTheirRecipient(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	wantsChat(f.bob)
	f.ada.say(f.teamChannel, "private to the team")
	entry := notificationsOf(f.bob, "")[0]
	readPath := "/api/notifications/" + path("%v", numOf(t, entry, "id")) + "/read"

	f.cy.expectStatus(http.StatusNotFound, "POST", readPath, nil)
	f.ada.expectStatus(http.StatusNotFound, "POST", readPath, nil)
	f.outsider.expectStatus(http.StatusNoContent, "POST", "/api/notifications/read-all", nil)
	if unreadCount(f.bob) != 1 || len(notificationsOf(f.outsider, "")) != 0 {
		t.Fatal("another user marked or saw bob's chat notification")
	}
}

func TestOldChatNotificationsAreCleanedUp(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	wantsChat(f.bob)
	f.ada.say(f.teamChannel, "ancient")
	f.ada.say(f.teamChannel, "recent")
	if _, err := e.pool.Exec(t.Context(),
		`UPDATE activity SET created_at = $1 WHERE kind = 'chat_message' AND data->>'excerpt' = 'ancient'`, time.Now().AddDate(0, 0, -91)); err != nil {
		t.Fatal(err)
	}
	e.runJobs()
	entries := notificationsOf(f.bob, "?reason=chat")
	if len(entries) != 1 || objOf(t, entries[0], "data")["excerpt"] != "recent" {
		t.Fatalf("after the cleanup: %v", entries)
	}
}

func TestReadingAChannelReadsItsChatNotifications(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	wantsChat(f.bob)
	wantsChat(f.ada)
	f.ada.say(f.teamChannel, "one")
	f.ada.say(f.teamChannel, "hey @user:"+f.bob.id)
	f.bob.say(f.teamChannel, "from bob")
	if unreadCount(f.bob) != 2 || unreadCount(f.ada) != 1 {
		t.Fatalf("unread before: bob %v, ada %v", unreadCount(f.bob), unreadCount(f.ada))
	}

	f.bob.expectStatus(http.StatusNoContent, "PUT", "/api/chat/channels/"+f.teamChannel+"/read", nil)
	if unreadCount(f.bob) != 0 || unreadCount(f.ada) != 1 {
		t.Fatalf("unread after bob read the channel: bob %v, ada %v (only own rows are marked)", unreadCount(f.bob), unreadCount(f.ada))
	}
}

func TestNoChatActivityIsKeptWhenNobodyAsked(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	f.ada.say(f.teamChannel, "nobody listens")
	var count int
	err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM activity WHERE kind = 'chat_message'`).Scan(&count)
	if err != nil || count != 0 {
		t.Fatalf("chat_message activity rows: %d, %v", count, err)
	}
}

func TestExcerptCutsAfterTheRuneLimit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	wantsChat(f.bob)
	f.ada.say(f.teamChannel, strings.Repeat("é", 150))
	excerpt := strOf(t, objOf(t, notificationsOf(f.bob, "?reason=chat")[0], "data"), "excerpt")
	if want := strings.Repeat("é", 140) + "…"; excerpt != want {
		t.Fatalf("excerpt has %d runes: %q", utf8.RuneCountInString(excerpt), excerpt)
	}
}
