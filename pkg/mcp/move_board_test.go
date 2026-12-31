package mcp_test

import (
	"strings"
	"testing"
)

func TestMoveCardToAnotherBoardByIDSlugAndTitle(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	tools := ada.connect()
	from := tools.call("create_board", obj{"title": "Road Map"})
	to := tools.call("create_board", obj{"title": "Side Quest"})
	for _, board := range []obj{from, to} {
		tools.call("create_list", obj{"board": str(board, "id"), "title": "To do"})
		tools.call("create_list", obj{"board": str(board, "id"), "title": "Doing"})
	}
	tools.call("create_card", obj{"board": "RM", "list": "To do", "title": "First"})
	first := tools.call("create_card", obj{"board": "SQ", "list": "To do", "title": "Already there"})
	if str(first, "ref") != "SQ-1" {
		t.Fatalf("setup: %v", first)
	}

	lastMoved := ""
	for name, board := range map[string]string{"id": str(to, "id"), "slug": "sq", "title": "side quest"} {
		lastMoved = "Move me by " + name
		card := tools.call("create_card", obj{"board": "RM", "list": "To do", "title": lastMoved})
		oldRef := str(card, "ref")
		moved := tools.call("move_card", obj{"card_id": str(card, "id"), "board": board, "list": "Doing", "position": "top"})
		if str(moved, "ref") == oldRef || !strings.HasPrefix(str(moved, "ref"), "SQ-") || str(moved, "board") != "SQ" || str(moved, "list") != "Doing" || !strings.Contains(str(moved, "note"), oldRef) {
			t.Errorf("by %s: %v", name, moved)
		}
		// The old reference still opens it, and the card is on the new board.
		if got := tools.call("get_card", obj{"card_id": oldRef}); str(got, "id") != str(card, "id") || str(got, "ref") != str(moved, "ref") {
			t.Errorf("by %s: the old reference opens %v", name, got)
		}
	}
	if view := tools.call("get_board", obj{"board": "RM"}); len(list(list(view, "lists")[0], "cards")) != 1 {
		t.Errorf("the old board still has the cards: %v", view)
	}

	// Each card went to the top of Doing, so the last one moved is first; without a position it
	// goes to the bottom, and an unknown position is refused.
	doing := func() []string {
		var titles []string
		for _, l := range list(tools.call("get_board", obj{"board": "SQ"}), "lists") {
			if str(l, "title") == "Doing" {
				for _, c := range list(l, "cards") {
					titles = append(titles, str(c, "title"))
				}
			}
		}
		return titles
	}
	if got := doing(); len(got) != 3 || got[0] != lastMoved {
		t.Errorf("Doing after three moves to the top: %v, want %q first", got, lastMoved)
	}
	last := tools.call("create_card", obj{"board": "RM", "list": "To do", "title": "Goes last"})
	if failure := tools.fails("move_card", obj{"card_id": str(last, "id"), "board": "SQ", "list": "Doing", "position": "middle"}); !strings.Contains(failure, "position") {
		t.Errorf("an unknown position: %q", failure)
	}
	tools.call("move_card", obj{"card_id": str(last, "id"), "board": "SQ", "list": "Doing"})
	if got := doing(); len(got) != 4 || got[3] != "Goes last" {
		t.Errorf("Doing after a move without a position: %v, want the card at the bottom", got)
	}
}

func TestMoveCardToAnotherBoardRefusals(t *testing.T) {
	s := newStack(t)
	ada, eve := s.register("ada"), s.register("eve")
	tools, others := ada.connect(), eve.connect()
	own := tools.call("create_board", obj{"title": "Road Map"})
	tools.call("create_list", obj{"board": "RM", "title": "To do"})
	card := str(tools.call("create_card", obj{"board": "RM", "list": "To do", "title": "First"}), "id")
	// A board of eve's where ada may only read, and one that is no one's.
	theirs := others.call("create_board", obj{"title": "Read Only"})
	others.call("create_list", obj{"board": str(theirs, "id"), "title": "To do"})
	eve.session("POST", "/api/boards/"+str(theirs, "id")+"/members", obj{"user_id": ada.id, "role": "viewer"})
	// A slug that is another board's title.
	tools.call("create_board", obj{"title": "RM"})
	tools.call("create_list", obj{"board": str(own, "id"), "title": "Doing"})

	if failure := tools.fails("move_card", obj{"card_id": card, "board": str(theirs, "id"), "list": "To do"}); !strings.Contains(failure, "403") {
		t.Errorf("a board where the caller is a viewer: %q", failure)
	}
	if failure := tools.fails("move_card", obj{"card_id": card, "board": "RM", "list": "To do"}); !strings.Contains(failure, "named") {
		t.Errorf("a slug that is also a title is ambiguous: %q", failure)
	}
	if failure := tools.fails("move_card", obj{"card_id": card, "board": "nowhere", "list": "To do"}); !strings.Contains(failure, "no board") {
		t.Errorf("an unknown board: %q", failure)
	}
	if failure := tools.fails("move_card", obj{"card_id": card, "board": str(theirs, "id"), "list": "To do", "index": 0}); !strings.Contains(failure, "index") {
		t.Errorf("an index for another board: %q", failure)
	}
	if got := tools.call("get_card", obj{"card_id": card}); str(got, "board") != "Road Map" {
		t.Errorf("a refused move changed the card: %v", got)
	}
}

func TestMoveCardWithItsOwnBoardIsAnOrdinaryMove(t *testing.T) {
	s := newStack(t)
	tools := s.register("ada").connect()
	tools.call("create_board", obj{"title": "Road Map"})
	tools.call("create_list", obj{"board": "RM", "title": "To do"})
	tools.call("create_list", obj{"board": "RM", "title": "Doing"})
	card := tools.call("create_card", obj{"board": "RM", "list": "To do", "title": "First"})

	moved := tools.call("move_card", obj{"card_id": str(card, "id"), "board": "RM", "list": "Doing"})
	if str(moved, "list") != "Doing" || moved["ref"] != nil {
		t.Errorf("a move within the card's own board: %v", moved)
	}
	if got := tools.call("get_card", obj{"card_id": str(card, "id")}); str(got, "ref") != str(card, "ref") {
		t.Errorf("the reference changed: %v", got)
	}
}
