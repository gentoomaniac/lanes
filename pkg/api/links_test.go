package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// linkFixture is a board fixture whose owner is also the instance admin, with the seeded link
// types looked up by their outward name.
type linkFixture struct {
	boardFixture
	e     *env
	types map[string]string
}

func newLinkFixture(e *env) linkFixture {
	f := linkFixture{boardFixture: newBoardFixture(e), e: e, types: map[string]string{}}
	for _, linkType := range f.owner.expectList(http.StatusOK, "GET", "/api/link-types", nil) {
		f.types[strOf(e.t, linkType, "outward_name")] = id(linkType)
	}
	return f
}

// linkBody is the body of POST /api/cards/{id}/links.
func (f linkFixture) linkBody(typeName, otherCard, direction string) obj {
	return obj{"link_type_id": f.types[typeName], "other_card_id": otherCard, "direction": direction}
}

// link adds the link as the owner and returns it as seen from card.
func (f linkFixture) link(card, typeName, otherCard, direction string) obj {
	return f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/links", f.linkBody(typeName, otherCard, direction))
}

// linkNames returns "name title" for each link of the card, as c sees them.
func linkNames(c *client, card string) []string {
	c.t.Helper()
	names := []string{}
	for _, link := range c.expectList(http.StatusOK, "GET", "/api/cards/"+card+"/links", nil) {
		other := objOf(c.t, link, "other")
		title, _ := other["title"].(string)
		names = append(names, strOf(c.t, link, "name")+" "+title)
	}
	return names
}

func (f linkFixture) cardSummary(card string) obj {
	for _, c := range objsOf(f.e.t, f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil), "cards") {
		if c["id"] == card {
			return c
		}
	}
	f.e.t.Fatalf("card %s is not on the board view", card)
	return nil
}

func TestLinkIsOneRowSeenFromBothEnds(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(newEnv(t))
	a, b, c := f.addCard(f.todo, "A"), f.addCard(f.todo, "B"), f.addCard(f.todo, "C")

	fromA := f.link(a, "blocks", b, "outward")
	if fromA["name"] != "blocks" || fromA["direction"] != "outward" || fromA["blocks_target"] != true {
		t.Fatalf("from A: %v", fromA)
	}
	if other := objOf(t, fromA, "other"); other["title"] != "B" || other["list_title"] != "To do" || other["board_title"] != "Work" || other["hidden"] != false || other["ref"] != "WO-2" {
		t.Fatalf("other end: %v", other)
	}
	if got := linkNames(f.owner, b); len(got) != 1 || got[0] != "is blocked by A" {
		t.Fatalf("from B: %v", got)
	}

	// The same link added from the other end, with the other direction, is a duplicate.
	f.owner.expectStatus(http.StatusConflict, "POST", "/api/cards/"+b+"/links", f.linkBody("blocks", a, "inward"))
	f.owner.expectStatus(http.StatusConflict, "POST", "/api/cards/"+a+"/links", f.linkBody("blocks", b, "outward"))

	// "inward" puts the other card at the outward end.
	if got := f.link(a, "blocks", c, "inward"); got["name"] != "is blocked by" || got["direction"] != "inward" {
		t.Fatalf("inward link: %v", got)
	}
	if got := linkNames(f.owner, c); len(got) != 1 || got[0] != "blocks A" {
		t.Fatalf("from C: %v", got)
	}

	var count int
	if err := f.e.pool.QueryRow(t.Context(), `SELECT count(*) FROM card_links`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("rows: %d (%v)", count, err)
	}
}

func TestSymmetricLinkExistsOnlyOnce(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(newEnv(t))
	a, b := f.addCard(f.todo, "A"), f.addCard(f.todo, "B")

	f.link(a, "relates to", b, "outward")
	f.owner.expectStatus(http.StatusConflict, "POST", "/api/cards/"+b+"/links", f.linkBody("relates to", a, "outward"))
	f.owner.expectStatus(http.StatusConflict, "POST", "/api/cards/"+b+"/links", f.linkBody("relates to", a, "inward"))
	f.owner.expectStatus(http.StatusConflict, "POST", "/api/cards/"+a+"/links", f.linkBody("relates to", b, "inward"))

	if got := linkNames(f.owner, a); len(got) != 1 || got[0] != "relates to B" {
		t.Fatalf("from A: %v", got)
	}
	if got := linkNames(f.owner, b); len(got) != 1 || got[0] != "relates to A" {
		t.Fatalf("from B: %v", got)
	}
	var from, to string
	err := f.e.pool.QueryRow(t.Context(), `SELECT from_card_id::text, to_card_id::text FROM card_links`).Scan(&from, &to)
	if err != nil || from >= to {
		t.Fatalf("symmetric links keep the smaller id first: %s %s (%v)", from, to, err)
	}
}

func TestBlockingLinksCannotFormACycle(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(newEnv(t))
	a, b, c, d := f.addCard(f.todo, "A"), f.addCard(f.todo, "B"), f.addCard(f.todo, "C"), f.addCard(f.todo, "D")
	f.link(a, "blocks", b, "outward")
	f.link(b, "blocks", c, "outward")
	f.link(c, "blocks", d, "outward")

	f.owner.expectStatus(http.StatusConflict, "POST", "/api/cards/"+b+"/links", f.linkBody("blocks", a, "outward")) // two cards
	f.owner.expectStatus(http.StatusConflict, "POST", "/api/cards/"+a+"/links", f.linkBody("blocks", b, "inward"))  // same, other direction
	f.owner.expectStatus(http.StatusConflict, "POST", "/api/cards/"+d+"/links", f.linkBody("blocks", a, "outward")) // four cards
	f.owner.expectStatus(http.StatusConflict, "POST", "/api/cards/"+a+"/links", f.linkBody("blocks", d, "inward"))
	f.owner.expectStatus(http.StatusConflict, "POST", "/api/cards/"+c+"/links", f.linkBody("blocks", a, "outward")) // three cards

	// Other directions through the chain, other types and unrelated pairs are fine.
	f.link(a, "blocks", c, "outward")
	f.link(a, "blocks", d, "outward")
	f.link(d, "is parent of", a, "outward")
	f.link(a, "is parent of", d, "outward")
	f.link(d, "relates to", a, "outward")
}

func TestBlockedFollowsTheDoneStateOfTheBlocker(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(newEnv(t))
	blocker, blocked := f.addCard(f.todo, "blocker"), f.addCard(f.todo, "blocked")
	other := f.addCard(f.todo, "other")
	f.link(blocker, "blocks", blocked, "outward")
	f.link(blocker, "relates to", other, "outward")

	state := func(card string) (isBlocked, isBlocking bool, links float64) {
		summary := f.cardSummary(card)
		return summary["blocked"].(bool), summary["blocking"].(bool), numOf(t, summary, "link_count")
	}
	expect := func(step string, wantBlocked bool) {
		t.Helper()
		if got, _, _ := state(blocked); got != wantBlocked {
			t.Fatalf("%s: blocked = %v, want %v", step, got, wantBlocked)
		}
	}

	expect("open blocker", true)
	if isBlocked, isBlocking, links := state(blocker); isBlocked || !isBlocking || links != 2 {
		t.Fatalf("blocker: blocked %v, blocking %v, %v links", isBlocked, isBlocking, links)
	}
	if isBlocked, isBlocking, links := state(blocked); !isBlocked || isBlocking || links != 1 {
		t.Fatalf("blocked: blocked %v, blocking %v, %v links", isBlocked, isBlocking, links)
	}
	if isBlocked, _, links := state(other); isBlocked || links != 1 {
		t.Fatalf("a related card is not blocked: %v, %v links", isBlocked, links)
	}

	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.done, obj{"is_done": true})
	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+blocker+"/move", obj{"list_id": f.done, "index": 0})
	expect("blocker in a done list", false)
	if _, isBlocking, _ := state(blocker); isBlocking {
		t.Fatal("a done card does not block")
	}
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.done, obj{"is_done": false})
	expect("done flag removed", true)
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.done, obj{"is_done": true})
	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+blocker+"/move", obj{"list_id": f.todo, "index": 0})
	expect("blocker moved back", true)

	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+blocker, obj{"due_at": "2030-01-01T10:00:00Z", "due_complete": true})
	expect("blocker's due date complete", false)
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+blocker, obj{"due_complete": false})
	expect("due date reopened", true)

	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+blocker, obj{"archived": true})
	expect("blocker archived", false)
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+blocker, obj{"archived": false})
	expect("blocker restored", true)

	// Removing the link lifts the block.
	links := f.owner.expectList(http.StatusOK, "GET", "/api/cards/"+blocked+"/links", nil)
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/card-links/"+id(links[0]), nil)
	expect("link removed", false)
}

func TestHiddenCardPlaceholderNeverLeaksTheCard(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	secretBoard := createBoard(ada, obj{"title": "Secret plans"})
	openBoard := createBoard(ada, obj{"title": "Open board"})
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+openBoard+"/members", obj{"user_id": bob.id, "role": "editor"})
	secret := addCardTo(ada, secretBoard, "Launch codes")
	visible := addCardTo(ada, openBoard, "Visible card")
	types := ada.expectList(http.StatusOK, "GET", "/api/link-types", nil)
	blocks := id(typeNamed(t, types, "blocks"))

	// Bob cannot reach the secret card, so he cannot link to it.
	bob.expectStatus(http.StatusNotFound, "POST", "/api/cards/"+visible+"/links",
		obj{"link_type_id": blocks, "other_card_id": secret, "direction": "outward"})
	ada.expect(http.StatusCreated, "POST", "/api/cards/"+visible+"/links",
		obj{"link_type_id": blocks, "other_card_id": secret, "direction": "inward"})

	var raw json.RawMessage
	if status := bob.do("GET", "/api/cards/"+visible+"/links", nil, &raw); status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	for _, leaked := range []string{"Launch codes", "Secret plans", secret, secretBoard} {
		if strings.Contains(string(raw), leaked) {
			t.Fatalf("the response leaks %q: %s", leaked, raw)
		}
	}
	links := bob.expectList(http.StatusOK, "GET", "/api/cards/"+visible+"/links", nil)
	if len(links) != 1 || objOf(t, links[0], "other")["hidden"] != true || links[0]["name"] != "is blocked by" {
		t.Fatalf("placeholder: %v", links)
	}
	// Bob may still remove the link from his own card.
	bob.expectStatus(http.StatusNoContent, "DELETE", "/api/card-links/"+id(links[0]), nil)

	// Ada sees the real card from both sides.
	ada.expect(http.StatusCreated, "POST", "/api/cards/"+visible+"/links",
		obj{"link_type_id": blocks, "other_card_id": secret, "direction": "inward"})
	if got := linkNames(ada, secret); len(got) != 1 || got[0] != "blocks Visible card" {
		t.Fatalf("from the secret card: %v", got)
	}
	if got := linkNames(ada, visible); len(got) != 1 || got[0] != "is blocked by Launch codes" {
		t.Fatalf("from the visible card: %v", got)
	}
}

func TestLinkWithoutDirectionIsOutward(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(newEnv(t))
	a, b := f.addCard(f.todo, "A"), f.addCard(f.todo, "B")

	got := f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+a+"/links", obj{"link_type_id": f.types["blocks"], "other_card_id": b})
	if got["direction"] != "outward" {
		t.Fatalf("direction %v, want outward", got["direction"])
	}
}

func TestLinkPermissions(t *testing.T) {
	t.Parallel()
	f := newLinkFixture(newEnv(t))
	observer, outsider := f.e.register("observer"), f.e.register("outsider")
	f.owner.expect(http.StatusCreated, "POST", f.boardViewPath+"/members", obj{"user_id": observer.id, "role": "viewer"})
	a, b := f.addCard(f.todo, "A"), f.addCard(f.todo, "B")
	body := f.linkBody("blocks", b, "outward")
	created := f.link(a, "blocks", b, "outward")

	observer.expectStatus(http.StatusForbidden, "POST", "/api/cards/"+a+"/links", f.linkBody("relates to", b, "outward"))
	observer.expectStatus(http.StatusForbidden, "DELETE", "/api/card-links/"+id(created), nil)
	if got := linkNames(observer, a); len(got) != 1 {
		t.Fatalf("an observer reads links: %v", got)
	}
	outsider.expectStatus(http.StatusNotFound, "GET", "/api/cards/"+a+"/links", nil)
	outsider.expectStatus(http.StatusNotFound, "POST", "/api/cards/"+a+"/links", body)
	outsider.expectStatus(http.StatusNotFound, "DELETE", "/api/card-links/"+id(created), nil)
	f.owner.expectStatus(http.StatusBadRequest, "POST", "/api/cards/"+a+"/links", f.linkBody("relates to", a, "outward"))
	f.owner.expectStatus(http.StatusBadRequest, "POST", "/api/cards/"+a+"/links", f.linkBody("relates to", b, "sideways"))
	f.owner.expectStatus(http.StatusBadRequest, "POST", "/api/cards/"+a+"/links", f.linkBody("relates to", "not-an-id", "outward"))
	f.owner.expectStatus(http.StatusBadRequest, "POST", "/api/cards/"+a+"/links", obj{"link_type_id": "not-an-id", "other_card_id": b, "direction": "outward"})
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/card-links/"+id(created), nil)
	f.owner.expectStatus(http.StatusNotFound, "DELETE", "/api/card-links/"+id(created), nil)
}

func TestBoardLinkTypesOnlyLinkCardsOfTheirBoard(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newLinkFixture(e)
	otherBoard := createBoard(f.owner, obj{"title": "Other"})
	a, b := f.addCard(f.todo, "A"), f.addCard(f.todo, "B")
	elsewhere := addCardTo(f.owner, otherBoard, "Elsewhere")
	needs := id(f.owner.expect(http.StatusCreated, "POST", "/api/link-types",
		obj{"board_id": f.boardID, "outward_name": "needs", "inward_name": "is needed by"}))
	f.types["needs"] = needs

	f.link(a, "needs", b, "outward")
	f.owner.expectStatus(http.StatusBadRequest, "POST", "/api/cards/"+a+"/links", f.linkBody("needs", elsewhere, "outward"))
	f.owner.expectStatus(http.StatusBadRequest, "POST", "/api/cards/"+elsewhere+"/links", f.linkBody("needs", a, "outward"))

	// Global types cross boards.
	if got := f.link(a, "relates to", elsewhere, "outward"); objOf(t, got, "other")["board_title"] != "Other" {
		t.Fatalf("cross-board link: %v", got)
	}
	// The other board does not list this board's types.
	for _, linkType := range f.owner.expectList(http.StatusOK, "GET", "/api/link-types?board_id="+otherBoard, nil) {
		if id(linkType) == needs {
			t.Fatal("a board type shows on another board")
		}
	}
}

func TestDeletingALinkTypeInUseNeedsMoveTo(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newLinkFixture(e)
	a, b, c := f.addCard(f.todo, "A"), f.addCard(f.todo, "B"), f.addCard(f.todo, "C")
	custom := id(f.owner.expect(http.StatusCreated, "POST", "/api/link-types",
		obj{"outward_name": "causes", "inward_name": "is caused by", "blocks_target": true}))
	f.types["causes"] = custom
	f.link(a, "causes", b, "outward")
	f.link(b, "causes", c, "outward")
	f.link(a, "blocks", b, "outward") // would be a duplicate after the move

	f.owner.expectStatus(http.StatusConflict, "DELETE", "/api/link-types/"+custom, nil)
	f.owner.expectStatus(http.StatusConflict, "PATCH", "/api/link-types/"+custom, obj{"blocks_target": false})
	f.owner.expectStatus(http.StatusBadRequest, "DELETE", "/api/link-types/"+custom+"?move_to="+custom, nil)
	f.owner.expectStatus(http.StatusBadRequest, "DELETE", "/api/link-types/"+custom+"?move_to="+f.types["relates to"], nil)
	f.owner.expectStatus(http.StatusBadRequest, "DELETE", "/api/link-types/"+custom+"?move_to=nonsense", nil)
	f.owner.expect(http.StatusOK, "PATCH", "/api/link-types/"+custom, obj{"outward_name": "leads to"})

	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/link-types/"+custom+"?move_to="+f.types["blocks"], nil)

	if got := linkNames(f.owner, b); len(got) != 2 || got[0] != "blocks C" || got[1] != "is blocked by A" {
		t.Fatalf("links of B after the move: %v", got)
	}
	if got := f.owner.expectList(http.StatusOK, "GET", "/api/link-types", nil); len(got) != 3 {
		t.Fatalf("the type is still listed: %v", got)
	}
	// An unused type goes without move_to.
	unused := id(f.owner.expect(http.StatusCreated, "POST", "/api/link-types", obj{"outward_name": "x", "inward_name": "y"}))
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/link-types/"+unused, nil)
}

func TestLinkChangesAreSentToTheBoardsOfBothCards(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newLinkFixture(e)
	otherBoard := createBoard(f.owner, obj{"title": "Other"})
	a, elsewhere := f.addCard(f.todo, "A"), addCardTo(f.owner, otherBoard, "Elsewhere")
	here, there := f.owner.mustOpenStream(f.boardID), f.owner.mustOpenStream(otherBoard)

	created := f.link(a, "blocks", elsewhere, "outward")

	if got := here.next(); got["type"] != "card.links" || got["card_id"] != a {
		t.Fatalf("event on the first board: %v", got)
	}
	if got := there.next(); got["type"] != "card.links" || got["card_id"] != elsewhere {
		t.Fatalf("event on the second board: %v", got)
	}
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/card-links/"+id(created), nil)
	here.next()
	there.next()

	f.owner.expect(http.StatusCreated, "POST", "/api/link-types", obj{"board_id": otherBoard, "outward_name": "x", "inward_name": "y"})
	if got := there.next(); got["type"] != "board.updated" {
		t.Fatalf("board type change: %v", got)
	}
	here.expectNoEvent()
	f.owner.expect(http.StatusCreated, "POST", "/api/link-types", obj{"outward_name": "g", "inward_name": "h"})
	if here.next()["type"] != "board.updated" || there.next()["type"] != "board.updated" {
		t.Fatal("a global type change reaches every board")
	}
}
