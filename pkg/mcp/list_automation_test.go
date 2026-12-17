package mcp_test

import "testing"

func TestGetBoardSaysWhichListsRunAnAutomation(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	tools := ada.connect()

	boardID := str(tools.call("create_board", obj{"title": "Work"}), "id")
	todo := str(tools.call("create_list", obj{"board": boardID, "title": "To do"}), "id")
	tools.call("create_list", obj{"board": boardID, "title": "Done"})
	ada.session("POST", "/api/lists/"+todo+"/automations", obj{"actions": []obj{{"kind": "set_marker", "marker": "✅"}}})

	lists := list(tools.call("get_board", obj{"board": boardID}), "lists")
	if lists[0]["has_automation"] != true || lists[1]["has_automation"] != nil {
		t.Fatalf("lists: %v", lists)
	}
}

func TestMoveAndCreateCardReportWhereAnAutomationSentTheCard(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	tools := ada.connect()

	boardID := str(tools.call("create_board", obj{"title": "Work"}), "id")
	todo := str(tools.call("create_list", obj{"board": boardID, "title": "To do"}), "id")
	doing := str(tools.call("create_list", obj{"board": boardID, "title": "Doing"}), "id")
	done := str(tools.call("create_list", obj{"board": boardID, "title": "Done"}), "id")
	ada.session("POST", "/api/lists/"+doing+"/automations", obj{"actions": []obj{{"kind": "move", "list_id": done}}})
	ada.session("POST", "/api/lists/"+todo+"/automations", obj{"actions": []obj{{"kind": "set_marker", "marker": "✅"}}})

	card := str(tools.call("create_card", obj{"board": boardID, "list": "Doing", "title": "Sent on"}), "id")
	created := tools.call("create_card", obj{"board": boardID, "list": "Doing", "title": "Created in a list with a rule"})
	if str(created, "list") != "Done" {
		t.Fatalf("create_card says where the card is: %v", created)
	}

	moved := tools.call("move_card", obj{"card_id": str(created, "id"), "list": "To do"})
	if str(moved, "list") != "To do" || moved["automation_ran"] != true {
		t.Fatalf("move_card says that a rule ran: %v", moved)
	}
	if got := str(tools.call("get_card", obj{"card_id": str(created, "id")}), "marker"); got != "✅" {
		t.Fatalf("the rule's work shows: %q", got)
	}
	moved = tools.call("move_card", obj{"card_id": card, "list": "Doing"})
	if str(moved, "list") != "Done" || moved["automation_ran"] != true {
		t.Fatalf("move_card names the list the card is in now: %v", moved)
	}
}
