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

// The unread count of a frame counts what the user can read now: a board that was lost behind the
// stream's back (no channels.changed, no watch cleanup) no longer counts.
func TestNotificationFrameCountsOnlyWhatTheUserCanStillRead(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	bob := e.register("bob")
	f.addBoardMember(bob, "editor")
	card := f.addCard(f.todo, "kept")
	bob.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/watch", nil)

	lostBoard := createBoard(f.owner, obj{"title": "Lost"})
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+lostBoard+"/members", obj{"user_id": bob.id, "role": "editor"})
	lostCard := createCard(f.owner, createList(f.owner, lostBoard, "To do"), "lost")
	bob.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+lostCard+"/watch", nil)
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+lostCard+"/comments", obj{"body": "on the lost board"})
	stream := bob.mustOpenStream("")

	_, err := e.pool.Exec(t.Context(), `DELETE FROM board_members WHERE board_id = $1 AND user_id = $2`, lostBoard, bob.id)
	if err != nil {
		t.Fatal(err)
	}
	// The notification of the lost board was made while Bob had access; delivering it now is
	// what the frame's own access check has to stop.
	var lostNotification int64
	err = e.pool.QueryRow(t.Context(),
		`SELECT n.id FROM notifications n JOIN activity a ON a.id = n.activity_id
		 WHERE n.user_id = $1 AND a.board_id = $2 AND a.kind = 'comment_added'`, bob.id, lostBoard).Scan(&lostNotification)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.pool.Exec(t.Context(), `SELECT pg_notify('notification_events', json_build_object('user_id', $1::text, 'notification_id', $2::bigint)::text)`, bob.id, lostNotification)
	if err != nil {
		t.Fatal(err)
	}
	stream.expectNoEvent()

	// Unread now, from the fixture: the notification that Bob got when he joined the kept board
	// and the new comment. The two of the lost board (joined, comment) are not counted.
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "on the kept board"})
	if frame := stream.next(); frame["unread"] != float64(2) || objOf(t, objOf(t, frame, "notification"), "card")["title"] != "kept" {
		t.Fatalf("frame %v, want 2 unread and the kept card", frame)
	}
}
