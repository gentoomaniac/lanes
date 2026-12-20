package api_test

import (
	"net/http"
	"testing"
)

func TestChatStreamDeliversMessagesOfReadableChannelsOnly(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	createBoard(f.ada, obj{"title": "Secret"})
	secretChannel := f.ada.channelNamed("Secret")
	stream := f.bob.mustOpenStream("")

	f.ada.say(secretChannel, "not for bob")
	f.ada.clientID = "tab-of-ada"
	message := f.ada.say(f.teamChannel, "for bob")

	got := stream.next()
	if got["type"] != "message.created" || got["channel_id"] != f.teamChannel || got["message_id"] != id(message) ||
		got["client_id"] != "tab-of-ada" {
		t.Fatalf("got %v", got)
	}
	stream.expectNoEvent()
	f.outsider.mustOpenStream("").expectNoEvent()
}

func TestChatStreamReportsEditsDeletesAndReplies(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	stream := f.bob.mustOpenStream("")
	parent := id(f.ada.say(f.teamChannel, "question"))
	stream.next()

	reply := f.ada.reply(f.teamChannel, parent, "answer")
	f.ada.expect(http.StatusOK, "PATCH", "/api/chat/messages/"+id(reply), obj{"body": "better answer"})
	f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/chat/messages/"+id(reply), nil)

	for _, want := range []string{"message.created", "message.updated", "message.deleted"} {
		got := stream.next()
		if got["type"] != want || got["message_id"] != id(reply) || got["parent_id"] != parent {
			t.Fatalf("got %v, want %s of the reply", got, want)
		}
	}
}

func TestChatStreamRechecksAccessPerEvent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	stream := f.bob.mustOpenStream("")

	// Revoke access behind the stream's back, so that no channels.changed reaches it first.
	_, err := e.pool.Exec(t.Context(), `DELETE FROM team_members WHERE user_id = $1`, f.bob.id)
	if err != nil {
		t.Fatal(err)
	}
	f.ada.say(f.teamChannel, "bob is gone")

	stream.expectNoEvent()
}

func TestChatStreamFollowsMembershipChanges(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	stream := f.cy.mustOpenStream("")
	bystander := f.outsider.mustOpenStream("")

	f.ada.expect(http.StatusCreated, "POST", "/api/teams/"+f.teamID+"/members", obj{"user_id": f.cy.id, "role": "member"})
	// The new member is told twice: their channels changed, and they were added to the team.
	first, second := stream.next(), stream.next()
	if !(first["type"] == "channels.changed" && second["notification"] != nil) &&
		!(second["type"] == "channels.changed" && first["notification"] != nil) {
		t.Fatalf("got %v and %v", first, second)
	}
	bystander.expectNoEvent()

	f.ada.say(f.teamChannel, "welcome cy")
	if got := stream.next(); got["type"] != "message.created" {
		t.Fatalf("after joining: %v", got)
	}

	f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+f.teamID+"/members/"+f.cy.id, nil)
	if got := stream.next(); got["type"] != "channels.changed" {
		t.Fatalf("got %v", got)
	}
	f.ada.say(f.teamChannel, "cy has left")
	stream.expectNoEvent()
}

// A board's channel follows the access to the board: lose it behind the stream's back and the
// channel's messages stop, while the team channel of the same stream keeps coming.
func TestChatStreamStopsABoardChannelAfterTheBoardAccessIsLost(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	soloBoard := createBoard(f.ada, obj{"title": "Solo"})
	f.ada.expect(http.StatusCreated, "POST", "/api/boards/"+soloBoard+"/members", obj{"user_id": f.bob.id, "role": "viewer"})
	soloChannel := f.ada.channelNamed("Solo")
	stream := f.bob.mustOpenStream("")

	f.ada.say(soloChannel, "while bob is a member")
	if got := stream.next(); got["type"] != "message.created" || got["channel_id"] != soloChannel {
		t.Fatalf("got %v, want the message of the board channel", got)
	}

	_, err := e.pool.Exec(t.Context(), `DELETE FROM board_members WHERE board_id = $1 AND user_id = $2`, soloBoard, f.bob.id)
	if err != nil {
		t.Fatal(err)
	}
	f.ada.say(soloChannel, "after bob was removed")
	stream.expectNoEvent()
	f.ada.say(f.teamChannel, "the team channel stays")
	if got := stream.next(); got["type"] != "message.created" || got["channel_id"] != f.teamChannel {
		t.Fatalf("got %v, want the message of the team channel", got)
	}
}
