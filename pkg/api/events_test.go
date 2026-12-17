package api_test

import (
	"bufio"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	eventWait = 5 * time.Second
	quietWait = 300 * time.Millisecond

	// settleClientPrefix starts the client_id of every settle event; no stream shows such an
	// event to a test.
	settleClientPrefix = "settle-"
)

var settleCounter atomic.Int64

// eventStream is an open GET /api/me/events.
type eventStream struct {
	t      *testing.T
	events chan obj
	closed chan struct{} // closed when the server ends the stream
	// settled is closed when the stream has dropped everything sent before it was opened, see
	// mustOpenStream. Nil for a stream that is not settled.
	settled chan struct{}
	// settleToken is the client_id of the settle event that ends the settling.
	settleToken string
	// syncs gets the token of every settle event the stream shows, see sync.
	syncs chan string
	// disconnect closes the stream from the client side, like a browser leaving the page.
	disconnect context.CancelFunc
	// owner is the client the stream belongs to.
	owner *client
}

// openStream subscribes to the client's events, and to those of the board unless boardID is
// empty, and returns once the server reports the stream as open. It returns the response
// status instead when the server refuses the subscription. The stream is not settled: that is
// for mustOpenStream.
func (c *client) openStream(boardID string) (*eventStream, int) {
	c.t.Helper()
	return c.subscribe(boardID, "", false)
}

// subscribe opens the stream with the board and the overview topic, either may be empty.
func (c *client) subscribe(boardID, overview string, settle bool) (*eventStream, int) {
	c.t.Helper()
	query := url.Values{}
	if boardID != "" {
		query.Set("board", boardID)
	}
	if overview != "" {
		query.Set("overview", overview)
	}
	path := "/api/me/events"
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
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
	stream := &eventStream{t: c.t, events: make(chan obj, 64), closed: make(chan struct{}), syncs: make(chan string, 256), disconnect: cancel, owner: c}
	settling := settle
	if settle {
		stream.settled = make(chan struct{})
		stream.settleToken = settleClientPrefix + strconv.FormatInt(settleCounter.Add(1), 10)
	}
	go func() {
		defer resp.Body.Close()
		defer close(stream.closed)
		scanner := bufio.NewScanner(resp.Body)
		name := ""
		for scanner.Scan() {
			if value, ok := strings.CutPrefix(scanner.Text(), "event: "); ok {
				name = value
				continue
			}
			data, ok := strings.CutPrefix(scanner.Text(), "data: ")
			if !ok {
				continue
			}
			var e obj
			if err := json.Unmarshal([]byte(data), &e); err != nil {
				c.t.Errorf("bad event %q: %v", data, err)
				return
			}
			// Every board event names its board, every notification frame carries the entry.
			wantName := "chat"
			switch {
			case e["type"] == "access.revoked":
				wantName = "access"
			case e["topic"] != nil:
				wantName = "overview"
			case e["board_id"] != nil:
				wantName = "board"
			case e["notification"] != nil:
				wantName = "notification"
			}
			if name != wantName {
				c.t.Errorf("event %v sent as %q, want %q", e, name, wantName)
			}
			if id, _ := e["client_id"].(string); strings.HasPrefix(id, settleClientPrefix) {
				select {
				case stream.syncs <- id:
				default:
				}
				// Settle events of other streams reach this one too.
				if id == stream.settleToken && settling {
					settling = false
					close(stream.settled)
				}
				continue
			}
			if settling {
				if e["type"] != "access.revoked" {
					continue // sent before the stream was opened
				}
				// The stream ends right after this frame: nothing more to wait for.
				settling = false
				close(stream.settled)
			}
			stream.events <- e
		}
	}()
	return stream, http.StatusOK
}

// mustOpenStream is openStream for subscriptions that must be accepted. It returns a settled
// stream: it shows only events sent after the call.
//
// The server sends the response headers only once it listens for events, so no event can be
// missed after that, but one sent just before (the test's own setup writes) may still be on its
// way from Postgres and arrive on the new stream. So the stream settles first: the helper sends
// an event of its own through the real NOTIFY path and drops every frame up to it. Postgres
// delivers notifications in commit order on the server's one listening connection, so by then
// everything written before the call has been delivered. A stream that is revoked meanwhile
// still shows its access.revoked frame, and one that is closed settles too.
//
// Settle events carry a unique client_id and are never shown to any stream, so they do not
// disturb other streams of the test. Do not use sleeps for this.
func (c *client) mustOpenStream(boardID string) *eventStream {
	c.t.Helper()
	return c.mustOpenSettled(boardID, "")
}

// mustOpenSettled is mustOpenStream for a stream that follows a board, an overview topic or both.
func (c *client) mustOpenSettled(boardID, overview string) *eventStream {
	c.t.Helper()
	stream, status := c.subscribe(boardID, overview, true)
	if stream == nil {
		c.t.Fatalf("subscribe to board %q, overview %q: status %d", boardID, overview, status)
	}
	var channel string
	var payload obj
	if boardID != "" {
		// A board event, so that revoked access ends the stream here, as for any other event.
		channel = "board_events"
		payload = obj{"board_id": boardID, "type": "settled", "client_id": stream.settleToken}
	} else {
		channel = "chat_events"
		payload = obj{"type": "channels.changed", "user_id": c.id, "client_id": stream.settleToken}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		c.t.Fatal(err)
	}
	if _, err := c.pool.Exec(c.t.Context(), `SELECT pg_notify($1, $2)`, channel, string(body)); err != nil {
		c.t.Fatal(err)
	}
	select {
	case <-stream.settled:
	case <-stream.closed:
	case <-time.After(eventWait):
		c.t.Fatal("stream did not settle")
	}
	return stream
}

// sync returns once the server has delivered everything sent before the call: Postgres delivers
// notifications in commit order, so by the time a chat event of the user comes out of the stream,
// the hub has handled every board event committed before it, and the stream has written every
// frame those caused. The settle event is never shown to a test.
func (s *eventStream) sync() {
	s.t.Helper()
	token := settleClientPrefix + "sync-" + strconv.FormatInt(settleCounter.Add(1), 10)
	for len(s.syncs) > 0 {
		<-s.syncs
	}
	body, err := json.Marshal(obj{"type": "channels.changed", "user_id": s.owner.id, "client_id": token})
	if err != nil {
		s.t.Fatal(err)
	}
	if _, err := s.owner.pool.Exec(s.t.Context(), `SELECT pg_notify('chat_events', $1)`, string(body)); err != nil {
		s.t.Fatal(err)
	}
	for {
		select {
		case got := <-s.syncs:
			if got == token {
				return
			}
		case <-s.closed:
			return
		case <-time.After(eventWait):
			s.t.Fatal("stream did not sync")
		}
	}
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

// expectAccessRevoked reads the one frame a stream sends when its subscriber lost access, then
// checks that the stream ended and nothing else came.
func (s *eventStream) expectAccessRevoked(boardID string) {
	s.t.Helper()
	if e := s.next(); e["type"] != "access.revoked" || e["board_id"] != boardID {
		s.t.Fatalf("got %v, want access.revoked for %s", e, boardID)
	}
	s.expectClosed()
	s.expectNoEvent()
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
	t.Parallel()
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
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	boardID := createBoard(ada, obj{"title": "Doomed"})
	ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"archived": true})
	stream := ada.mustOpenStream(boardID)

	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+boardID, nil)

	// The board is gone when the event arrives, so the access check ends the stream first.
	stream.expectAccessRevoked(boardID)
}

func TestBoardDeletedIsNotSentToWhoLostAccessUnnoticed(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	boardID := createBoard(ada, obj{"title": "Shared"})
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/members", obj{"user_id": bob.id, "role": "editor"})
	stream := bob.mustOpenStream(boardID)

	// Behind the stream's back, as if the notice of the change had been missed.
	if _, err := e.pool.Exec(t.Context(), `DELETE FROM board_members WHERE user_id = $1`, bob.id); err != nil {
		t.Fatal(err)
	}
	e.notifyBoard(boardID, "board.deleted")

	stream.expectAccessRevoked(boardID)
}

func TestStreamEndsWhenTheSubscriberLosesAccess(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	boardID := createBoard(ada, obj{"title": "Shared"})
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/members", obj{"user_id": bob.id, "role": "editor"})
	stream := bob.mustOpenStream(boardID)

	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+boardID+"/members/"+bob.id, nil)

	stream.expectAccessRevoked(boardID)
}

func TestARemovedMembersStreamGetsNoFurtherUpdates(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	boardID := createBoard(ada, obj{"title": "Shared"})
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/members", obj{"user_id": bob.id, "role": "editor"})
	stream := bob.mustOpenStream(boardID)

	// Behind the stream's back, so that the next ordinary event is what finds out.
	if _, err := e.pool.Exec(t.Context(), `DELETE FROM board_members WHERE user_id = $1`, bob.id); err != nil {
		t.Fatal(err)
	}
	e.notifyBoard(boardID, "card.updated")
	e.notifyBoard(boardID, "list.created")

	stream.expectAccessRevoked(boardID)
}

func TestStreamsNeedALoginEvenForWorldBoards(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	publicID := createBoard(f.ada, obj{"title": "Open", "visibility": "world", "owner_team_id": f.teamID})
	privateID := createBoard(f.ada, obj{"title": "Closed"})
	visitor := e.newClient()

	// Visitors read world boards but get no live updates: they reload.
	for _, boardID := range []string{publicID, privateID, ""} {
		if _, status := visitor.openStream(boardID); status != http.StatusUnauthorized {
			t.Fatalf("anonymous on board %q: status %d", boardID, status)
		}
	}
	// A logged-in stranger follows a world board read-only: board events, no chat.
	stream := f.outsider.mustOpenStream(publicID)
	f.ada.say(f.ada.channelNamed("Open"), "members only")
	e.notifyBoard(publicID, "card.created")
	if got := stream.next(); got["type"] != "card.created" {
		t.Fatalf("got %v", got)
	}
	stream.expectNoEvent()
	if _, status := f.outsider.openStream(privateID); status != http.StatusNotFound {
		t.Fatalf("stranger on private board: status %d", status)
	}
	if _, status := f.ada.openStream("not-a-uuid"); status != http.StatusNotFound {
		t.Fatalf("malformed board id: status %d", status)
	}
}

func TestStreamCarriesChatAndBoardEvents(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	stream := f.bob.mustOpenStream(f.teamBoard)

	message := f.ada.say(f.teamChannel, "hello")
	e.notifyBoard(f.teamBoard, "card.created")

	if got := stream.next(); got["type"] != "message.created" || got["message_id"] != id(message) {
		t.Fatalf("got %v, want the chat message", got)
	}
	if got := stream.next(); got["type"] != "card.created" || got["board_id"] != f.teamBoard {
		t.Fatalf("got %v, want the board event", got)
	}
	stream.expectNoEvent()
}

// A tab that switches boards closes its stream and opens one for the new board.
func TestSwitchingBoardsFollowsTheNewBoardOnly(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	first := createBoard(ada, obj{"title": "One"})
	second := createBoard(ada, obj{"title": "Two"})
	old := ada.mustOpenStream(first)

	old.disconnect()
	old.expectClosed()
	stream := ada.mustOpenStream(second)
	e.notifyBoard(first, "card.created")
	e.notifyBoard(second, "card.moved")

	if got := stream.next(); got["type"] != "card.moved" || got["board_id"] != second {
		t.Fatalf("got %v", got)
	}
	stream.expectNoEvent()
}

func TestCardMoveByAnotherUserReachesTheSubscriberWithTheClientID(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	bob := e.register("bob")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/members", obj{"user_id": bob.id, "role": "editor"})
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
	t.Parallel()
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
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	teamID := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+teamID+"/members", obj{"user_id": bob.id, "role": "member"})
	boardID := createBoard(ada, obj{"title": "Sprint", "owner_team_id": teamID})
	stream := bob.mustOpenStream(boardID)

	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+teamID+"/members/"+bob.id, nil)

	stream.expectAccessRevoked(boardID)
}

func TestStreamsOpenedWhileListenIsDownEndWhenItIsBack(t *testing.T) {
	t.Parallel()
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
