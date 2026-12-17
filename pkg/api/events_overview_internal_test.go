package api

import (
	"context"
	"testing"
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
	sub, _ := h.subscribe("ada", "", "", overviewCards)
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
	if isDirty, isStale := h.takeOverviewFlags(sub); !isDirty || !isStale {
		t.Fatalf("an access event of a known board: dirty %v, stale %v; want both", isDirty, isStale)
	}
	hint(h, "ada", eventOverviewChanged)
	if isDirty, isStale := h.takeOverviewFlags(sub); isDirty || !isStale {
		t.Fatalf("a hint: dirty %v, stale %v; want stale only", isDirty, isStale)
	}
}

func TestOverviewTopicsTakeOnlyTheirOwnEvents(t *testing.T) {
	t.Parallel()
	h := newHub()
	boards, _ := h.subscribe("ada", "", "", overviewBoards)
	cards, _ := h.subscribe("ada", "", "", overviewCards)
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
	sub, _ := h.subscribe("ada", "", "", overviewBoards)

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
	sub, _ := h.subscribe("ada", "", "", overviewBoards)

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
	sub, _ := h.subscribe("ada", "", "", overviewBoards)
	h.setOverviewKnown(sub, knownBoards("mine"))

	h.suspendOverview(sub)
	h.publish(event{BoardID: "mine", Type: eventBoardUpdated})
	hint(h, "ada", eventOverviewChanged)

	if isDirty, isStale := h.takeOverviewFlags(sub); isDirty || isStale || len(h.byKnown) != 0 {
		t.Fatalf("a suspended stream follows: dirty %v, stale %v, index %v", isDirty, isStale, h.byKnown)
	}
}

func TestStreamsWithoutATopicAreNotOverviews(t *testing.T) {
	t.Parallel()
	h := newHub()
	plain, _ := h.subscribe("ada", "", "", overviewNone)

	h.publish(event{BoardID: "board", Type: eventBoardUpdated})
	hint(h, "ada", eventOverviewChanged)

	if plain.overview != nil {
		t.Fatal("a stream without a topic has an overview")
	}
}
