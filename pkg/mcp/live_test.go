package mcp_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	lanesmcp "github.com/gentoomaniac/lanes/pkg/mcp"
)

// liveSession is the client of a `lanes mcp` server (over the in-memory transport): it records
// the updates it is told and how its subscribe requests ended, the way the documented observer
// does.
type liveSession struct {
	*toolSession
	live *lanesmcp.LiveToken
	// server is the server's side of the session, which a test may close.
	server *mcp.ServerSession
	// isLegacy is a session of a protocol before 2026-07-28, where Subscribe reports its error.
	isLegacy bool

	mu      sync.Mutex
	updates []string
	// ended are the errors of the subscriptions/listen requests that ended, by the URI they asked for.
	ended map[string]error
}

// legacyVersions limits a server to protocols with resources/subscribe.
var legacyVersions = []string{"2025-11-25"}

func (s *stack) connectLiveToken(token string, versions []string) *liveSession {
	s.t.Helper()
	ls := &liveSession{ended: map[string]error{}, isLegacy: versions != nil}
	// What ends the live updates ends the session, which the client sees.
	server, live := lanesmcp.NewStdioServer(s.t.Context(), lanesmcp.NewClient(s.url, token), versions, func() { ls.server.Close() })
	ls.live = live
	serverSide, clientSide := mcp.NewInMemoryTransports()
	var err error
	if ls.server, err = server.Connect(s.t.Context(), serverSide, nil); err != nil {
		s.t.Fatal(err)
	}
	client := ls.newClient()
	session, err := client.Connect(s.t.Context(), clientSide, nil)
	if err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(func() { session.Close() })
	ls.toolSession = &toolSession{t: s.t, session: session}
	return ls
}

// newClient is a client that records the updates it is told and how its listens end, the way
// the documented observer does.
func (ls *liveSession) newClient() *mcp.Client {
	client := mcp.NewClient(&mcp.Implementation{Name: "test"}, &mcp.ClientOptions{
		ResourceUpdatedHandler: func(_ context.Context, req *mcp.ResourceUpdatedNotificationRequest) {
			ls.mu.Lock()
			defer ls.mu.Unlock()
			ls.updates = append(ls.updates, req.Params.URI)
		},
	})
	client.AddSendingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			result, err := next(ctx, method, req)
			if params, ok := req.GetParams().(*mcp.SubscriptionsListenParams); ok && method == "subscriptions/listen" && ctx.Err() == nil {
				if err == nil {
					err = errors.New("the listen ended with a result")
				}
				ls.mu.Lock()
				for _, uri := range params.Notifications.ResourceSubscriptions {
					ls.ended[uri] = err
				}
				ls.mu.Unlock()
			}
			return result, err
		}
	})
	return client
}

func (p *person) connectLive() *liveSession { return p.stack.connectLiveToken(p.token, nil) }

// takeUpdate removes and reports one update of the URI, if it has arrived.
func (ls *liveSession) takeUpdate(uri string) bool {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	i := slices.Index(ls.updates, uri)
	if i < 0 {
		return false
	}
	ls.updates = slices.Delete(ls.updates, i, i+1)
	return true
}

func (ls *liveSession) expectUpdate(uri string) {
	ls.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ls.takeUpdate(uri) {
		if time.Now().After(deadline) {
			ls.t.Fatalf("no update for %s", uri)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// expectQuiet checks that nothing is told for a while, and returns what was.
func (ls *liveSession) quiet() []string {
	time.Sleep(500 * time.Millisecond)
	ls.mu.Lock()
	defer ls.mu.Unlock()
	return slices.Clone(ls.updates)
}

// expectEnded waits for the live updates to end for the reason, and for the client to see the
// session end.
func (ls *liveSession) expectEnded(reason error) {
	ls.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for ls.live.Failed() == nil {
		if time.Now().After(deadline) {
			ls.t.Fatalf("the live updates did not end, want %v", reason)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := ls.live.Failed(); got != reason {
		ls.t.Fatalf("the live updates ended with %v, want %v", got, reason)
	}
	done := make(chan error, 1)
	go func() { done <- ls.session.Wait() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		ls.t.Fatal("the client did not see the session end")
	}
}

func (ls *liveSession) clear() {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	ls.updates = nil
}

// trySubscribe subscribes and returns the refusal, or nil once the catch-up update arrived (and
// is taken). Over the 2026-07-28 protocol the refusal is only seen as the end of the listen.
func (ls *liveSession) trySubscribe(uri string) error {
	ls.t.Helper()
	ls.mu.Lock()
	_, hadEnded := ls.ended[uri]
	delete(ls.ended, uri)
	ls.mu.Unlock()
	if hadEnded {
		// The client forgets an ended listen a moment after it ended; until then Subscribe does nothing.
		time.Sleep(200 * time.Millisecond)
	}
	if err := ls.session.Subscribe(ls.t.Context(), &mcp.SubscribeParams{URI: uri}); err != nil {
		return err
	}
	deadline := time.Now().Add(10 * time.Second)
	for !ls.takeUpdate(uri) {
		ls.mu.Lock()
		err, hasEnded := ls.ended[uri]
		ls.mu.Unlock()
		if hasEnded {
			return err
		}
		if time.Now().After(deadline) {
			ls.t.Fatalf("subscribe %s: no update and no end", uri)
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil
}

// reason is an error without the name of the method it came from, which differs between a read
// and a subscription.
func reason(err error) string {
	_, after, _ := strings.Cut(err.Error(), `": `)
	return after
}

func (ls *liveSession) subscribe(uris ...string) {
	ls.t.Helper()
	for _, uri := range uris {
		if err := ls.trySubscribe(uri); err != nil {
			ls.t.Fatalf("subscribe %s: %v", uri, err)
		}
	}
}

func (ls *liveSession) unsubscribe(uri string) error {
	return ls.session.Unsubscribe(ls.t.Context(), &mcp.UnsubscribeParams{URI: uri})
}

func (ls *liveSession) held() int {
	subscriptions, _ := ls.live.Held()
	return subscriptions
}

func eventuallyHolds(t *testing.T, ls *liveSession, want int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for ls.held() != want {
		if time.Now().After(deadline) {
			t.Fatalf("the feed holds %d subscriptions, want %d", ls.held(), want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSubscribersAreToldWhatChangesAndNothingElse(t *testing.T) {
	for name, versions := range map[string][]string{"2026-07-28": nil, "older protocol": legacyVersions} {
		t.Run(name, func(t *testing.T) {
			s := newStack(t)
			ada, bob := s.register("ada"), s.register("bob")
			editor := ada.connect()
			boardID, cardID := sampleBoard(editor)
			otherCardID := str(editor.call("create_card", obj{"board": boardID, "list": "To do", "title": "Another"}), "id")
			editor.call("add_to_inbox", obj{"title": "note"})

			live := s.connectLiveToken(ada.token, versions)
			boardURI, cardURI := "lanes://board/"+boardID, "lanes://card/"+cardID
			live.subscribe(boardURI, cardURI, "lanes://inbox", "lanes://boards", "lanes://notifications")

			editor.call("update_card", obj{"card_id": cardID, "title": "Ship it now"})
			live.expectUpdate(boardURI)
			live.expectUpdate(cardURI)
			live.quiet() // a change may be told in two windows
			live.clear()
			editor.call("update_card", obj{"card_id": otherCardID, "title": "Another one"})
			live.expectUpdate(boardURI)
			// The board may be told twice, the card is not about this change at all.
			if got := live.quiet(); slices.Contains(got, cardURI) || slices.Contains(got, "lanes://inbox") {
				t.Errorf("updates %v for a change that is not about a subscribed resource", got)
			}
			live.clear()

			editor.call("add_comment", obj{"card_id": cardID, "body": "hello"})
			live.expectUpdate(cardURI)
			live.expectUpdate(boardURI)

			editor.call("add_to_inbox", obj{"title": "another note"})
			live.expectUpdate("lanes://inbox")

			editor.call("create_board", obj{"title": "New"})
			live.expectUpdate("lanes://boards")

			otherBoard := str(bob.connect().call("create_board", obj{"title": "Bob's", "visibility": "members"}), "id")
			bob.session("POST", "/api/boards/"+otherBoard+"/members", obj{"user_id": ada.id, "role": "editor"})
			live.expectUpdate("lanes://notifications")
			live.expectUpdate("lanes://boards")
		})
	}
}

// The flushes are held while the burst happens, so that the test does not depend on how fast the
// changes are made against the window: everything in a window is one update.
func TestUpdatesAreCoalescedAndOnlyOnePerResourceComesOut(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	editor := ada.connect()
	boardID, cardID := sampleBoard(editor)
	live := s.connectLiveToken(ada.token, nil)
	boardURI := "lanes://board/" + boardID
	live.subscribe(boardURI)

	release := sync.OnceFunc(live.live.HoldFlushes())
	t.Cleanup(release)
	before := live.live.Dispatched()
	for i := range 8 {
		editor.call("add_comment", obj{"card_id": cardID, "body": strings.Repeat("c", i+1)})
	}
	deadline := time.Now().Add(10 * time.Second)
	for live.live.Dispatched() < before+8 {
		if time.Now().After(deadline) {
			t.Fatalf("only %d of the 8 events arrived", live.live.Dispatched()-before)
		}
		time.Sleep(10 * time.Millisecond)
	}
	release()

	live.expectUpdate(boardURI)
	if got := live.quiet(); len(got) != 0 {
		t.Errorf("%v after the one update for 8 changes", got)
	}
}

func TestSubscribingIsARead(t *testing.T) {
	s := newStack(t)
	ada, bob := s.register("ada"), s.register("bob")
	boardID, cardID := sampleBoard(ada.connect())
	const unknownID = "00000000-0000-4000-8000-000000000000"
	bobLive := s.connectLiveToken(bob.token, nil)

	// What bob may not read answers like what does not exist, byte for byte, as for a read.
	want := reason(bobLive.missing("lanes://board/" + unknownID))
	for _, uri := range []string{"lanes://board/" + boardID, "lanes://card/" + cardID, "lanes://card/" + unknownID, "lanes://board/ZZZ", "lanes://card/ZZZ-1"} {
		for name, versions := range map[string][]string{"new protocol": nil, "old protocol": legacyVersions} {
			live := s.connectLiveToken(bob.token, versions)
			err := live.trySubscribe(uri)
			if err == nil || !isNotFound(err) {
				t.Errorf("%s, subscribe %s: %v, want not found", name, uri, err)
				continue
			}
			if got := reason(err); got != want {
				t.Errorf("%s, subscribe %s: %q, want the answer of an unknown board: %q", name, uri, got, want)
			}
		}
	}
	if n := bobLive.held(); n != 0 {
		t.Errorf("a refused subscription is held: %d", n)
	}
	if _, streams := bobLive.live.Held(); streams != 0 {
		t.Errorf("a refused subscription opened %d streams", streams)
	}
}

func TestSubscribingToURIsThatNameNothingIsNotFound(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	boardID, cardID := sampleBoard(ada.connect())
	for name, versions := range map[string][]string{"new protocol": nil, "old protocol": legacyVersions} {
		live := s.connectLiveToken(ada.token, versions)
		for _, uri := range urisThatNameNothing(boardID, cardID) {
			if uri == "" {
				continue // the client refuses it before it is sent
			}
			if err := live.trySubscribe(uri); err == nil || !isNotFound(err) {
				t.Errorf("%s, subscribe %q: %v, want the not-found answer", name, uri, err)
			}
		}
		if n := live.held(); n != 0 {
			t.Errorf("%s: %d subscriptions held", name, n)
		}
	}
}

func TestALostBoardEndsTheSubscriptionsWithOneLastUpdate(t *testing.T) {
	s := newStack(t)
	ada, bob := s.register("ada"), s.register("bob")
	editor := ada.connect()
	boardID, cardID := sampleBoard(editor)
	ada.session("POST", "/api/boards/"+boardID+"/members", obj{"user_id": bob.id, "role": "editor"})
	live := s.connectLiveToken(bob.token, nil)
	boardURI, cardURI := "lanes://board/"+boardID, "lanes://card/"+cardID
	live.subscribe(boardURI, cardURI)

	ada.session("DELETE", "/api/boards/"+boardID+"/members/"+bob.id, nil)

	live.expectUpdate(boardURI)
	live.expectUpdate(cardURI)
	eventuallyHolds(t, live, 0)
	for _, uri := range []string{boardURI, cardURI} {
		if err := live.missing(uri); !isNotFound(err) {
			t.Errorf("after the loss, %s: %v", uri, err)
		}
		if err := live.unsubscribe(uri); err != nil {
			t.Errorf("unsubscribing the ended %s: %v", uri, err)
		}
	}
	if got := live.quiet(); len(got) != 0 {
		t.Errorf("more updates after the last one: %v", got)
	}
}

func TestADeletedBoardAndADeletedCardEndTheirSubscriptions(t *testing.T) {
	s := newStack(t)
	ada, bob := s.register("ada"), s.register("bob")
	editor := ada.connect()
	boardID, cardID := sampleBoard(editor)
	otherBoardID := str(editor.call("create_board", obj{"title": "Doomed", "visibility": "members"}), "id")
	for _, id := range []string{boardID, otherBoardID} {
		ada.session("POST", "/api/boards/"+id+"/members", obj{"user_id": bob.id, "role": "editor"})
	}
	live := s.connectLiveToken(bob.token, nil)
	cardURI, doomedURI := "lanes://card/"+cardID, "lanes://board/"+otherBoardID
	live.subscribe(cardURI, doomedURI)

	editor.call("update_card", obj{"card_id": cardID, "archived": true}) // only archived cards can be deleted
	live.expectUpdate(cardURI)
	ada.session("DELETE", "/api/cards/"+cardID, nil)
	live.expectUpdate(cardURI)
	eventuallyHolds(t, live, 1)
	if err := live.missing(cardURI); !isNotFound(err) {
		t.Errorf("deleted card: %v", err)
	}

	ada.session("DELETE", "/api/boards/"+otherBoardID, nil)
	live.expectUpdate(doomedURI)
	eventuallyHolds(t, live, 0)
	if err := live.missing(doomedURI); !isNotFound(err) {
		t.Errorf("deleted board: %v", err)
	}
}

func TestAnEventOfABoardTheSubscriberCannotReadNeverReachesItsFeed(t *testing.T) {
	s := newStack(t)
	ada, bob := s.register("ada"), s.register("bob")
	adaTools, bobTools := ada.connect(), bob.connect()
	secret, _ := sampleBoard(adaTools)
	own := str(bobTools.call("create_board", obj{"title": "Mine", "visibility": "members"}), "id")
	live := s.connectLiveToken(bob.token, nil)
	live.subscribe("lanes://board/"+own, "lanes://notifications")
	before := live.live.Dispatched()

	adaTools.call("create_list", obj{"board": secret, "title": "More"})
	adaTools.call("add_to_inbox", obj{"title": "private"})
	if got := live.quiet(); len(got) != 0 {
		t.Errorf("updates %v for changes of ada's", got)
	}
	if got := live.live.Dispatched(); got != before {
		t.Errorf("%d frames reached bob's feed for changes of ada's", got-before)
	}
}

// A board named with capital letters in the URI is the same board: its updates arrive.
func TestABoardSubscribedWithCapitalLettersStillGetsItsUpdates(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	editor := ada.connect()
	boardID, _ := sampleBoard(editor)
	live := s.connectLiveToken(ada.token, nil)
	uri := "lanes://board/" + strings.ToUpper(boardID)
	live.subscribe(uri)

	editor.call("create_list", obj{"board": boardID, "title": "Later"})

	live.expectUpdate(uri)
}

func TestAReadTokenSubscribesButStillCannotWrite(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	editor := ada.connect()
	boardID, _ := sampleBoard(editor)
	readToken := str(ada.session("POST", "/api/me/tokens", obj{"name": "ro", "scope": "read"}), "token")
	live := s.connectLiveToken(readToken, nil)
	boardURI := "lanes://board/" + boardID
	live.subscribe(boardURI)

	editor.call("create_list", obj{"board": boardID, "title": "Later"})
	live.expectUpdate(boardURI)
	if failure := live.fails("create_list", obj{"board": boardID, "title": "Nope"}); !strings.Contains(failure, "read scope") {
		t.Errorf("a write with a read token: %q", failure)
	}
}

func TestABotSubscribesToWhatItCanReadOnly(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	editor := ada.connect()
	own, _ := sampleBoard(editor)
	other := str(editor.call("create_board", obj{"title": "Not for the bot", "visibility": "members"}), "id")
	bot := ada.session("POST", "/api/bots", obj{"name": "Helper"})
	ada.session("POST", "/api/boards/"+own+"/members", obj{"user_id": str(bot, "id"), "role": "editor"})
	botToken := str(ada.session("POST", "/api/bots/"+str(bot, "id")+"/tokens", obj{"name": "ci"}), "token")
	live := s.connectLiveToken(botToken, nil)

	live.subscribe("lanes://board/" + own)
	if err := live.trySubscribe("lanes://board/" + other); err == nil || !isNotFound(err) {
		t.Errorf("a board the bot is not on: %v", err)
	}
	if err := live.trySubscribe("lanes://inbox"); err == nil || !strings.Contains(err.Error(), "bots cannot") || isNotFound(err) {
		t.Errorf("the bot's inbox: %v, want the API's refusal", err)
	}
}

func TestTheInboxResourceNeedsAnInbox(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	live := s.connectLiveToken(ada.token, nil)

	err := live.trySubscribe("lanes://inbox")
	if err == nil || !strings.Contains(err.Error(), "add a card to it first") {
		t.Errorf("subscribing to an inbox that does not exist yet: %v", err)
	}
	ada.connect().call("add_to_inbox", obj{"title": "first"})
	live.subscribe("lanes://inbox")
}

func TestACardMovedOutOfTheInboxIsFollowedToItsBoard(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	editor := ada.connect()
	boardID, _ := sampleBoard(editor)
	inboxCard := str(editor.call("add_to_inbox", obj{"title": "to be sorted"}), "id")
	live := s.connectLiveToken(ada.token, nil)
	cardURI := "lanes://card/" + inboxCard
	live.subscribe(cardURI)

	editor.call("move_from_inbox", obj{"card_id": inboxCard, "board": boardID, "list": "To do"})
	live.expectUpdate(cardURI) // the inbox says the card is deleted: read it again
	live.expectUpdate(cardURI) // and once it is followed to where it lives now, for the gap
	eventuallyHolds(t, live, 1)

	editor.call("update_card", obj{"card_id": inboxCard, "title": "sorted"})
	live.expectUpdate(cardURI)
	if _, streams := live.live.Held(); streams != 1 {
		t.Errorf("%d streams, want the one of the new board", streams)
	}
}

func TestARevokedTokenEndsEverythingAndTheSession(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	editor := ada.connect()
	boardID, _ := sampleBoard(editor)
	created := ada.session("POST", "/api/me/tokens", obj{"name": "short-lived"})
	live := s.connectLiveToken(str(created, "token"), nil)
	live.subscribe("lanes://board/"+boardID, "lanes://notifications")

	ada.session("DELETE", "/api/me/tokens/"+str(created, "id"), nil)

	live.expectEnded(lanesmcp.ErrTokenInvalid)
	eventuallyHolds(t, live, 0)
	if _, streams := live.live.Held(); streams != 0 {
		t.Errorf("%d streams are left", streams)
	}
}

func TestAnExpiredTokenIsFoundByTheRevalidation(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	editor := ada.connect()
	boardID, _ := sampleBoard(editor)
	created := ada.session("POST", "/api/me/tokens", obj{"name": "expiring", "expires_in_days": 1})
	live := s.connectLiveToken(str(created, "token"), nil)
	boardURI := "lanes://board/" + boardID
	live.subscribe(boardURI)

	if _, err := s.pool.Exec(t.Context(), `UPDATE api_tokens SET expires_at = now() - interval '1 minute' WHERE id = $1`, str(created, "id")); err != nil {
		t.Fatal(err)
	}

	live.expectEnded(lanesmcp.ErrTokenInvalid)
	eventuallyHolds(t, live, 0)
}

func TestADeactivatedUserLosesTheFeed(t *testing.T) {
	s := newStack(t)
	admin, ada := s.register("admin"), s.register("ada")
	live := s.connectLiveToken(ada.token, nil)
	live.subscribe("lanes://notifications")

	admin.session("PATCH", "/api/admin/users/"+ada.id, obj{"deactivated": true})

	live.expectEnded(lanesmcp.ErrTokenInvalid)
	eventuallyHolds(t, live, 0)
}

func TestADatabaseThatFailsEndsTheFeedAfterTwoChecks(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	live := s.connectLiveToken(ada.token, nil)
	live.subscribe("lanes://notifications")

	s.pool.Close()

	live.expectEnded(lanesmcp.ErrTokenUnchecked)
	eventuallyHolds(t, live, 0)
}

// Two processes of two people, one API: nothing of one reaches the other.
func TestTwoPeopleSubscribedToTheSameURIsOnlyHearOfTheirOwn(t *testing.T) {
	s := newStack(t)
	twoPeopleHearOfTheirOwn(t, s, func(token string) *liveSession { return s.connectLiveToken(token, nil) })
}

// The same two people on one /mcp/live of one server.
func TestTwoPeopleOnTheLiveEndpointOnlyHearOfTheirOwn(t *testing.T) {
	s := newStack(t)
	twoPeopleHearOfTheirOwn(t, s, s.connectLiveHTTP)
}

func twoPeopleHearOfTheirOwn(t *testing.T, s *stack, connect func(token string) *liveSession) {
	ada, bob := s.register("ada"), s.register("bob")
	adaTools, bobTools := ada.connect(), bob.connect()
	adaLive, bobLive := connect(ada.token), connect(bob.token)
	adaTools.call("add_to_inbox", obj{"title": "ada's first"})
	bobTools.call("add_to_inbox", obj{"title": "bob's first"})
	for _, live := range []*liveSession{adaLive, bobLive} {
		live.subscribe("lanes://inbox", "lanes://boards", "lanes://notifications")
	}
	heard := map[*liveSession]string{}
	both := func(want string, who ...*liveSession) {
		t.Helper()
		for _, live := range who {
			live.expectUpdate(want)
			heard[live] = want
		}
	}
	// checkQuiet: nothing but a repeat of what was just heard (a change may be told in two
	// windows) comes to either person.
	checkQuiet := func(who ...*liveSession) {
		t.Helper()
		for _, live := range who {
			got := slices.DeleteFunc(live.quiet(), func(uri string) bool { return uri == heard[live] })
			if len(got) != 0 {
				t.Errorf("updates %v that are not for this person", got)
			}
			live.clear()
			delete(heard, live)
		}
	}

	adaTools.call("add_to_inbox", obj{"title": "ada's second"})
	both("lanes://inbox", adaLive)
	checkQuiet(adaLive, bobLive)

	adaBoard := str(adaTools.call("create_board", obj{"title": "Ada only", "visibility": "members"}), "id")
	both("lanes://boards", adaLive)
	checkQuiet(adaLive, bobLive)

	ada.session("POST", "/api/boards/"+adaBoard+"/members", obj{"user_id": bob.id, "role": "editor"})
	both("lanes://boards", adaLive, bobLive)
	both("lanes://notifications", bobLive)
	checkQuiet(adaLive, bobLive)

	bobTools.call("add_to_inbox", obj{"title": "bob's second"})
	both("lanes://inbox", bobLive)
	checkQuiet(adaLive, bobLive)

	// On the board they now share, both hear of it.
	adaLive.subscribe("lanes://board/" + adaBoard)
	bobLive.subscribe("lanes://board/" + adaBoard)
	adaTools.call("create_list", obj{"board": adaBoard, "title": "Shared"})
	both("lanes://board/"+adaBoard, adaLive, bobLive)
}
