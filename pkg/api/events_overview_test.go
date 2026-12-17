package api_test

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/config"
)

// flushControl gives a test the flushes of the overview streams of one server: they happen
// when the test says so, never on a timer, so that nothing in these tests waits for a window.
type flushControl struct {
	// ticks gets the channel of each stream, in the order the streams open.
	ticks chan chan time.Time
	// loads counts, by user, the loads of what an overview stream knows: its only query.
	mu    sync.Mutex
	loads map[string]int
	// hintTick fires the resolving of the hints a server received; resolves counts its queries.
	hintTick chan time.Time
	resolves int
}

func newFlushControl() *flushControl {
	return &flushControl{ticks: make(chan chan time.Time, 16), loads: map[string]int{}, hintTick: make(chan time.Time)}
}

// loadsOf is how many times the user's overview streams loaded what they know so far.
func (f *flushControl) loadsOf(c *client) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.loads[c.id]
}

func (f *flushControl) option() envOption {
	return withOptions(func(o *api.Options) {
		o.OverviewQueried = func(userID string) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.loads[userID]++
		}
		o.OverviewHintTicks = func() <-chan time.Time { return f.hintTick }
		o.OverviewResolved = func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.resolves++
		}
		o.OverviewTicks = func() <-chan time.Time {
			tick := make(chan time.Time)
			f.ticks <- tick
			return tick
		}
	})
}

// resolveHints makes the server resolve the hints it has received. The second tick is taken only
// after the first resolve is done.
func (f *flushControl) resolveHints() {
	f.hintTick <- time.Now()
	f.hintTick <- time.Now()
}

// overviewStream is a stream with an overview topic whose flushes the test controls.
type overviewStream struct {
	*eventStream
	topic   string
	tick    chan time.Time
	flushes *flushControl
}

// openOverview opens the client's stream with the topic and returns it with nothing pending: what
// the test did before is flushed and its frames are dropped.
func (f *flushControl) openOverview(c *client, topic string) *overviewStream {
	c.t.Helper()
	stream := c.mustOpenSettled("", topic)
	s := &overviewStream{eventStream: stream, topic: topic, tick: <-f.ticks, flushes: f}
	s.expectFrames(-1)
	return s
}

// takeOverviewFrames returns the overview frames that have arrived and drops everything else
// the stream carries, which is the user's chat and notifications. Each frame must be exactly
// {"topic": ...}: no id, no title, no event type.
func (s *eventStream) takeOverviewFrames() (frames []obj) {
	for {
		select {
		case frame := <-s.events:
			if frame["topic"] == nil {
				continue
			}
			if len(frame) != 1 && !(len(frame) == 2 && frame["suspended"] == true) {
				s.t.Fatalf("frame %v, want only the topic", frame)
			}
			frames = append(frames, frame)
		default:
			return frames
		}
	}
}

// expectFrames runs one flush after the hub has queued what the test did and checks how many
// frames it made. A negative count only drops them.
func (s *overviewStream) expectFrames(want int) {
	s.t.Helper()
	s.sync() // the hub has seen every event sent before
	s.flushes.resolveHints()
	s.tick <- time.Now()
	s.sync() // the flush is done and its frames have arrived
	got := len(s.takeOverviewFrames())
	if want >= 0 && got != want {
		s.t.Fatalf("%d frames, want %d", got, want)
	}
}

// overviewFixture is Ada, who changes things, and Bob, who watches the topic.
type overviewFixture struct {
	e        *env
	flushes  *flushControl
	ada, bob *client
	// cara has an overview stream too but nothing to do with what Ada and Bob do.
	cara *client
}

func newOverviewFixture(t *testing.T, options ...envOption) overviewFixture {
	flushes := newFlushControl()
	e := newEnv(t, append([]envOption{flushes.option()}, options...)...)
	return overviewFixture{e: e, flushes: flushes, ada: e.register("ada"), bob: e.register("bob"), cara: e.register("cara")}
}

// sharedBoard is a board of Ada that Bob is a viewer of.
func (f overviewFixture) sharedBoard() string {
	boardID := createBoard(f.ada, obj{"title": "Shared"})
	f.ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/members", obj{"user_id": f.bob.id, "role": "viewer"})
	return boardID
}

func TestOverviewStreamNeedsAKnownTopic(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	if _, status := ada.subscribe("", "everything", false); status != http.StatusBadRequest {
		t.Fatalf("status %d for an unknown topic, want 400", status)
	}
}

func TestOverviewStreamFlushesOnItsOwnSchedule(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, bob := e.register("ada"), e.register("bob")
	boardID := createBoard(ada, obj{"title": "Shared"})
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/members", obj{"user_id": bob.id, "role": "viewer"})
	stream := bob.mustOpenSettled("", "boards")

	ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"title": "Renamed"})

	for {
		select {
		case frame := <-stream.events:
			if frame["topic"] == nil {
				continue // chat or a notification
			}
			if len(frame) != 1 || frame["topic"] != "boards" {
				t.Fatalf("got %v", frame)
			}
			return
		case <-time.After(eventWait):
			t.Fatal("no frame from the stream's own timer")
		}
	}
}

func TestBoardsTopicFramesWhatChangesOnABoardOfTheUser(t *testing.T) {
	t.Parallel()
	f := newOverviewFixture(t)
	boardID := f.sharedBoard()
	list := createList(f.ada, boardID, "To do")
	stream := f.flushes.openOverview(f.bob, "boards")

	f.ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"title": "Renamed"})
	stream.expectFrames(1)
	f.ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"archived": true})
	stream.expectFrames(1)
	f.ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"archived": false})
	stream.expectFrames(1)
	// What happens inside a board is not on the boards page.
	card := createCard(f.ada, list, "A card")
	f.ada.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"title": "Changed"})
	createList(f.ada, boardID, "Done")
	stream.expectFrames(0)
	f.ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"archived": true})
	stream.expectFrames(1)
	f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+boardID, nil)
	stream.expectFrames(1)
}

func TestCardsTopicFramesCardsListsAndRoles(t *testing.T) {
	t.Parallel()
	f := newOverviewFixture(t)
	boardID := f.sharedBoard()
	todo, done := createList(f.ada, boardID, "To do"), createList(f.ada, boardID, "Done")
	stream := f.flushes.openOverview(f.bob, "cards")

	card := createCard(f.ada, todo, "A card")
	stream.expectFrames(1)
	f.ada.expect(http.StatusOK, "POST", "/api/cards/"+card+"/move", obj{"list_id": done, "index": 0})
	stream.expectFrames(1)
	f.ada.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "Hello"})
	stream.expectFrames(1)
	f.ada.expect(http.StatusOK, "PATCH", "/api/lists/"+done, obj{"title": "Finished"})
	stream.expectFrames(1)
	f.ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"title": "Renamed"})
	stream.expectFrames(1)
	f.ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID+"/members/"+f.bob.id, obj{"role": "editor"})
	stream.expectFrames(1)
}

func TestOverviewFramesCoverEveryWayToGainABoard(t *testing.T) {
	t.Parallel()
	for name, gain := range map[string]func(f overviewFixture) (boardID string){
		"a member is added to the board": func(f overviewFixture) string {
			return f.sharedBoard()
		},
		"a team is added to the board": func(f overviewFixture) string {
			team := id(f.ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Guests"}))
			f.ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": f.bob.id, "role": "member"})
			boardID := createBoard(f.ada, obj{"title": "Roadmap"})
			f.ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/teams", obj{"team_id": team, "role": "viewer"})
			return boardID
		},
		"the user is added to a team that owns boards": func(f overviewFixture) string {
			team := id(f.ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
			boardID := createBoard(f.ada, obj{"title": "Roadmap", "owner_team_id": team})
			f.ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": f.bob.id, "role": "member"})
			return boardID
		},
		"the board is transferred to the user": func(f overviewFixture) string {
			boardID := createBoard(f.ada, obj{"title": "Roadmap"})
			f.ada.expect(http.StatusOK, "POST", "/api/boards/"+boardID+"/transfer", obj{"user_id": f.bob.id})
			return boardID
		},
		"a board is created for the user's team": func(f overviewFixture) string {
			team := id(f.ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
			f.ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": f.bob.id, "role": "member"})
			return createBoard(f.ada, obj{"title": "Roadmap", "owner_team_id": team})
		},
	} {
		for _, topic := range []string{"boards", "cards"} {
			t.Run(name+", "+topic, func(t *testing.T) {
				t.Parallel()
				f := newOverviewFixture(t)
				stream := f.flushes.openOverview(f.bob, topic)
				unrelated := f.flushes.openOverview(f.cara, topic)
				loadsBefore := f.flushes.loadsOf(f.cara)

				boardID := gain(f)
				stream.expectFrames(1)
				// The hint is for the one who gains: nobody else's stream hears of it.
				unrelated.expectFrames(0)
				if got := f.flushes.loadsOf(f.cara); got != loadsBefore {
					t.Fatalf("an unrelated stream loaded %d times", got-loadsBefore)
				}

				// The board is known now, so what happens to it is a frame.
				f.ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"title": "Renamed"})
				stream.expectFrames(1)
			})
		}
	}
}

func TestBoardsTopicFollowsARecentlyViewedBoard(t *testing.T) {
	t.Parallel()
	f := newOverviewFixture(t)
	boardID := createBoard(f.ada, obj{"title": "Open to all", "visibility": "instance"})
	list := createList(f.ada, boardID, "To do")
	f.bob.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)
	boards := f.flushes.openOverview(f.bob, "boards")
	cards := f.flushes.openOverview(f.bob, "cards")

	// The board shows in the row of recently viewed boards, so each rename is a frame, the second
	// one too, but a card on it is not on the page.
	f.ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"title": "Renamed"})
	boards.expectFrames(1)
	f.ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"title": "Renamed again"})
	boards.expectFrames(1)
	createCard(f.ada, list, "A card")
	boards.expectFrames(0)
	// The cards page lists member boards only.
	cards.expectFrames(0)

	// The board stops being readable, and becomes readable again.
	f.ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"visibility": "members"})
	boards.expectFrames(1)
	f.ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"visibility": "instance"})
	boards.expectFrames(1)
}

func TestOverviewStaysSilentForBoardsOfOthers(t *testing.T) {
	t.Parallel()
	f := newOverviewFixture(t)
	own := createBoard(f.bob, obj{"title": "Mine"})
	foreign := createBoard(f.ada, obj{"title": "Private"})
	boards := f.flushes.openOverview(f.bob, "boards")
	cards := f.flushes.openOverview(f.bob, "cards")

	for _, typ := range []string{
		"board.created", "board.updated", "board.deleted", "members.changed",
		"list.created", "list.updated", "list.moved", "list.deleted",
		"card.created", "card.updated", "card.moved", "card.deleted", "card.detail", "card.links",
	} {
		f.e.notifyBoard(foreign, typ)
	}
	boards.expectFrames(0)
	cards.expectFrames(0)

	// Silence is not a dead stream: an event of their own board is the first frame.
	f.bob.expect(http.StatusOK, "PATCH", "/api/boards/"+own, obj{"title": "Renamed"})
	boards.expectFrames(1)
	cards.expectFrames(1)
}

func TestOverviewFramesTellOnceThatAccessWasLost(t *testing.T) {
	t.Parallel()
	for name, lose := range map[string]func(f overviewFixture, boardID string){
		"the member is removed": func(f overviewFixture, boardID string) {
			f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+boardID+"/members/"+f.bob.id, nil)
		},
		"the board is deleted": func(f overviewFixture, boardID string) {
			f.ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"archived": true})
			f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+boardID, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newOverviewFixture(t)
			boardID := f.sharedBoard()
			stream := f.flushes.openOverview(f.bob, "boards")

			lose(f, boardID)
			stream.expectFrames(1)

			f.e.notifyBoard(boardID, "board.updated")
			f.e.notifyBoard(boardID, "members.changed")
			stream.expectFrames(0)
		})
	}

	t.Run("the member's team is removed", func(t *testing.T) {
		t.Parallel()
		f := newOverviewFixture(t)
		boardID := createBoard(f.ada, obj{"title": "Roadmap"})
		team := id(f.ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Guests"}))
		f.ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": f.bob.id, "role": "member"})
		f.ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/teams", obj{"team_id": team, "role": "viewer"})
		stream := f.flushes.openOverview(f.bob, "cards")

		f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+boardID+"/teams/"+team, nil)
		stream.expectFrames(1)

		f.e.notifyBoard(boardID, "card.updated")
		stream.expectFrames(0)
	})
}

// notifyForeignBoards sends n events of the type for boards that do not exist.
func (e *env) notifyForeignBoards(typ string, n int) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.t.Context(),
		`SELECT pg_notify('board_events', json_build_object('board_id', gen_random_uuid(), 'type', $1::text)::text)
		 FROM generate_series(1, $2)`, typ, n); err != nil {
		e.t.Fatal(err)
	}
}

// Events of boards a stream does not know never reach it: no flag, no query, no frame, whatever
// their number and type.
func TestForeignBurstCostsAnUnrelatedStreamNothing(t *testing.T) {
	t.Parallel()
	f := newOverviewFixture(t)
	own := createBoard(f.bob, obj{"title": "Mine"})
	stream := f.flushes.openOverview(f.bob, "cards")
	loadsBefore := f.flushes.loadsOf(f.bob)

	for _, typ := range []string{"members.changed", "board.updated", "board.deleted", "card.moved"} {
		f.e.notifyForeignBoards(typ, 2500)
	}
	stream.expectFrames(0)
	if got := f.flushes.loadsOf(f.bob); got != loadsBefore {
		t.Fatalf("a foreign burst made %d loads", got-loadsBefore)
	}

	// The stream is alive and knows its own board.
	f.bob.expect(http.StatusOK, "PATCH", "/api/boards/"+own, obj{"title": "Renamed"})
	stream.expectFrames(1)
}

func TestBurstOfEventsIsOneFrameAndKeepsTheStream(t *testing.T) {
	t.Parallel()
	f := newOverviewFixture(t)
	boardID := f.sharedBoard()
	stream := f.flushes.openOverview(f.bob, "cards")
	loadsBefore := f.flushes.loadsOf(f.bob)

	if _, err := f.e.pool.Exec(t.Context(),
		`SELECT pg_notify('board_events', json_build_object('board_id', $1::text, 'type', 'card.moved', 'card_id', gen_random_uuid())::text)
		 FROM generate_series(1, 100)`, boardID); err != nil {
		t.Fatal(err)
	}
	stream.expectFrames(1)
	if got := f.flushes.loadsOf(f.bob); got != loadsBefore {
		t.Fatalf("card events made %d loads, want none", got-loadsBefore)
	}

	f.ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"title": "Renamed"})
	stream.expectFrames(1)
}

// Hints that name a team are resolved against the database only where an overview stream could be
// one of its members, and all of a window's hints with one query.
func TestHintsAreResolvedOnlyWhereTheyCanMatterAndTogether(t *testing.T) {
	t.Parallel()
	f := newOverviewFixture(t)
	team := id(f.ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	f.ada.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": f.bob.id, "role": "member"})
	resolves := func() int {
		f.flushes.mu.Lock()
		defer f.flushes.mu.Unlock()
		return f.flushes.resolves
	}

	// No overview stream on this server: nothing to resolve for, so no query.
	chat := f.ada.mustOpenStream("")
	createBoard(f.ada, obj{"title": "First", "owner_team_id": team})
	chat.sync()
	f.flushes.resolveHints()
	if got := resolves(); got != 0 {
		t.Fatalf("%d resolve queries without an overview stream", got)
	}

	// One with a member of the team: two hints of one window are one query.
	stream := f.flushes.openOverview(f.bob, "boards")
	before := resolves()
	createBoard(f.ada, obj{"title": "Second", "owner_team_id": team})
	createBoard(f.ada, obj{"title": "Third", "owner_team_id": team})
	stream.expectFrames(1)
	if got := resolves() - before; got != 1 {
		t.Fatalf("%d resolve queries for two hints, want 1", got)
	}
}

// A visit in another tab changes the visitor's recent boards, and nobody else's.
func TestVisitHintsOnlyTheVisitor(t *testing.T) {
	t.Parallel()
	f := newOverviewFixture(t)
	boardID := createBoard(f.ada, obj{"title": "Open to all", "visibility": "instance"})
	visitorBoards := f.flushes.openOverview(f.bob, "boards")
	visitorCards := f.flushes.openOverview(f.bob, "cards")
	other := f.flushes.openOverview(f.cara, "boards")
	loadsBefore := f.flushes.loadsOf(f.cara)

	f.bob.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)

	visitorBoards.expectFrames(1) // the row of recent boards is on this page
	visitorCards.expectFrames(0)  // nothing of the cards page changed
	other.expectFrames(0)
	if got := f.flushes.loadsOf(f.cara); got != loadsBefore {
		t.Fatalf("somebody else's visit made %d loads on an unrelated stream", got-loadsBefore)
	}
}

// A user who knows more boards than the cap is not followed; the stream says so once.
func TestOverviewOverTheCapIsSuspended(t *testing.T) {
	t.Parallel()
	f := newOverviewFixture(t, withOptions(func(o *api.Options) { o.OverviewKnownCap = 2 }))
	f.sharedBoard()
	f.sharedBoard()
	f.sharedBoard()

	stream, _ := f.bob.subscribe("", "boards", false) // not settled: the suspension is the first frame

	select {
	case frame := <-stream.events:
		if frame["topic"] != "boards" || frame["suspended"] != true {
			t.Fatalf("frame %v, want the suspension", frame)
		}
	case <-time.After(eventWait):
		t.Fatal("no suspended frame")
	}
	// Nothing is followed now, whatever happens to the boards.
	boardID := f.sharedBoard()
	f.ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"title": "Renamed"})
	stream.sync()
	if frames := stream.takeOverviewFrames(); len(frames) != 0 {
		t.Fatalf("frames %v after the suspension", frames)
	}
}

func TestMetricsCountOverviewFramesAndReloads(t *testing.T) {
	t.Parallel()
	flushes := newFlushControl()
	e := newEnv(t, flushes.option(),
		withConfig(config.Config{MetricsToken: "s3cret", MaxUploadMB: 1, RegistrationMode: config.RegistrationOpen}))
	ada, bob := e.register("ada"), e.register("bob")
	boardID := createBoard(ada, obj{"title": "Shared"})
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/members", obj{"user_id": bob.id, "role": "viewer"})
	stream := flushes.openOverview(bob, "cards")

	ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"title": "Renamed"})
	stream.expectFrames(1)

	_, body := scrape(t, e, "Bearer s3cret")
	for _, series := range []string{`lanes_overview_frames_total{topic="cards"} 1`, `lanes_overview_reloads_total{topic="cards"}`} {
		if !strings.Contains(body, series) {
			t.Errorf("no %q in the exposition: %s", series, body)
		}
	}
}
