package mcp_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// sampleBoard makes a board with a slug, two lists and a card with everything get_card shows.
func sampleBoard(tools *toolSession) (boardID, cardID string) {
	boardID = str(tools.call("create_board", obj{"title": "Roadmap", "visibility": "members"}), "id")
	tools.call("create_list", obj{"board": boardID, "title": "To do"})
	tools.call("create_list", obj{"board": boardID, "title": "Doing"})
	tools.call("create_label", obj{"board": boardID, "name": "bug", "color": "red"})
	card := tools.call("create_card", obj{"board": boardID, "list": "To do", "title": "Ship it", "description": "Soon", "labels": []string{"bug"}, "due": "2026-12-31"})
	cardID = str(card, "id")
	tools.call("create_card", obj{"board": boardID, "list": "Doing", "title": "Other"})
	tools.call("add_comment", obj{"card_id": cardID, "body": "first"})
	tools.call("add_checklist", obj{"card_id": cardID, "title": "Steps", "items": []string{"one", "two"}})
	return boardID, cardID
}

// isNotFound tells the answer for a resource that is not there. Over HTTP the client wraps the
// protocol error, so its message is what the two transports share.
func isNotFound(err error) bool {
	return strings.Contains(err.Error(), "Resource not found")
}

// sameJSON compares by value; the SDK decodes the numbers of a tool's structured content in
// another type than json.Unmarshal does.
func sameJSON(a, b obj) bool {
	first, _ := json.Marshal(a)
	second, _ := json.Marshal(b)
	return string(first) == string(second)
}

// TestResourcesAreWhatTheToolsReturn guards that a resource and its tool are one code path, on
// both transports, and that a board is read by id or slug and a card by id or reference.
func TestResourcesAreWhatTheToolsReturn(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	boardID, cardID := sampleBoard(ada.connect())
	for name, tools := range map[string]*toolSession{"stdio": ada.connect(), "http": ada.connectHTTP()} {
		t.Run(name, func(t *testing.T) {
			slug := str(tools.call("get_board", obj{"board": boardID}), "slug")
			ref := str(list(list(tools.call("get_board", obj{"board": boardID}), "lists")[0], "cards")[0], "ref")

			wantBoards := tools.call("list_boards", nil)
			if got := tools.resource("lanes://boards"); !sameJSON(got, wantBoards) {
				t.Errorf("lanes://boards\n got %v\nwant %v", got, wantBoards)
			}
			wantBoard := tools.call("get_board", obj{"board": boardID})
			for _, uri := range []string{"lanes://board/" + boardID, "lanes://board/" + slug, "lanes://board/" + strings.ToLower(slug)} {
				if got := tools.resource(uri); !sameJSON(got, wantBoard) {
					t.Errorf("%s\n got %v\nwant %v", uri, got, wantBoard)
				}
			}
			wantCard := tools.call("get_card", obj{"card_id": cardID})
			if len(list(wantCard, "checklists")) != 1 || len(list(wantCard, "comments")) != 1 {
				t.Fatalf("the sample card is not complete: %v", wantCard)
			}
			for _, uri := range []string{"lanes://card/" + cardID, "lanes://card/" + ref} {
				if got := tools.resource(uri); !sameJSON(got, wantCard) {
					t.Errorf("%s\n got %v\nwant %v", uri, got, wantCard)
				}
			}
		})
	}
}

// TestAResourceDoesNotTellAnUnseenBoardFromAnUnknownOne: what the reader may not see gets the
// answer of what does not exist, whichever way it is named.
func TestAResourceDoesNotTellAnUnseenBoardFromAnUnknownOne(t *testing.T) {
	s := newStack(t)
	ada, bob := s.register("ada"), s.register("bob")
	boardID, cardID := sampleBoard(ada.connect())
	adaTools, bobTools := ada.connect(), bob.connectHTTP()
	slug := str(adaTools.call("get_board", obj{"board": boardID}), "slug")
	ref := str(list(list(adaTools.call("get_board", obj{"board": boardID}), "lists")[0], "cards")[0], "ref")
	const unknownID = "00000000-0000-4000-8000-000000000000"

	if boards := list(bobTools.resource("lanes://boards"), "boards"); len(boards) != 0 {
		t.Errorf("bob sees the boards %v", boards)
	}
	want := bobTools.missing("lanes://board/" + unknownID).Error()
	for _, uri := range []string{
		"lanes://board/" + boardID, "lanes://board/" + slug, "lanes://card/" + cardID, "lanes://card/" + ref,
		"lanes://board/ZZZ", "lanes://card/" + unknownID, "lanes://card/ZZZ-1",
	} {
		if err := bobTools.missing(uri); err.Error() != want || !isNotFound(err) {
			t.Errorf("%s: %v, want the answer for an unknown board: %s", uri, err, want)
		}
	}

	// A card on a board the reader has left is gone for them.
	ada.session("POST", "/api/boards/"+boardID+"/members", obj{"user_id": bob.id, "role": "editor"})
	bobTools.resource("lanes://card/" + ref)
	bob.session("DELETE", "/api/boards/"+boardID+"/members/"+bob.id, nil)
	for _, uri := range []string{"lanes://card/" + cardID, "lanes://card/" + ref, "lanes://board/" + boardID} {
		if err := bobTools.missing(uri); !isNotFound(err) {
			t.Errorf("after leaving, %s: %v", uri, err)
		}
	}
}

// urisThatNameNothing are the URIs of resources that no id, slug or reference leads to.
func urisThatNameNothing(boardID, cardID string) []string {
	// "Roadmap" looks like a slug but is a title, which must not resolve.
	return []string{
		"lanes://board/", "lanes://card/", "lanes://board/Roadmap", "lanes://board/road map",
		"lanes://board/" + boardID + "/lists", "lanes://board/" + boardID + "?x=1", "lanes://board/" + boardID + "#top",
		"lanes://board/%2e%2e", "lanes://board/..%2Fcards", "lanes://board/%zz", "lanes://board/" + boardID + "%2F",
		"lanes://card/" + cardID + "/comments", "lanes://card/LT", "lanes://card/42", "lanes://card/LT-42/x",
		"lanes://nothing", "lanes://inbox/1", "lanes:/board/" + boardID, "http://board/" + boardID, "board/" + boardID, "",
	}
}

// TestResourceURIsThatNameNothingAreNotFound: a variable takes an id, a slug or a reference and
// nothing else; titles, paths, queries and encodings are not read as anything.
func TestResourceURIsThatNameNothingAreNotFound(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	tools := ada.connect()
	boardID, cardID := sampleBoard(tools)
	for _, uri := range urisThatNameNothing(boardID, cardID) {
		if err := tools.missing(uri); !isNotFound(err) {
			t.Errorf("%q: %v, want the not-found answer", uri, err)
		}
	}
}

func TestTheResourceListsAreTheSameForEveryone(t *testing.T) {
	s := newStack(t)
	ada, bob := s.register("ada"), s.register("bob")
	sampleBoard(ada.connect())

	var seen [][]string
	for _, tools := range []*toolSession{ada.connectHTTP(), bob.connectHTTP()} {
		var uris []string
		resources, err := tools.session.ListResources(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range resources.Resources {
			uris = append(uris, r.URI)
		}
		templates, err := tools.session.ListResourceTemplates(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, template := range templates.ResourceTemplates {
			uris = append(uris, template.URITemplate)
		}
		seen = append(seen, uris)
	}
	want := []string{"lanes://boards", "lanes://inbox", "lanes://notifications", "lanes://board/{board}", "lanes://card/{card}"}
	for i, uris := range seen {
		if !reflect.DeepEqual(uris, want) {
			t.Errorf("caller %d is told %v, want %v", i, uris, want)
		}
	}
}

func TestResourcesAreNotForASharedCache(t *testing.T) {
	s := newStack(t)
	tools := s.register("ada").connect()
	result, err := tools.session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "lanes://boards"})
	if err != nil {
		t.Fatal(err)
	}
	if result.CacheScope != "private" {
		t.Errorf("cache scope %q, want private", result.CacheScope)
	}
}

func TestAnOversizedCardIsCutAtTheCapWithItsCommentsFirst(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	tools := ada.connect()
	_, cardID := sampleBoard(tools)
	// Comments of 60 KiB each: five do not fit next to the description.
	for i := range 5 {
		tools.call("add_comment", obj{"card_id": cardID, "body": fmt.Sprintf("comment %d %s", i, strings.Repeat("c", 60<<10))})
	}
	tools.call("update_card", obj{"card_id": cardID, "description": strings.Repeat("é", 20<<10)})

	card := tools.resource("lanes://card/" + cardID)
	if card["truncated"] != true || !strings.Contains(str(card, "note"), "get_card") {
		t.Fatalf("truncated %v, note %q", card["truncated"], str(card, "note"))
	}
	text, _ := tools.readResource("lanes://card/" + cardID)
	if len(text) > 256<<10 {
		t.Errorf("the resource weighs %d bytes, over the cap", len(text))
	}
	if str(card, "description") != strings.Repeat("é", 20<<10) {
		t.Error("the description was cut while there were comments to cut")
	}
	comments := list(card, "comments")
	if len(comments) == 0 || !strings.HasPrefix(str(comments[len(comments)-1], "body"), "comment 4") {
		t.Errorf("the newest comment is not kept: %d comments", len(comments))
	}
	if card["comments_total"] != float64(6) {
		t.Errorf("comments_total %v, want 6", card["comments_total"])
	}

	// Once the comments are gone, the description loses its end, on a character boundary.
	tools.call("update_card", obj{"card_id": cardID, "description": strings.Repeat("😀", 64<<10)})
	cut := tools.resource("lanes://card/" + cardID)
	description := str(cut, "description")
	if cut["truncated"] != true || len(description) >= 64<<10*4 || !utf8.ValidString(description) || len(list(cut, "comments")) != 0 {
		t.Errorf("description of %d bytes, truncated %v, %d comments", len(description), cut["truncated"], len(list(cut, "comments")))
	}
}

func TestAnOversizedBoardLosesCardsFromTheEndOfEachList(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	tools := ada.connect()
	boardID := str(tools.call("create_board", obj{"title": "Big"}), "id")
	title := strings.Repeat("t", 480)
	for _, listTitle := range []string{"A", "B", "C", "D", "E", "F", "G", "H", "I", "J", "K", "L"} {
		listID := str(tools.call("create_list", obj{"board": boardID, "title": listTitle}), "id")
		for i := range 50 {
			// Through the session: a token's rate limit is for agents, not for a fixture.
			ada.session("POST", "/api/lists/"+listID+"/cards", obj{"title": fmt.Sprintf("%02d %s", i, title)})
		}
	}

	board := tools.resource("lanes://board/" + boardID)
	if board["truncated"] != true || !strings.Contains(str(board, "note"), "get_board") {
		t.Fatalf("truncated %v, note %q", board["truncated"], str(board, "note"))
	}
	text, _ := tools.readResource("lanes://board/" + boardID)
	if len(text) > 256<<10 {
		t.Errorf("the resource weighs %d bytes, over the cap", len(text))
	}
	for _, l := range list(board, "lists") {
		cards := list(l, "cards")
		if l["card_count"] != float64(50) || len(cards) == 0 || len(cards) >= 50 || !strings.HasPrefix(str(cards[0], "title"), "00 ") {
			t.Fatalf("list %v has %d cards of %v, want a head of the list", l["title"], len(cards), l["card_count"])
		}
	}
}

func TestTheBoardsResourceIsPagedAtTheLimit(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	for i := range 201 {
		ada.session("POST", "/api/boards", obj{"title": fmt.Sprintf("Board %03d", i)})
	}
	boards := ada.connect().resource("lanes://boards")
	if len(list(boards, "boards")) != 200 || boards["total"] != float64(201) || boards["truncated"] != true || !strings.Contains(str(boards, "note"), "list_boards") {
		t.Errorf("%d boards, total %v, truncated %v, note %q", len(list(boards, "boards")), boards["total"], boards["truncated"], str(boards, "note"))
	}
}
