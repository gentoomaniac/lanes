package mcp_test

import (
	"fmt"
	"testing"
)

func TestGetBoardSaysAfterHowManyDaysAListArchivesItsCards(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	tools := ada.connect()

	boardID := str(tools.call("create_board", obj{"title": "Work"}), "id")
	todo := str(tools.call("create_list", obj{"board": boardID, "title": "To do"}), "id")
	tools.call("create_list", obj{"board": boardID, "title": "Done"})
	ada.session("PUT", "/api/lists/"+todo+"/cleanup", obj{"days": 30})

	lists := list(tools.call("get_board", obj{"board": boardID}), "lists")
	if fmt.Sprint(lists[0]["cleanup_after_days"]) != "30" || lists[1]["cleanup_after_days"] != nil {
		t.Fatalf("lists: %v", lists)
	}
}
