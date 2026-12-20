package mcp_test

import (
	"strings"
	"testing"
)

func TestWatchListWatchesAndUnwatchesAList(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	bob := s.register("bob")
	tools := ada.connect()
	boardID := str(tools.call("create_board", obj{"title": "Work"}), "id")
	todo := str(tools.call("create_list", obj{"board": boardID, "title": "To do"}), "id")

	isWatching := func() bool {
		return list(ada.session("GET", "/api/boards/"+boardID, nil), "lists")[0]["watching"] == true
	}
	if got := tools.call("watch_list", obj{"board": boardID, "list": "To do", "watching": true}); got["watching"] != true || str(got, "id") != todo {
		t.Fatalf("watch: %v", got)
	}
	if !isWatching() {
		t.Fatal("the list is watched")
	}
	tools.call("watch_list", obj{"list": todo, "watching": false})
	slug := str(tools.call("get_board", obj{"board": boardID}), "slug")
	tools.call("watch_list", obj{"board": slug, "list": "To do", "watching": true})
	if !isWatching() {
		t.Fatal("the board is found by its slug")
	}
	tools.call("watch_list", obj{"list": todo, "watching": false})
	if isWatching() {
		t.Fatal("the list is not watched any more")
	}

	if failure := bob.connect().fails("watch_list", obj{"list": todo, "watching": true}); !strings.Contains(failure, "not found") {
		t.Errorf("a stranger: %q, want the API's refusal", failure)
	}
}
