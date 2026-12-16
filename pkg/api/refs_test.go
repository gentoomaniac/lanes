package api_test

import (
	"fmt"
	"net/http"
	"testing"
)

// refsFixture is a board of Ada's in each visibility, each with one card, plus people who relate
// to them in different ways: Bob is an editor of the private board, Eve has no role anywhere, and
// a visitor is not logged in.
type refsFixture struct {
	e                        *env
	ada, bob, eve, visitor   *client
	private, instance, world refsBoard
}

type refsBoard struct {
	id, slug, cardID string
}

func newRefsFixture(t *testing.T) refsFixture {
	e := newEnv(t)
	f := refsFixture{e: e, ada: e.register("ada"), bob: e.register("bob"), eve: e.register("eve"), visitor: e.newClient()}
	newBoard := func(title, visibility string) refsBoard {
		board := createBoard(f.ada, obj{"title": title})
		f.ada.expect(http.StatusOK, "PATCH", "/api/boards/"+board, obj{"visibility": visibility})
		card := createCard(f.ada, createList(f.ada, board, "To do"), "a card")
		return refsBoard{id: board, slug: slugOf(t, f.ada.expect(http.StatusOK, "GET", "/api/boards/"+board, nil)["board"].(obj)), cardID: card}
	}
	f.private, f.instance, f.world = newBoard("Private board", "members"), newBoard("Instance board", "instance"), newBoard("World board", "world")
	f.ada.expect(http.StatusCreated, "POST", "/api/boards/"+f.private.id+"/members", obj{"user_id": f.bob.id, "role": "editor"})
	return f
}

// answer is what a client gets for a request: the status and the decoded body, as text.
func (c *client) answer(path string) string {
	var body obj
	status := c.do("GET", path, nil, &body)
	return fmt.Sprintf("%d %v", status, body)
}

func TestRefsResolveForMembersOnly(t *testing.T) {
	t.Parallel()
	f := newRefsFixture(t)

	got := f.bob.expect(http.StatusOK, "GET", "/api/refs/"+f.private.slug+"-1", nil)
	card := objOf(t, got, "card")
	if got["board_id"] != f.private.id || got["slug"] != f.private.slug || card["id"] != f.private.cardID ||
		card["ref"] != f.private.slug+"-1" || card["title"] != "a card" {
		t.Fatalf("a member resolves the reference: %v", got)
	}
	if board := f.bob.expect(http.StatusOK, "GET", "/api/refs/"+f.private.slug, nil); board["card"] != nil || board["board_id"] != f.private.id {
		t.Fatalf("a bare slug names the board: %v", board)
	}
	if lower := f.bob.expect(http.StatusOK, "GET", "/api/refs/"+f.private.slug+"-1", nil); objOf(t, lower, "card")["id"] != f.private.cardID {
		t.Fatalf("slugs are not case sensitive: %v", lower)
	}

	// Whoever has no role gets the answer for a reference that does not exist, whatever the board shows to them.
	unknown := f.eve.answer("/api/refs/ZZZ-1")
	for name, c := range map[string]*client{"no role": f.eve, "logged out": f.visitor} {
		for _, board := range []refsBoard{f.private, f.instance, f.world} {
			for _, ref := range []string{board.slug, board.slug + "-1", board.slug + "-9"} {
				if got := c.answer("/api/refs/" + ref); got != unknown {
					t.Errorf("%s asking for %s: %s, want the answer for an unknown one: %s", name, ref, got, unknown)
				}
			}
		}
	}
	for _, ref := range []string{f.private.slug + "-9", "ZZZ-1", "ZZZ", f.private.slug + "-x", "-1", "9"} {
		if got := f.bob.answer("/api/refs/" + ref); got != unknown {
			t.Errorf("member asking for %s: %s, want %s", ref, got, unknown)
		}
	}
}

func TestRefsFollowOldSlugsAndStayTiedToTheBoard(t *testing.T) {
	t.Parallel()
	f := newRefsFixture(t)

	f.ada.expect(http.StatusOK, "PATCH", "/api/boards/"+f.private.id, obj{"slug": "NEWNAME"})
	got := f.bob.expect(http.StatusOK, "GET", "/api/refs/"+f.private.slug+"-1", nil)
	if got["slug"] != "NEWNAME" || objOf(t, got, "card")["ref"] != "NEWNAME-1" {
		t.Fatalf("an old reference leads to the card, now called by the new slug: %v", got)
	}
}

func TestRefsByBareNumberFollowTheAccessOfTheBoardRoute(t *testing.T) {
	t.Parallel()
	f := newRefsFixture(t)

	for name, c := range map[string]*client{"owner": f.ada, "reader of an instance board": f.eve} {
		got := c.expect(http.StatusOK, "GET", "/api/refs/1?board_id="+f.instance.id, nil)
		if objOf(t, got, "card")["id"] != f.instance.cardID {
			t.Errorf("%s: %v", name, got)
		}
	}
	unknown := f.eve.answer("/api/refs/1?board_id=" + f.private.id)
	for _, path := range []string{"/api/refs/1?board_id=" + f.private.id, "/api/refs/7?board_id=" + f.private.id, "/api/refs/1", "/api/refs/1?board_id=nonsense"} {
		if got := f.eve.answer(path); got != unknown {
			t.Errorf("%s: %s, want %s", path, got, unknown)
		}
	}
	if got := f.visitor.answer("/api/refs/1?board_id=" + f.world.id); got != unknown {
		t.Errorf("a visitor gets nothing, also from a world board: %s", got)
	}
}

func TestSearchFindsReferencesOnBoardsOfMembersOnly(t *testing.T) {
	t.Parallel()
	f := newRefsFixture(t)
	found := func(c *client, query string) int {
		return len(c.expectList(http.StatusOK, "GET", "/api/search?q="+query, nil))
	}

	if found(f.bob, f.private.slug+"-1") != 1 || found(f.bob, "%23"+f.private.slug+"-1") != 1 || found(f.bob, "%23"+f.private.slug+"-2") != 0 {
		t.Fatal("a member finds a card by its reference")
	}
	result := f.bob.expectList(http.StatusOK, "GET", "/api/search?q="+f.private.slug+"-1", nil)[0]
	if result["ref"] != f.private.slug+"-1" || numOf(t, result, "number") != 1 {
		t.Fatalf("results carry number and ref: %v", result)
	}
	for _, board := range []refsBoard{f.private, f.instance, f.world} {
		if n := found(f.eve, board.slug+"-1"); n != 0 {
			t.Errorf("without a role the reference of %s finds %d cards", board.slug, n)
		}
	}
	// include_public searches words on boards that are only read, never numbers behind slugs: a
	// reference-shaped query is limited to boards with a role, also for its text match.
	worldList := id(objsOf(t, f.ada.expect(http.StatusOK, "GET", "/api/boards/"+f.world.id, nil), "lists")[0])
	createCard(f.ada, worldList, "Notes on "+f.world.slug+"-1")
	if got := f.eve.expectList(http.StatusOK, "GET", "/api/search?include_public=true&q=Notes", nil); len(got) != 1 {
		t.Fatalf("words still find the card on the open board: %v", got)
	}
	if got := f.eve.expectList(http.StatusOK, "GET", "/api/search?include_public=true&q="+f.world.slug+"-1", nil); len(got) != 0 {
		t.Fatalf("a reference-shaped query finds nothing without a role, whatever the titles say: %v", got)
	}
	if got := f.eve.expectList(http.StatusOK, "GET", "/api/search?include_public=true&q="+f.instance.slug+"-1", nil); len(got) != 0 {
		t.Fatalf("include_public does not open slugs: %v", got)
	}

	// A bare number finds the card of the board that is open, also for a reader of it.
	if got := f.eve.expectList(http.StatusOK, "GET", "/api/search?include_public=true&q=1&board_id="+f.instance.id, nil); len(got) != 1 {
		t.Fatalf("a bare number on the open board: %v", got)
	}
	if got := f.eve.expectList(http.StatusOK, "GET", "/api/search?include_public=true&q=1&board_id="+f.private.id, nil); len(got) != 0 {
		t.Fatalf("a bare number on a board without a role: %v", got)
	}
}
