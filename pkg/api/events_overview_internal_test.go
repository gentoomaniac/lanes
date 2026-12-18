package api

import (
	"context"
	"fmt"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

// hint sends a hint to the user and lets the hub resolve it, which needs no database for a named user.
func hint(h *hub, userID string, typ eventType) {
	h.publish(event{Type: typ, Audience: &overviewAudience{UserIDs: []string{userID}}})
	h.resolveHints(context.Background(), nil, nil)
}

func knownBoards(ids ...string) map[string]bool {
	known := map[string]bool{}
	for _, id := range ids {
		known[id] = true
	}
	return known
}

func TestOverviewHearsOnlyOfKnownBoardsAndItsOwnHints(t *testing.T) {
	t.Parallel()
	h := newHub()
	sub, _ := h.subscribe("ada", "", "", "", overviewCards)
	h.setOverviewKnown(sub, knownBoards("mine"))

	for _, foreign := range []eventType{eventCardMoved, eventListUpdated, eventMembersChanged, eventBoardUpdated, eventBoardDeleted} {
		h.publish(event{BoardID: "foreign", Type: foreign})
	}
	hint(h, "bob", eventOverviewChanged)
	if isDirty, isStale := h.takeOverviewFlags(sub); isDirty || isStale {
		t.Fatalf("foreign events set the flags: dirty %v, stale %v", isDirty, isStale)
	}

	h.publish(event{BoardID: "mine", Type: eventCardMoved})
	if isDirty, isStale := h.takeOverviewFlags(sub); !isDirty || isStale {
		t.Fatalf("a card event of a known board: dirty %v, stale %v; want dirty only", isDirty, isStale)
	}
	h.publish(event{BoardID: "mine", Type: eventMembersChanged})
	// The board may be one the user lost, so no frame for it until what they know is loaded again.
	if isDirty, isStale := h.takeOverviewFlags(sub); isDirty || !isStale || !h.takeBoardCauses(sub) {
		t.Fatalf("an access event of a known board: dirty %v, stale %v; want stale, with its cause kept", isDirty, isStale)
	}
	hint(h, "ada", eventOverviewChanged)
	if isDirty, isStale := h.takeOverviewFlags(sub); isDirty || !isStale {
		t.Fatalf("a hint: dirty %v, stale %v; want stale only", isDirty, isStale)
	}
}

func TestOverviewTopicsTakeOnlyTheirOwnEvents(t *testing.T) {
	t.Parallel()
	h := newHub()
	boards, _ := h.subscribe("ada", "", "", "", overviewBoards)
	cards, _ := h.subscribe("ada", "", "", "", overviewCards)
	for _, sub := range []*subscriber{boards, cards} {
		h.setOverviewKnown(sub, knownBoards("mine"))
	}

	h.publish(event{BoardID: "mine", Type: eventCardMoved})

	if isDirty, _ := h.takeOverviewFlags(boards); isDirty {
		t.Fatal("the boards topic reacted to a card event")
	}
	if isDirty, _ := h.takeOverviewFlags(cards); !isDirty {
		t.Fatal("the cards topic did not react to a card event")
	}
}

func TestOverviewIndexFollowsWhatTheStreamKnows(t *testing.T) {
	t.Parallel()
	h := newHub()
	sub, _ := h.subscribe("ada", "", "", "", overviewBoards)

	h.setOverviewKnown(sub, knownBoards("a", "b"))
	if len(h.byKnown["a"]) != 1 || len(h.byKnown["b"]) != 1 {
		t.Fatal("the stream is not indexed by the boards it knows")
	}
	if !h.setOverviewKnown(sub, knownBoards("b", "c")) || h.setOverviewKnown(sub, knownBoards("b", "c")) {
		t.Fatal("a changed set is reported once")
	}
	if len(h.byKnown["a"]) != 0 || len(h.byKnown["c"]) != 1 {
		t.Fatal("the index did not follow the new set")
	}

	h.unsubscribe(sub)
	if len(h.byKnown) != 0 {
		t.Fatalf("a stream that is gone is still indexed: %v", h.byKnown)
	}
}

// A stream the hub dropped while it was loading what it knows must not come back into the index.
func TestDroppedStreamIsNotIndexedByWhatItKnows(t *testing.T) {
	t.Parallel()
	h := newHub()
	sub, _ := h.subscribe("ada", "", "", "", overviewBoards)

	h.revokeUser("ada")
	h.setOverviewKnown(sub, knownBoards("a"))
	h.suspendOverview(sub)

	if len(h.byKnown) != 0 {
		t.Fatalf("a dropped stream is indexed: %v", h.byKnown)
	}
}

func TestSuspendedOverviewIgnoresEverything(t *testing.T) {
	t.Parallel()
	h := newHub()
	sub, _ := h.subscribe("ada", "", "", "", overviewBoards)
	h.setOverviewKnown(sub, knownBoards("mine"))

	h.suspendOverview(sub)
	h.publish(event{BoardID: "mine", Type: eventBoardUpdated})
	hint(h, "ada", eventOverviewChanged)

	if isDirty, isStale := h.takeOverviewFlags(sub); isDirty || isStale || len(h.byKnown) != 0 {
		t.Fatalf("a suspended stream follows: dirty %v, stale %v, index %v", isDirty, isStale, h.byKnown)
	}
}

func TestPendingHintsAreDeduplicatedAndBounded(t *testing.T) {
	t.Parallel()
	h := newHub()
	sub, _ := h.subscribe("ada", "", "", "", overviewBoards)
	h.setOverviewKnown(sub, knownBoards("mine"))
	team := func(id string) event {
		return event{Type: eventTeamChanged, Audience: &overviewAudience{TeamID: id}}
	}

	for range 5 {
		h.publish(team("t1"))
	}
	if len(h.hints) != 1 {
		t.Fatalf("%d pending hints for one hint sent five times", len(h.hints))
	}

	for i := range 2 * maxPendingHints {
		h.publish(team(fmt.Sprint("t", i)))
	}
	if h.hints != nil || !h.areHintsLost {
		t.Fatalf("pending hints are not bounded: %d, lost %v", len(h.hints), h.areHintsLost)
	}
	// What was lost is made up for by telling every overview stream to load again, without asking
	// the database; a frame comes only if its own set of boards changed.
	h.resolveHints(context.Background(), nil, nil)
	if isDirty, isStale := h.takeOverviewFlags(sub); isDirty || !isStale || h.areHintsLost {
		t.Fatalf("after the overflow: dirty %v, stale %v, lost %v; want stale only", isDirty, isStale, h.areHintsLost)
	}
}

func TestHintThatCannotBeResolvedMarksEveryOverview(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	h := newHub()
	sub, _ := h.subscribe("ada", "", "", "", overviewCards)
	h.setOverviewKnown(sub, knownBoards("mine"))
	h.publish(event{Type: eventOverviewChanged, Audience: &overviewAudience{TeamID: "00000000-0000-0000-0000-000000000001"}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	h.resolveHints(ctx, pool, nil)

	if isDirty, isStale := h.takeOverviewFlags(sub); isDirty || !isStale {
		t.Fatalf("a failed resolve: dirty %v, stale %v; want stale only", isDirty, isStale)
	}
}

// A card event of a board that the next load of known does not have any more is no reason for a frame.
func TestRevokedBoardIsNoCauseForAFrame(t *testing.T) {
	t.Parallel()
	h := newHub()
	sub, _ := h.subscribe("ada", "", "", "", overviewCards)
	h.setOverviewKnown(sub, knownBoards("gone", "kept"))

	h.publish(event{BoardID: "gone", Type: eventCardMoved})
	h.setOverviewKnown(sub, knownBoards("kept"))
	if isDirty, _ := h.takeOverviewFlags(sub); isDirty {
		t.Fatal("the revoked board still makes the stream dirty")
	}

	h.publish(event{BoardID: "kept", Type: eventCardMoved})
	h.publish(event{BoardID: "kept", Type: eventCardMoved})
	if isDirty, _ := h.takeOverviewFlags(sub); !isDirty {
		t.Fatal("a known board does not")
	}
}

// However many boards had events, revoking them all leaves no cause: nothing is remembered as "any".
func TestManyRevokedBoardsLeaveNoCauseForAFrame(t *testing.T) {
	t.Parallel()
	h := newHub()
	sub, _ := h.subscribe("ada", "", "", "", overviewCards)
	known := map[string]bool{}
	for i := range 100 {
		known[fmt.Sprint("b", i)] = true
	}
	h.setOverviewKnown(sub, known)

	for id := range known {
		h.publish(event{BoardID: id, Type: eventCardMoved})
	}
	h.setOverviewKnown(sub, map[string]bool{})

	if isDirty, _ := h.takeOverviewFlags(sub); isDirty {
		t.Fatal("revoked boards still make the stream dirty")
	}
}

// A hint for users who have no overview stream here is not kept, so that it cannot fill the cap.
func TestHintsForUsersWithoutAStreamAreNotKept(t *testing.T) {
	t.Parallel()
	h := newHub()
	sub, _ := h.subscribe("ada", "", "", "", overviewCards)
	h.setOverviewKnown(sub, knownBoards("mine"))

	h.publish(event{Type: eventOverviewChanged, Audience: &overviewAudience{UserIDs: []string{"bob", "cy"}}})
	if len(h.hints) != 0 {
		t.Fatalf("%d hints kept for users without a stream", len(h.hints))
	}
	h.publish(event{Type: eventOverviewChanged, Audience: &overviewAudience{UserIDs: []string{"bob", "ada"}}})
	for _, hint := range h.hints {
		if len(hint.Audience.UserIDs) != 1 || hint.Audience.UserIDs[0] != "ada" {
			t.Fatalf("kept the audience %v, want only ada", hint.Audience.UserIDs)
		}
	}
}

func TestStreamsWithoutATopicAreNotOverviews(t *testing.T) {
	t.Parallel()
	h := newHub()
	plain, _ := h.subscribe("ada", "", "", "", overviewNone)

	h.publish(event{BoardID: "board", Type: eventBoardUpdated})
	hint(h, "ada", eventOverviewChanged)

	if plain.overview != nil {
		t.Fatal("a stream without a topic has an overview")
	}
}
