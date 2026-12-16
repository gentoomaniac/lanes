package api_test

import (
	"net/http"
	"testing"
)

// vetoAtCommit makes the commit of every row of table with the body "veto" fail: the check is a
// deferred constraint trigger, so Postgres rejects the transaction after all its statements ran.
func (e *env) vetoAtCommit(table string) {
	e.t.Helper()
	_, err := e.pool.Exec(e.t.Context(), `
		CREATE FUNCTION veto_`+table+`() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.body = 'veto' THEN RAISE EXCEPTION 'vetoed'; END IF;
			RETURN NULL;
		END $$;
		CREATE CONSTRAINT TRIGGER veto_`+table+` AFTER INSERT ON `+table+`
			DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION veto_`+table+`()`)
	if err != nil {
		e.t.Fatal(err)
	}
}

func TestBoardEventIsSentOnlyIfTheChangeCommits(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.vetoAtCommit("comments")
	f := newBoardFixture(e)
	cardID := f.addCard(f.todo, "Plan")
	stream := f.owner.mustOpenStream(f.boardID)

	f.owner.expectStatus(http.StatusInternalServerError, "POST", "/api/cards/"+cardID+"/comments", obj{"body": "veto"})
	stream.expectNoEvent()

	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+cardID+"/comments", obj{"body": "fine"})
	if got := stream.next(); got["type"] != "card.detail" {
		t.Fatalf("got %v", got)
	}
}

func TestChatEventIsSentOnlyIfTheMessageCommits(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.vetoAtCommit("chat_messages")
	f := newChatFixture(e)
	stream := f.bob.mustOpenStream("")

	f.ada.expectStatus(http.StatusInternalServerError, "POST", "/api/chat/channels/"+f.teamChannel+"/messages", obj{"body": "veto"})
	stream.expectNoEvent()

	f.ada.say(f.teamChannel, "fine")
	if got := stream.next(); got["type"] != "message.created" {
		t.Fatalf("got %v", got)
	}
}
