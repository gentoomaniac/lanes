package mcp_test

import "testing"

func TestGetBoardSaysWhichListsRunAnAutomation(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	tools := ada.connect()

	boardID := str(tools.call("create_board", obj{"title": "Work"}), "id")
	todo := str(tools.call("create_list", obj{"board": boardID, "title": "To do"}), "id")
	tools.call("create_list", obj{"board": boardID, "title": "Done"})
	ada.session("PUT", "/api/lists/"+todo+"/automation", obj{"actions": []obj{{"kind": "set_marker", "marker": "✅"}}})

	lists := list(tools.call("get_board", obj{"board": boardID}), "lists")
	if lists[0]["has_automation"] != true || lists[1]["has_automation"] != nil {
		t.Fatalf("lists: %v", lists)
	}
}
