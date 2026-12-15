package api_test

import (
	"net/http"
	"testing"
	"time"
)

// secretFixture: ada owns a private board with a card that blocks a card on a board bob is a
// member of, but bob cannot read the private board.
type secretFixture struct {
	e                *env
	ada, bob         *client
	secretBoard      string
	openBoard        string
	secret, visible  string
	blocks           string
	secretList       string
	openCardsViewURL string
}

func newSecretFixture(t *testing.T) secretFixture {
	e := newEnv(t)
	f := secretFixture{e: e, ada: e.register("ada"), bob: e.register("bob")}
	f.secretBoard = createBoard(f.ada, obj{"title": "Secret plans"})
	f.openBoard = createBoard(f.ada, obj{"title": "Open board"})
	f.ada.expect(http.StatusCreated, "POST", "/api/boards/"+f.openBoard+"/members", obj{"user_id": f.bob.id, "role": "member"})
	f.secretList = id(f.ada.expect(http.StatusCreated, "POST", "/api/boards/"+f.secretBoard+"/lists", obj{"title": "Plans"}))
	f.secret = id(f.ada.expect(http.StatusCreated, "POST", "/api/lists/"+f.secretList+"/cards", obj{"title": "Launch codes"}))
	f.visible = addCardTo(f.ada, f.openBoard, "Visible card")
	f.blocks = id(typeNamed(t, f.ada.expectList(http.StatusOK, "GET", "/api/link-types", nil), "blocks"))
	f.openCardsViewURL = "/api/boards/" + f.openBoard
	// The secret card blocks the visible one.
	f.ada.expect(http.StatusCreated, "POST", "/api/cards/"+f.visible+"/links",
		obj{"link_type_id": f.blocks, "other_card_id": f.secret, "direction": "inward"})
	return f
}

func (f secretFixture) summary(c *client, card string) obj {
	for _, candidate := range c.expect(http.StatusOK, "GET", f.openCardsViewURL, nil)["cards"].([]any) {
		if candidate.(obj)["id"] == card {
			return candidate.(obj)
		}
	}
	f.e.t.Fatalf("card %s not on the board", card)
	return nil
}

func TestBlockedIgnoresCardsTheReaderCannotRead(t *testing.T) {
	f := newSecretFixture(t)

	if got := f.summary(f.ada, f.visible); got["blocked"] != true {
		t.Fatalf("ada can read the blocker: %v", got)
	}
	bobView := f.summary(f.bob, f.visible)
	if bobView["blocked"] != false || bobView["blocking"] != false || bobView["link_count"] != float64(1) {
		t.Fatalf("bob must not learn the blocker's state, only that there is a link: %v", bobView)
	}
	// Finishing the hidden card changes nothing for bob and nothing about it reaches him.
	f.ada.expect(http.StatusOK, "PATCH", "/api/cards/"+f.secret, obj{"archived": true})
	if got := f.summary(f.bob, f.visible); got["blocked"] != false {
		t.Fatalf("after the hidden blocker is done: %v", got)
	}
	// The same holds for the card detail and the placeholder carries no done flag.
	if got := f.bob.expect(http.StatusOK, "GET", "/api/cards/"+f.visible, nil); got["blocked"] != false {
		t.Fatalf("card detail: %v", got)
	}
	links := f.bob.expectList(http.StatusOK, "GET", "/api/cards/"+f.visible+"/links", nil)
	if other := links[0]["other"].(obj); len(other) != 1 || other["hidden"] != true {
		t.Fatalf("placeholder: %v", other)
	}
}

func TestLinkTypeCountsOnlyShowWhatTheViewerMayKnow(t *testing.T) {
	f := newSecretFixture(t)
	countOf := func(c *client, path string) float64 {
		return typeNamed(t, c.expectList(http.StatusOK, "GET", path, nil), "blocks")["link_count"].(float64)
	}

	// ada is the instance admin: one link, on a board bob cannot see and one he can.
	if got := countOf(f.ada, "/api/link-types"); got != 1 {
		t.Fatalf("admin count: %v", got)
	}
	if got := countOf(f.bob, "/api/link-types"); got != 0 {
		t.Fatalf("a non-admin gets no instance-wide count: %v", got)
	}
	if got := countOf(f.bob, "/api/link-types?board_id="+f.openBoard); got != 1 {
		t.Fatalf("links touching the board are counted: %v", got)
	}
	other := createBoard(f.bob, obj{"title": "Bob's own"})
	if got := countOf(f.bob, "/api/link-types?board_id="+other); got != 0 {
		t.Fatalf("links of other boards are not counted: %v", got)
	}
}

func TestAnonymousCannotProbeCardIds(t *testing.T) {
	f := newSecretFixture(t)
	anonymous := f.e.newClient()
	missing := "00000000-0000-4000-8000-000000000000"

	for _, format := range []string{"/api/cards/%s/links", "/api/cards/%s"} {
		anonymous.expectStatus(http.StatusUnauthorized, "GET", path(format, f.secret), nil)
		anonymous.expectStatus(http.StatusUnauthorized, "GET", path(format, missing), nil)
	}
	f.bob.expectStatus(http.StatusNotFound, "GET", "/api/cards/"+f.secret+"/links", nil)
	f.bob.expectStatus(http.StatusNotFound, "GET", "/api/cards/"+missing+"/links", nil)
}

func TestTooLongBlockingChainIsRefused(t *testing.T) {
	f := newLinkFixture(newEnv(t))
	head, tail := f.addCard(f.todo, "head"), f.addCard(f.todo, "tail")
	// One blocking chain of more cards than the cycle check is willing to walk, built directly.
	_, err := f.e.pool.Exec(t.Context(),
		`WITH chain AS (
		   INSERT INTO cards (list_id, board_id, title, position)
		   SELECT $1::uuid, $2::uuid, 'c' || n, n FROM generate_series(1, 10001) n RETURNING id, position),
		 ordered AS (SELECT id, row_number() OVER (ORDER BY position) AS n FROM chain)
		 INSERT INTO card_links (from_card_id, to_card_id, link_type_id)
		 SELECT a.id, b.id, $3::uuid FROM ordered a JOIN ordered b ON b.n = a.n + 1
		 UNION ALL SELECT $4::uuid, id, $3::uuid FROM ordered WHERE n = 1`,
		f.todo, f.boardID, f.types["blocks"], head)
	if err != nil {
		t.Fatal(err)
	}

	// head blocks a long chain: making tail block head means walking all of it. The walk holds
	// the instance-wide link lock, so it has to stay fast; the chain has no planner statistics
	// yet, which is when a quadratic plan would show.
	started := time.Now()
	f.owner.expectStatus(http.StatusConflict, "POST", "/api/cards/"+tail+"/links", f.linkBody("blocks", head, "outward"))
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("walking the chain took %v", elapsed)
	}
	// Links that do not need that walk are fine.
	f.owner.expectStatus(http.StatusCreated, "POST", "/api/cards/"+tail+"/links", f.linkBody("relates to", head, "outward"))
}
