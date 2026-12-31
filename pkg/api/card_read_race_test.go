package api_test

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/gentoomaniac/lanes/pkg/api"
	lanesmcp "github.com/gentoomaniac/lanes/pkg/mcp"
)

// movedCardFixture is a card on board A that a viewer of A (and of nothing else) reads, and a
// board B that only the owner can read. moveAway puts the card on B behind everybody's back, the
// way a move between boards does.
type movedCardFixture struct {
	e                *env
	owner, viewer    *client
	boardA, boardB   string
	listA, listB     string
	card, hiddenText string
}

func newMovedCardFixture(t *testing.T) movedCardFixture {
	t.Helper()
	e := newEnv(t)
	f := movedCardFixture{e: e, owner: e.register("owner"), viewer: e.register("viewer"), hiddenText: "Secret destination title"}
	f.boardA = createBoard(f.owner, obj{"title": "Alpha"})
	f.boardB = createBoard(f.owner, obj{"title": "Beta"})
	f.listA = createList(f.owner, f.boardA, "To do")
	f.listB = createList(f.owner, f.boardB, "To do")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardA+"/members", obj{"user_id": f.viewer.id, "role": "viewer"})
	f.card = createCard(f.owner, f.listA, f.hiddenText)
	return f
}

// moveAway moves the card to board B in the database, with a number there that nothing else has.
func (f movedCardFixture) moveAway(ctx context.Context) {
	f.e.t.Helper()
	moveCardInDatabase(ctx, f.e, f.card, f.boardB, f.listB)
}

// moveCardInDatabase is what a move between boards leaves behind, written directly.
func moveCardInDatabase(ctx context.Context, e *env, cardID, boardID, listID string) {
	e.t.Helper()
	_, err := e.pool.Exec(ctx, `UPDATE cards SET board_id = $2, list_id = $3, number = 900 WHERE id = $1`, cardID, boardID, listID)
	if err != nil {
		e.t.Fatal(err)
	}
}

// pauseOnce runs the move at the next pause of a handler.
func (f movedCardFixture) pauseOnce() {
	api.SetAfterAccessCheck(f.e.t, f.e.app, f.moveAway)
}

// TestReadHandlersDoNotFollowACardThatMovedBetweenCheckAndLoad is the race of the access check
// and the load of a card read: the reader of board A is let in for A, the card moves to a board
// they cannot read, and the answer must be the 404 of a card they cannot read, with nothing of B.
func TestReadHandlersDoNotFollowACardThatMovedBetweenCheckAndLoad(t *testing.T) {
	t.Parallel()
	reads := map[string]string{
		"card":     "/api/cards/%s",
		"activity": "/api/cards/%s/activity",
		"comments": "/api/cards/%s/comments",
		"links":    "/api/cards/%s/links",
	}
	for name, pattern := range reads {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMovedCardFixture(t)
			url := path(pattern, f.card)
			f.viewer.expectStatus(http.StatusOK, "GET", url, nil)

			f.pauseOnce()
			var body obj
			if status := f.viewer.do("GET", url, nil, &body); status != http.StatusNotFound {
				t.Fatalf("GET %s while the card moves: status %d, want 404 (%v)", url, status, body)
			}
			for _, secret := range []string{f.boardB, f.hiddenText, "-900"} {
				if strings.Contains(path("%v", body), secret) {
					t.Errorf("GET %s names %q of the board the card moved to: %v", url, secret, body)
				}
			}
		})
	}
}

// TestAReadIsOneSnapshotWhenTheCardMovesAwayAndBackWhileItLoads: the card leaves for a board the
// reader cannot read after the first statement of the load and is back before the last check.
// Each statement alone sees a card on a board it asked for or not; only a snapshot keeps the
// answer from mixing them, so the viewer of A never gets the destination's id.
func TestAReadIsOneSnapshotWhenTheCardMovesAwayAndBackWhileItLoads(t *testing.T) {
	t.Parallel()
	f := newMovedCardFixture(t)
	var calls atomic.Int32
	api.SetAfterAccessCheck(t, f.e.app, func(ctx context.Context) {
		switch calls.Add(1) {
		case 2: // after the first statement of the load
			f.moveAway(ctx)
		case 3: // after the last one
			moveCardInDatabase(ctx, f.e, f.card, f.boardA, f.listA)
		}
	})
	var body obj
	status := f.viewer.do("GET", "/api/cards/"+f.card, nil, &body)
	if strings.Contains(path("%v", body), f.boardB) {
		t.Errorf("status %d, the answer names the board the card visited: %v", status, body)
	}
	if status != http.StatusOK || body["board_id"] != f.boardA {
		t.Errorf("status %d, board %v: want the card as it was on board A", status, body["board_id"])
	}
}

// TestTheArchiveDoesNotShowACardThatMovedBetweenItsTwoQueries: the archive selects the ids of the
// archived cards of a board and then loads their summaries; the card is restored and moved to a
// board the reader cannot read in between.
func TestTheArchiveDoesNotShowACardThatMovedBetweenItsTwoQueries(t *testing.T) {
	t.Parallel()
	f := newMovedCardFixture(t)
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+f.card, obj{"archived": true})
	url := "/api/boards/" + f.boardA + "/archived?kind=cards"
	if got := f.viewer.expect(http.StatusOK, "GET", url, nil); len(listOf(t, got, "cards")) != 1 {
		t.Fatalf("the archive before the move: %v", got)
	}
	api.SetAfterAccessCheck(t, f.e.app, func(ctx context.Context) {
		f.e.exec(`UPDATE cards SET archived = false WHERE id = $1`, f.card)
		f.moveAway(ctx)
	})
	got := f.viewer.expect(http.StatusOK, "GET", url, nil)
	if strings.Contains(path("%v", got), f.boardB) || strings.Contains(path("%v", got), f.hiddenText) || len(listOf(t, got, "cards")) != 0 {
		t.Errorf("the archive shows the card that moved to the other board: %v", got)
	}
}

// TestReadOfAMovedCardBySomeoneWhoReadsBothBoardsIsA404Too fixes the outcome: the in-flight
// request is refused for every caller, and the next one finds the card at its new place.
func TestReadOfAMovedCardBySomeoneWhoReadsBothBoardsIsA404Too(t *testing.T) {
	t.Parallel()
	f := newMovedCardFixture(t)
	f.pauseOnce()
	f.owner.expectStatus(http.StatusNotFound, "GET", "/api/cards/"+f.card, nil)
	card := f.owner.expect(http.StatusOK, "GET", "/api/cards/"+f.card, nil)
	if strOf(t, card, "board_id") != f.boardB {
		t.Errorf("the next request: card on board %v, want %s", card["board_id"], f.boardB)
	}
}

// TestLinkCreateRefusesACardThatMovedToAnUnreadableBoard: the other card of a new link was
// readable when it was looked up and sits on a board the caller cannot read when the
// transaction starts. The link is not made, and the answer is the neutral 409.
func TestLinkCreateRefusesACardThatMovedToAnUnreadableBoard(t *testing.T) {
	t.Parallel()
	f := newMovedCardFixture(t)
	editor := f.e.register("editor")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardA+"/members", obj{"user_id": editor.id, "role": "editor"})
	boardC := createBoard(f.owner, obj{"title": "Gamma"})
	listC := createList(f.owner, boardC, "To do")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+boardC+"/members", obj{"user_id": editor.id, "role": "viewer"})
	other := createCard(f.owner, listC, "Other")
	types := newLinkTypes(f.owner)

	api.SetAfterAccessCheck(t, f.e.app, func(ctx context.Context) { moveCardInDatabase(ctx, f.e, other, f.boardB, f.listB) })
	body := obj{"link_type_id": types["relates to"], "other_card_id": other, "direction": "outward"}
	var answer obj
	if status := editor.do("POST", "/api/cards/"+f.card+"/links", body, &answer); status != http.StatusConflict {
		t.Fatalf("link to a card that moved: status %d, want 409 (%v)", status, answer)
	}
	if strings.Contains(path("%v", answer), f.boardB) {
		t.Errorf("the answer names the board the card moved to: %v", answer)
	}
	if n := f.e.count(`SELECT count(*) FROM card_links`); n != 0 {
		t.Errorf("%d links were made", n)
	}
}

// TestLinkDeleteRefusesWhenBothEndsMovedToAnUnreadableBoard: the caller was let in as an editor
// of the board of one end; both ends leave before the transaction, and the link stays.
func TestLinkDeleteRefusesWhenBothEndsMovedToAnUnreadableBoard(t *testing.T) {
	t.Parallel()
	f := newMovedCardFixture(t)
	editor := f.e.register("editor")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardA+"/members", obj{"user_id": editor.id, "role": "editor"})
	other := createCard(f.owner, f.listA, "Other")
	types := newLinkTypes(f.owner)
	link := f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+f.card+"/links",
		obj{"link_type_id": types["relates to"], "other_card_id": other, "direction": "outward"})

	api.SetAfterAccessCheck(t, f.e.app, func(ctx context.Context) {
		f.moveAway(ctx)
		_, err := f.e.pool.Exec(ctx, `UPDATE cards SET board_id = $2, list_id = $3, number = 901 WHERE id = $1`, other, f.boardB, f.listB)
		if err != nil {
			t.Error(err)
		}
	})
	editor.expectStatus(http.StatusConflict, "DELETE", "/api/card-links/"+id(link), nil)
	if n := f.e.count(`SELECT count(*) FROM card_links`); n != 1 {
		t.Errorf("%d links are left, want the one that was not deleted", n)
	}
}

// TestLinkDeleteIsPlannedAgainWhenTheOtherEndMovesBetweenPlanAndLocks: the end that does not
// authorize the delete moves to another board after the boards were read and before they are
// locked. The transaction would then hold the wrong boards, so it plans again (the hook runs once
// more) and the link is deleted all the same, since the caller still edits the authorizing end.
func TestLinkDeleteIsPlannedAgainWhenTheOtherEndMovesBetweenPlanAndLocks(t *testing.T) {
	t.Parallel()
	f := newMovedCardFixture(t)
	editor := f.e.register("editor")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardA+"/members", obj{"user_id": editor.id, "role": "editor"})
	other := createCard(f.owner, f.listA, "Other")
	types := newLinkTypes(f.owner)
	link := f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+f.card+"/links",
		obj{"link_type_id": types["relates to"], "other_card_id": other, "direction": "outward"})
	// Both ends are editable by the caller, so the from end
	// authorizes; the other is the one that moves.
	var second string
	if err := f.e.pool.QueryRow(t.Context(), `SELECT to_card_id FROM card_links`).Scan(&second); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	api.SetAfterAccessCheck(t, f.e.app, func(ctx context.Context) {
		if calls.Add(1) == 2 { // the first is after the access check, the second in the plan
			moveCardInDatabase(ctx, f.e, second, f.boardB, f.listB)
		}
	})
	editor.expectStatus(http.StatusNoContent, "DELETE", "/api/card-links/"+id(link), nil)
	if n := f.e.count(`SELECT count(*) FROM card_links`); n != 0 {
		t.Errorf("%d links are left", n)
	}
	if got := calls.Load(); got != 3 {
		t.Errorf("the plan was made %d times, want twice (once more for the end that moved)", got-1)
	}
}

// newLinkTypes returns the ids of the link types by outward name.
func newLinkTypes(c *client) map[string]string {
	types := map[string]string{}
	for _, linkType := range c.expectList(http.StatusOK, "GET", "/api/link-types", nil) {
		types[strOf(c.t, linkType, "outward_name")] = id(linkType)
	}
	return types
}

// TestMCPGetCardDoesNotFollowACardThatMovedBetweenCheckAndLoad: the tool reads through the API
// with the caller's token, so it inherits the 404.
func TestMCPGetCardDoesNotFollowACardThatMovedBetweenCheckAndLoad(t *testing.T) {
	t.Parallel()
	f := newMovedCardFixture(t)
	session := mcpSessionOf(t, f.viewer)

	f.pauseOnce()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "get_card", Arguments: obj{"card_id": f.card}})
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError {
		t.Fatalf("get_card while the card moves succeeded: %v", result.StructuredContent)
	}
	for _, content := range result.Content {
		if text, ok := content.(*mcp.TextContent); ok && (strings.Contains(text.Text, f.boardB) || strings.Contains(text.Text, f.hiddenText)) {
			t.Errorf("the tool error names the board the card moved to: %s", text.Text)
		}
	}
}

// connectMCP is an MCP client on an in-memory connection to a server that calls the API at
// baseURL with the token.
func connectMCP(t *testing.T, baseURL, token string) *mcp.ClientSession {
	t.Helper()
	serverSide, clientSide := mcp.NewInMemoryTransports()
	server := lanesmcp.NewServer(lanesmcp.FixedClient(lanesmcp.NewClient(baseURL, token)))
	if _, err := server.Connect(t.Context(), serverSide, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}
