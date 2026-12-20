package mcp_test

import (
	"strings"
	"testing"
)

func TestWatchBoardAndWatchCardWatchAndUnwatch(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	bob := s.register("bob")
	tools := ada.connect()
	boardID := str(tools.call("create_board", obj{"title": "Work"}), "id")
	tools.call("create_list", obj{"board": boardID, "title": "To do"})
	card := str(tools.call("create_card", obj{"board": boardID, "list": "To do", "title": "First"}), "id")

	isBoardWatched := func() bool { return ada.session("GET", "/api/boards/"+boardID, nil)["watching"] == true }
	isCardWatched := func() bool { return ada.session("GET", "/api/cards/"+card, nil)["watching"] == true }

	if got := tools.call("watch_board", obj{"board": "Work", "watching": true}); got["watching"] != true || str(got, "id") != boardID {
		t.Fatalf("watch_board: %v", got)
	}
	if !isBoardWatched() {
		t.Fatal("the board is watched")
	}
	tools.call("watch_board", obj{"board": boardID, "watching": false})
	if isBoardWatched() {
		t.Fatal("the board is not watched any more")
	}

	tools.call("watch_card", obj{"card_id": card, "watching": true})
	if !isCardWatched() {
		t.Fatal("the card is watched")
	}
	tools.call("watch_card", obj{"card_id": str(tools.call("get_card", obj{"card_id": card}), "ref"), "watching": false})
	if isCardWatched() {
		t.Fatal("the card is not watched any more, found by its reference")
	}

	stranger := bob.connect()
	for tool, args := range map[string]obj{
		"watch_board": {"board": boardID, "watching": true},
		"watch_card":  {"card_id": card, "watching": true},
	} {
		if failure := stranger.fails(tool, args); !strings.Contains(failure, "not found") {
			t.Errorf("%s as a stranger: %q, want the API's refusal", tool, failure)
		}
	}
}

func TestAViewerMayWatchABoardAndItsCards(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	bob := s.register("bob")
	tools := ada.connect()
	boardID := str(tools.call("create_board", obj{"title": "Work"}), "id")
	tools.call("create_list", obj{"board": boardID, "title": "To do"})
	card := str(tools.call("create_card", obj{"board": boardID, "list": "To do", "title": "First"}), "id")
	ada.session("POST", "/api/boards/"+boardID+"/members", obj{"user_id": bob.id, "role": "viewer"})

	viewer := bob.connect()
	viewer.call("watch_board", obj{"board": boardID, "watching": true})
	viewer.call("watch_card", obj{"card_id": card, "watching": true})
	if bob.session("GET", "/api/cards/"+card, nil)["watching"] != true {
		t.Fatal("the viewer watches the card")
	}
}
