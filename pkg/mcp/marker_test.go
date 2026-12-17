package mcp_test

import "testing"

func TestMarkerIsSetClearedAndShownByTheReadingTools(t *testing.T) {
	s := newStack(t)
	tools := s.register("ada").connect()

	boardID := str(tools.call("create_board", obj{"title": "Work"}), "id")
	tools.call("create_list", obj{"board": boardID, "title": "To do"})
	cardID := str(tools.call("create_card", obj{"board": boardID, "list": "To do", "title": "Ship it"}), "id")

	tools.call("update_card", obj{"card_id": cardID, "marker": "✅"})
	if got := str(tools.call("get_card", obj{"card_id": cardID}), "marker"); got != "✅" {
		t.Fatalf("get_card: %q", got)
	}
	cards := list(list(tools.call("get_board", obj{"board": boardID}), "lists")[0], "cards")
	if cards[0]["marker"] != "✅" {
		t.Fatalf("get_board: %v", cards[0])
	}
	found := list(tools.call("search_cards", obj{"query": "Ship"}), "cards")
	if found[0]["marker"] != "✅" {
		t.Fatalf("search_cards: %v", found[0])
	}

	tools.call("update_card", obj{"card_id": cardID, "marker": ""})
	if got := tools.call("get_card", obj{"card_id": cardID})["marker"]; got != nil {
		t.Fatalf("an empty marker clears it: %v", got)
	}
}
