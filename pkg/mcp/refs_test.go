package mcp_test

import (
	"strings"
	"testing"
)

func TestToolsTakeSlugsAndReferences(t *testing.T) {
	s := newStack(t)
	ada, eve := s.register("ada"), s.register("eve")
	tools := ada.connect()

	board := tools.call("create_board", obj{"title": "Road Map"})
	slug := str(board, "slug")
	if slug != "RM" {
		t.Fatalf("create_board does not say the slug: %v", board)
	}
	tools.call("create_list", obj{"board": slug, "title": "To do"})
	first := tools.call("create_card", obj{"board": "rm", "list": "To do", "title": "First"})
	second := tools.call("create_card", obj{"board": slug, "list": "To do", "title": "Second"})
	if str(first, "ref") != "RM-1" || str(second, "ref") != "RM-2" {
		t.Fatalf("created cards: %v %v", first, second)
	}

	if got := tools.call("get_card", obj{"card_id": "rm-1"}); str(got, "id") != str(first, "id") || str(got, "ref") != "RM-1" {
		t.Fatalf("get_card by reference: %v", got)
	}
	if got := list(tools.call("get_board", obj{"board": slug}), "lists"); str(list(got[0], "cards")[1], "ref") != "RM-2" {
		t.Fatalf("get_board shows the references: %v", got)
	}
	tools.call("move_card", obj{"card_id": "RM-2", "list": "To do", "position": "top"})
	tools.call("link_cards", obj{"card_id": "RM-1", "other_card_id": "RM-2", "link_type": "blocks"})
	if found := list(tools.call("search_cards", obj{"query": "RM-2"}), "cards"); len(found) != 1 || str(found[0], "id") != str(second, "id") {
		t.Fatalf("search by reference: %v", found)
	}

	// #RM-2 in a text becomes the token the web app stores, only where it names a card.
	tools.call("update_card", obj{"card_id": "RM-1", "description": "after #RM-2, not #RM-9 or RM-2"})
	tools.call("add_comment", obj{"card_id": "RM-1", "body": "see #RM-2"})
	tools.call("post_chat_message", obj{"board": "RM", "body": "look at #RM-2"})
	card := ada.session("GET", "/api/cards/"+str(first, "id"), nil)
	if card["description"] != "after #card:"+str(second, "id")+", not #RM-9 or RM-2" {
		t.Fatalf("description: %v", card["description"])
	}
	if comments := card["comments"].([]any); comments[0].(map[string]any)["body"] != "see #card:"+str(second, "id") {
		t.Fatalf("comment: %v", comments)
	}

	// Somebody without a role on the board gets the answer for a reference that does not exist.
	other := eve.connect()
	unknown := other.fails("get_card", obj{"card_id": "ZZ-1"})
	if got := other.fails("get_card", obj{"card_id": "RM-1"}); got != strings.ReplaceAll(unknown, "ZZ-1", "RM-1") {
		t.Fatalf("a card of a board without a role: %q, want the answer for an unknown one: %q", got, unknown)
	}
	if failure := other.fails("get_board", obj{"board": "RM"}); !strings.Contains(failure, "no board titled") {
		t.Fatalf("a board without a role: %q", failure)
	}
}

func TestASlugThatIsAnotherBoardsTitleIsAmbiguous(t *testing.T) {
	s := newStack(t)
	tools := s.register("ada").connect()

	tools.call("create_board", obj{"title": "Alpha Beta"}) // slug AB
	titled := tools.call("create_board", obj{"title": "ab"})
	failure := tools.fails("get_board", obj{"board": "AB"})
	if !strings.Contains(failure, "use an id") || !strings.Contains(failure, str(titled, "id")) {
		t.Fatalf("ambiguous board: %q", failure)
	}
	if got := tools.call("get_board", obj{"board": str(titled, "id")}); str(got, "title") != "ab" {
		t.Fatalf("by id: %v", got)
	}
}
