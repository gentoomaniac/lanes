package api_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/config"
)

func (c *client) typeIn(channelID string, body any) int {
	c.t.Helper()
	return c.do("POST", "/api/chat/channels/"+channelID+"/typing", body, nil)
}

func TestTypingReachesTheReadersOfTheChannelButNotTheTyper(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	secret := createBoard(f.ada, obj{"title": "Secret"})
	f.ada.expect(http.StatusCreated, "POST", "/api/boards/"+secret+"/members", obj{"user_id": f.cy.id, "role": "viewer"})
	bobs := f.bob.mustOpenStream("")
	adasTabs := []*eventStream{f.ada.mustOpenStream(""), f.ada.mustOpenStream("")}
	outsiders := f.outsider.mustOpenStream("")
	cys := f.cy.mustOpenStream("")

	f.ada.clientID = "tab-of-ada"
	if status := f.ada.typeIn(f.teamChannel, nil); status != http.StatusNoContent {
		t.Fatalf("typing: %d", status)
	}
	got := bobs.next()
	if got["type"] != "typing" || got["channel_id"] != f.teamChannel || got["user_id"] != f.ada.id || got["parent_id"] != nil || got["client_id"] != "tab-of-ada" {
		t.Fatalf("got %v", got)
	}
	// Not the typer (in none of their tabs), nobody outside the team, and not a member of other channels.
	for _, stream := range append(adasTabs, outsiders, cys) {
		stream.expectNoEvent()
	}

	// Viewers read the channel, so they see it, in a thread too.
	secretChannel := f.ada.channelNamed("Secret")
	thread := id(f.ada.say(secretChannel, "question"))
	cys.next()
	f.ada.typeIn(secretChannel, obj{"parent_id": thread})
	if got := cys.next(); got["type"] != "typing" || got["parent_id"] != thread || got["channel_id"] != secretChannel {
		t.Errorf("viewer got %v", got)
	}
	bobs.expectNoEvent()
}

func TestTypingNeedsWriteAccessAndAThread(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	secret := createBoard(f.ada, obj{"title": "Secret"})
	f.ada.expect(http.StatusCreated, "POST", "/api/boards/"+secret+"/members", obj{"user_id": f.cy.id, "role": "viewer"})
	secretChannel := f.ada.channelNamed("Secret")
	other := id(f.ada.say(f.teamChannel, "elsewhere"))

	cases := []struct {
		name   string
		who    *client
		target string
		body   any
		want   int
	}{
		{"viewer", f.cy, secretChannel, nil, http.StatusForbidden},
		{"outsider", f.outsider, f.teamChannel, nil, http.StatusNotFound},
		{"logged out", e.newClient(), f.teamChannel, nil, http.StatusUnauthorized},
		{"not an id", f.bob, f.teamChannel, obj{"parent_id": "nope"}, http.StatusBadRequest},
		{"a thread of another channel", f.ada, secretChannel, obj{"parent_id": other}, http.StatusBadRequest},
		{"member", f.bob, f.teamChannel, obj{"parent_id": other}, http.StatusNoContent},
	}
	for _, c := range cases {
		if got := c.who.typeIn(c.target, c.body); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}

func TestTypingRepeatsInOnePlaceAreDroppedAndCostNoBudget(t *testing.T) {
	t.Parallel()
	lim := api.DefaultLimits()
	lim.TypingInterval = time.Hour
	e := newEnv(t, withConfig(config.Config{RegistrationMode: config.RegistrationOpen, MaxUploadMB: 1}), withLimits(lim))
	f := newChatFixture(e)
	secret := createBoard(f.ada, obj{"title": "Secret"})
	f.ada.expect(http.StatusCreated, "POST", "/api/boards/"+secret+"/members", obj{"user_id": f.bob.id, "role": "editor"})
	secretChannel := f.ada.channelNamed("Secret")
	adas := f.ada.mustOpenStream("")

	for range 5 {
		if status := f.bob.typeIn(f.teamChannel, nil); status != http.StatusNoContent {
			t.Fatalf("typing: %d", status)
		}
	}
	adas.next()
	// The repeats were answered and dropped without using up the user's budget over all places,
	// so another channel still has its allowance.
	f.bob.typeIn(secretChannel, nil)
	if got := adas.next(); got["channel_id"] != secretChannel {
		t.Errorf("got %v", got)
	}
	adas.expectNoEvent()
}

func TestTypingIsAnnouncedAgainAfterTheInterval(t *testing.T) {
	t.Parallel()
	lim := api.DefaultLimits()
	lim.TypingInterval = 600 * time.Millisecond
	e := newEnv(t, withConfig(config.Config{RegistrationMode: config.RegistrationOpen, MaxUploadMB: 1}), withLimits(lim))
	f := newChatFixture(e)
	adas := f.ada.mustOpenStream("")

	f.bob.typeIn(f.teamChannel, nil)
	adas.next()
	time.Sleep(lim.TypingInterval) // the interval has to pass for real: the server reads the clock
	f.bob.typeIn(f.teamChannel, nil)
	if got := adas.next(); got["type"] != "typing" || got["channel_id"] != f.teamChannel {
		t.Errorf("after the interval: %v", got)
	}
}

func TestTypingInAThreadHasItsOwnAllowance(t *testing.T) {
	t.Parallel()
	lim := api.DefaultLimits()
	lim.TypingInterval = time.Hour
	e := newEnv(t, withConfig(config.Config{RegistrationMode: config.RegistrationOpen, MaxUploadMB: 1}), withLimits(lim))
	f := newChatFixture(e)
	thread := id(f.ada.say(f.teamChannel, "question"))
	adas := f.ada.mustOpenStream("")

	f.bob.typeIn(f.teamChannel, nil)
	if got := adas.next(); got["parent_id"] != nil {
		t.Fatalf("channel: %v", got)
	}
	f.bob.typeIn(f.teamChannel, obj{"parent_id": thread})
	if got := adas.next(); got["parent_id"] != thread {
		t.Fatalf("thread: %v", got)
	}
	// A repeat in either place is dropped, whatever the case of the id.
	f.bob.typeIn(f.teamChannel, obj{"parent_id": strings.ToUpper(thread)})
	f.bob.typeIn(f.teamChannel, nil)
	adas.expectNoEvent()
}

func TestTypingOverManyThreadsIsLimitedPerUser(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	var threads []string
	for range 5 {
		threads = append(threads, id(f.ada.say(f.teamChannel, "question")))
	}
	adas := f.ada.mustOpenStream("")

	for _, thread := range threads {
		if status := f.bob.typeIn(f.teamChannel, obj{"parent_id": thread}); status != http.StatusNoContent {
			t.Fatalf("typing: %d", status)
		}
	}
	// Only the budget of the user got through, however many places they used.
	adas.next()
	adas.next()
	adas.expectNoEvent()
}

func TestTypingStopsReachingSomeoneWhoLostAccessBehindTheStream(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	bobs := f.bob.mustOpenStream("")

	// No channels.changed reaches the stream, like in the test of the message events.
	if _, err := e.pool.Exec(t.Context(), `DELETE FROM team_members WHERE user_id = $1`, f.bob.id); err != nil {
		t.Fatal(err)
	}
	f.ada.typeIn(f.teamChannel, nil)
	bobs.expectNoEvent()
}
