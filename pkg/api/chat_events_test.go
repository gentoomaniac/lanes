package api_test

import (
	"net/http"
	"testing"
)

func (c *client) mustOpenChatStream() *eventStream {
	c.t.Helper()
	stream, status := c.openStreamAt("/api/chat/events")
	if stream == nil {
		c.t.Fatalf("open chat stream: status %d", status)
	}
	return stream
}

func TestChatStreamDeliversMessagesOfReadableChannelsOnly(t *testing.T) {
	e := newEnv(t)
	f := newChatFixture(e)
	createBoard(f.ada, obj{"title": "Secret", "team_id": f.teamID})
	secretChannel := f.ada.channelNamed("Secret")
	stream := f.bob.mustOpenChatStream()

	f.ada.say(secretChannel, "not for bob")
	f.ada.clientID = "tab-of-ada"
	message := f.ada.say(f.teamChannel, "for bob")

	got := stream.next()
	if got["type"] != "message.created" || got["channel_id"] != f.teamChannel || got["message_id"] != id(message) ||
		got["client_id"] != "tab-of-ada" {
		t.Fatalf("got %v", got)
	}
	stream.expectNoEvent()
	f.outsider.mustOpenChatStream().expectNoEvent()
}

func TestChatStreamReportsEditsDeletesAndReplies(t *testing.T) {
	e := newEnv(t)
	f := newChatFixture(e)
	stream := f.bob.mustOpenChatStream()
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
	e := newEnv(t)
	f := newChatFixture(e)
	stream := f.bob.mustOpenChatStream()

	// Revoke access behind the stream's back, so that no channels.changed reaches it first.
	_, err := e.pool.Exec(t.Context(), `DELETE FROM team_members WHERE user_id = $1`, f.bob.id)
	if err != nil {
		t.Fatal(err)
	}
	f.ada.say(f.teamChannel, "bob is gone")

	stream.expectNoEvent()
}

func TestChatStreamFollowsMembershipChanges(t *testing.T) {
	e := newEnv(t)
	f := newChatFixture(e)
	stream := f.cy.mustOpenChatStream()
	bystander := f.outsider.mustOpenChatStream()

	f.ada.expect(http.StatusCreated, "POST", "/api/teams/"+f.teamID+"/members", obj{"user_id": f.cy.id, "role": "member"})
	if got := stream.next(); got["type"] != "channels.changed" {
		t.Fatalf("got %v", got)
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

func TestChatStreamNeedsLogin(t *testing.T) {
	e := newEnv(t)
	if _, status := e.newClient().openStreamAt("/api/chat/events"); status != http.StatusUnauthorized {
		t.Fatalf("status %d", status)
	}
}
