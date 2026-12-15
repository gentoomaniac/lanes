package api_test

import (
	"bufio"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"
)

const (
	eventWait = 5 * time.Second
	quietWait = 300 * time.Millisecond
)

// eventStream is an open GET /api/boards/{id}/events.
type eventStream struct {
	t      *testing.T
	events chan obj
	closed chan struct{} // closed when the server ends the stream
}

// openStream subscribes to the events of a board and returns once the server reports the
// stream as open. It returns the response status instead when the server refuses the
// subscription.
func (c *client) openStream(boardID string) (*eventStream, int) {
	c.t.Helper()
	return c.openStreamAt("/api/boards/" + boardID + "/events")
}

func (c *client) openStreamAt(path string) (*eventStream, int) {
	c.t.Helper()
	ctx, cancel := context.WithCancel(c.t.Context())
	c.t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, "GET", c.url+path, nil)
	if err != nil {
		c.t.Fatal(err)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, resp.StatusCode
	}
	if got := resp.Header.Get("Content-Type"); got != "text/event-stream" {
		c.t.Fatalf("content type %q", got)
	}
	stream := &eventStream{t: c.t, events: make(chan obj, 64), closed: make(chan struct{})}
	go func() {
		defer resp.Body.Close()
		defer close(stream.closed)
		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
			data, ok := strings.CutPrefix(scanner.Text(), "data: ")
			if !ok {
				continue
			}
			var e obj
			if err := json.Unmarshal([]byte(data), &e); err != nil {
				c.t.Errorf("bad event %q: %v", data, err)
				return
			}
			stream.events <- e
		}
	}()
	return stream, http.StatusOK
}

// mustOpenStream is openStream for subscriptions that must be accepted. The server sends the
// response headers only once it listens for events, so no event can be missed afterwards.
func (c *client) mustOpenStream(boardID string) *eventStream {
	c.t.Helper()
	stream, status := c.openStream(boardID)
	if stream == nil {
		c.t.Fatalf("subscribe to %s: status %d", boardID, status)
	}
	return stream
}

func (s *eventStream) next() obj {
	s.t.Helper()
	select {
	case e := <-s.events:
		return e
	case <-time.After(eventWait):
		s.t.Fatal("no event arrived")
		return nil
	}
}

func (s *eventStream) expectNoEvent() {
	s.t.Helper()
	select {
	case e := <-s.events:
		s.t.Fatalf("unexpected event %v", e)
	case <-time.After(quietWait):
	}
}

func (s *eventStream) expectClosed() {
	s.t.Helper()
	select {
	case <-s.closed:
	case <-time.After(eventWait):
		s.t.Fatal("stream was not closed")
	}
}

// notifyBoard sends an event the way the handlers do, without going through one.
func (e *env) notifyBoard(boardID, eventType string) {
	e.t.Helper()
	payload, err := json.Marshal(obj{"board_id": boardID, "type": eventType})
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.t.Context(), `SELECT pg_notify('board_events', $1)`, string(payload)); err != nil {
		e.t.Fatal(err)
	}
}

func TestStreamDeliversOnlyEventsOfItsBoard(t *testing.T) {
	e := newEnv(t)
	ada := e.register("ada")
	boardID := createBoard(ada, obj{"title": "One"})
	otherID := createBoard(ada, obj{"title": "Two"})
	stream := ada.mustOpenStream(boardID)

	e.notifyBoard(otherID, "card.moved")
	e.notifyBoard(boardID, "card.created")

	if got := stream.next(); got["type"] != "card.created" || got["board_id"] != boardID {
		t.Fatalf("got %v", got)
	}
	stream.expectNoEvent()
}

func TestStreamEndsWhenTheBoardIsDeleted(t *testing.T) {
	e := newEnv(t)
	ada := e.register("ada")
	boardID := createBoard(ada, obj{"title": "Doomed"})
	stream := ada.mustOpenStream(boardID)

	e.notifyBoard(boardID, "board.deleted")

	if got := stream.next(); got["type"] != "board.deleted" {
		t.Fatalf("got %v", got)
	}
	stream.expectClosed()
}

func TestStreamEndsWhenTheSubscriberLosesAccess(t *testing.T) {
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	boardID := createBoard(ada, obj{"title": "Shared"})
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/members", obj{"user_id": bob.id, "role": "member"})
	stream := bob.mustOpenStream(boardID)

	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+boardID+"/members/"+bob.id, nil)

	stream.expectClosed()
	stream.expectNoEvent()
}

func TestAnonymousVisitorsCanFollowPublicBoardsOnly(t *testing.T) {
	e := newEnv(t)
	ada := e.register("ada")
	publicID := createBoard(ada, obj{"title": "Open", "visibility": "public"})
	privateID := createBoard(ada, obj{"title": "Closed"})
	visitor := e.newClient()

	stream := visitor.mustOpenStream(publicID)
	e.notifyBoard(publicID, "card.created")
	stream.next()

	if _, status := visitor.openStream(privateID); status != http.StatusUnauthorized {
		t.Fatalf("anonymous on private board: status %d", status)
	}
	if _, status := e.register("bob").openStream(privateID); status != http.StatusNotFound {
		t.Fatalf("stranger on private board: status %d", status)
	}
}

func TestCardMoveByAnotherUserReachesTheSubscriberWithTheClientID(t *testing.T) {
	e := newEnv(t)
	f := newBoardFixture(e)
	bob := e.register("bob")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/members", obj{"user_id": bob.id, "role": "member"})
	cardID := f.addCard(f.todo, "Ship it")
	stream := bob.mustOpenStream(f.boardID)

	f.owner.clientID = "tab-of-owner"
	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+cardID+"/move", obj{"list_id": f.done, "index": 0})

	got := stream.next()
	want := obj{"board_id": f.boardID, "type": "card.moved", "card_id": cardID, "list_id": f.done, "client_id": "tab-of-owner"}
	if !maps.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	stream.expectNoEvent()
}

func TestChangesToWhatACardShowsEmitEvents(t *testing.T) {
	e := newEnv(t)
	f := newBoardFixture(e)
	cardID := f.addCard(f.todo, "Plan")
	stream := f.owner.mustOpenStream(f.boardID)

	checklist := f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+cardID+"/checklists", obj{"title": "Steps"})
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+cardID+"/comments", obj{"body": "Looks good"})
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+cardID, obj{"title": "Plan B"})
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/checklists/"+id(checklist), nil)

	for _, want := range []string{"card.detail", "card.detail", "card.updated", "card.detail"} {
		if got := stream.next(); got["type"] != want {
			t.Fatalf("got %v, want type %s", got, want)
		}
	}
}

func TestRemovingATeamMemberEndsTheirStreamOnTeamBoards(t *testing.T) {
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	teamID := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+teamID+"/members", obj{"user_id": bob.id, "role": "member"})
	boardID := createBoard(ada, obj{"title": "Sprint", "team_id": teamID, "visibility": "team"})
	stream := bob.mustOpenStream(boardID)

	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+teamID+"/members/"+bob.id, nil)

	stream.expectClosed()
}

func TestStreamsOpenedWhileListenIsDownEndWhenItIsBack(t *testing.T) {
	e := newEnv(t)
	ada := e.register("ada")
	boardID := createBoard(ada, obj{"title": "Flaky"})
	before := ada.mustOpenStream(boardID)

	_, err := e.pool.Exec(t.Context(),
		`SELECT pg_terminate_backend(pid) FROM pg_stat_activity
		 WHERE datname = current_database() AND query LIKE 'LISTEN %'`)
	if err != nil {
		t.Fatal(err)
	}
	before.expectClosed()

	during := ada.mustOpenStream(boardID) // LISTEN is still down: the listener backs off first
	during.expectClosed()
}
