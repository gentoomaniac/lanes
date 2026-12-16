package api_test

import (
	"net/http"
	"testing"
)

// worldBoardFixture is a world board with a list, a card and an attachment on the card.
type worldBoardFixture struct {
	boardFixture
	e                          *env
	cardID, attachmentID       string
	instanceBoard, hiddenBoard string
}

func newWorldBoardFixture(t *testing.T) worldBoardFixture {
	e := newEnv(t)
	f := worldBoardFixture{boardFixture: newBoardFixture(e), e: e}
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, f.owner.makeWorld())
	f.cardID = f.addCard(f.todo, "Visible")
	f.attachmentID = id(f.owner.uploadOK("/api/cards/"+f.cardID+"/attachments", "a.png", pngBytes(t)))
	f.instanceBoard = createBoard(f.owner, obj{"title": "Instance", "visibility": "instance"})
	f.hiddenBoard = createBoard(f.owner, obj{"title": "Hidden"})
	return f
}

func TestVisitorsReadWorldBoardsOnly(t *testing.T) {
	t.Parallel()
	f := newWorldBoardFixture(t)
	visitor := f.e.newClient()
	reads := []string{
		f.boardViewPath, f.boardViewPath + "/archived", "/api/cards/" + f.cardID,
		"/api/cards/" + f.cardID + "/links", "/api/attachments/" + f.attachmentID,
	}
	for _, path := range reads {
		if resp, _ := visitor.fetch(path); resp.StatusCode != http.StatusOK {
			t.Errorf("visitor reads %s: %d", path, resp.StatusCode)
		}
	}
	// Instance and members boards need a login, and the answer does not tell them apart.
	for _, boardID := range []string{f.instanceBoard, f.hiddenBoard} {
		visitor.expect(http.StatusUnauthorized, "GET", "/api/boards/"+boardID, nil)
		visitor.expect(http.StatusUnauthorized, "GET", "/api/boards/"+boardID+"/archived", nil)
	}
	// Visitors get no live stream, not even for a world board.
	visitor.expect(http.StatusUnauthorized, "GET", "/api/me/events?board="+f.boardID, nil)
	visitor.expect(http.StatusUnauthorized, "GET", "/api/me/events?board="+f.instanceBoard, nil)
	visitor.expect(http.StatusUnauthorized, "GET", "/api/me/events", nil)
}

func TestVisitorsCannotChangeAnything(t *testing.T) {
	t.Parallel()
	f := newWorldBoardFixture(t)
	visitor := f.e.newClient()
	list, card, attachment := f.todo, f.cardID, f.attachmentID
	for _, request := range []struct {
		method, path string
		body         any
	}{
		{"POST", "/api/boards", obj{"title": "x"}},
		{"PATCH", f.boardViewPath, obj{"title": "x"}},
		{"DELETE", f.boardViewPath, nil},
		{"POST", f.boardViewPath + "/transfer", obj{"user_id": f.owner.id}},
		{"POST", f.boardViewPath + "/members", obj{"user_id": f.owner.id, "role": "viewer"}},
		{"POST", f.boardViewPath + "/teams", obj{"team_id": missingID, "role": "viewer"}},
		{"PUT", f.boardViewPath + "/star", nil},
		{"PUT", f.boardViewPath + "/watch", nil},
		{"POST", f.boardViewPath + "/labels", obj{"color": "red"}},
		{"POST", f.boardViewPath + "/lists", obj{"title": "x"}},
		{"PATCH", "/api/lists/" + list, obj{"title": "x"}},
		{"POST", "/api/lists/" + list + "/cards", obj{"title": "x"}},
		{"PATCH", "/api/cards/" + card, obj{"title": "x"}},
		{"POST", "/api/cards/" + card + "/move", obj{"list_id": list, "index": 0}},
		{"POST", "/api/cards/" + card + "/comments", obj{"body": "x"}},
		{"POST", "/api/cards/" + card + "/checklists", obj{"title": "x"}},
		{"PUT", "/api/cards/" + card + "/watch", nil},
		{"POST", "/api/cards/" + card + "/links", obj{"other_card_id": card}},
		{"DELETE", "/api/attachments/" + attachment, nil},
		{"GET", "/api/search?q=visible", nil},
		{"GET", "/api/boards", nil},
		{"GET", "/api/chat/channels", nil},
	} {
		if got := visitor.do(request.method, request.path, request.body, nil); got != http.StatusUnauthorized {
			t.Errorf("visitor %s %s: %d, want 401", request.method, request.path, got)
		}
	}
	// Whatever was tried, the board is as it was.
	view := f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil)
	if objOf(t, view, "board")["title"] != "Work" || len(listOf(t, view, "cards")) != 1 {
		t.Errorf("the board changed: %v", view["board"])
	}
}

func TestVisitorsAreLimitedPerAddress(t *testing.T) {
	t.Parallel()
	f := newWorldBoardFixture(t)
	visitor := f.e.newClient()
	for range 600 {
		visitor.expectStatus(http.StatusOK, "GET", f.boardViewPath, nil)
	}
	visitor.expect(http.StatusTooManyRequests, "GET", f.boardViewPath, nil)
	// Logged-in users are not limited.
	f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil)
}

func TestLoggedInStrangersReadInstanceBoardsOnly(t *testing.T) {
	t.Parallel()
	f := newWorldBoardFixture(t)
	stranger := f.e.register("stranger")
	for _, boardID := range []string{f.boardID, f.instanceBoard} {
		view := stranger.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)
		if view["my_role"] != "reader" {
			t.Errorf("stranger on %s: %v", boardID, view["my_role"])
		}
		stranger.expect(http.StatusForbidden, "PUT", "/api/boards/"+boardID+"/watch", nil)
		stranger.expect(http.StatusForbidden, "POST", "/api/boards/"+boardID+"/labels", obj{"color": "red"})
	}
	stranger.expect(http.StatusNotFound, "GET", "/api/boards/"+f.hiddenBoard, nil)
	for _, channel := range stranger.expectList(http.StatusOK, "GET", "/api/chat/channels", nil) {
		t.Errorf("stranger sees the channel %v", channel["name"])
	}
	listing := stranger.expect(http.StatusOK, "GET", "/api/boards", nil)
	if len(listOf(t, listing, "shared")) != 0 || len(listOf(t, listing, "personal")) != 0 {
		t.Errorf("boards that are only read are not on the home page: %v", listing)
	}
}
