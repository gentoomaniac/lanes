package api_test

import (
	"net/http"
	"testing"
)

func TestNewNotificationsArriveOnEveryStreamOfTheRecipient(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	bob, cy := e.register("bob"), e.register("cy")
	f.addBoardMember(bob, "editor")
	f.addBoardMember(cy, "editor")
	card := f.addCard(f.todo, "live")
	bob.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/watch", nil)

	tabOne, tabTwo := bob.mustOpenStream(""), bob.mustOpenStream(f.boardID)
	cyStream, ownerStream := cy.mustOpenStream(""), f.owner.mustOpenStream("")
	before := unreadCount(bob)

	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "hello"})
	for _, stream := range []*eventStream{tabOne, tabTwo} {
		frame := stream.next()
		entry := objOf(t, frame, "notification")
		if frame["unread"] != before+1 || entry["kind"] != "comment_added" || entry["is_read"] != false ||
			objOf(t, entry, "card")["title"] != "live" || objOf(t, entry, "actor")["name"] != "owner" {
			t.Fatalf("frame: %v", frame)
		}
	}
	cyStream.expectNoEvent()
	ownerStream.expectNoEvent()

	bob.expectStatus(http.StatusNoContent, "POST", "/api/notifications/read-all", nil)
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "again"})
	if frame := tabOne.next(); frame["unread"] != float64(1) {
		t.Fatalf("unread after read-all: %v", frame)
	}
}

func TestChatMentionArrivesAsNotificationFrame(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	bob := e.register("bob")
	f.addBoardMember(bob, "editor")
	stream := bob.mustOpenStream("")

	channel := f.owner.channelNamed("Work")
	f.owner.say(channel, "ping @user:"+bob.id)
	entry := objOf(t, stream.next(), "notification")
	if entry["kind"] != "chat_mentioned" || entry["reason"] != "mention" || entry["channel_id"] != channel ||
		objOf(t, entry, "board")["title"] != "Work" {
		t.Fatalf("mention: %v", entry)
	}
}
