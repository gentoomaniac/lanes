package mcp_test

import "testing"

func TestTemplatesCanBeMarkedListedAndCopied(t *testing.T) {
	s := newStack(t)
	tools := s.register("ada").connect()

	boardID := str(tools.call("create_board", obj{"title": "Kit"}), "id")
	tools.call("create_list", obj{"board": boardID, "title": "To do"})
	template := str(tools.call("create_card", obj{"board": boardID, "list": "To do", "title": "Bug report", "description": "Steps"}), "id")
	tools.call("add_checklist", obj{"card_id": template, "title": "Triage", "items": []string{"Reproduce"}})
	tools.call("update_card", obj{"card_id": template, "is_template": true})
	tools.call("update_board", obj{"board": "Kit", "is_template": true})

	boards := list(tools.call("list_boards", nil), "boards")
	if len(boards) != 1 || boards[0]["template"] != true {
		t.Fatalf("a template board is still listed, and says so: %v", boards)
	}

	copied := str(tools.call("create_board", obj{"template": "Kit", "title": "Sprint"}), "id")
	lists := list(tools.call("get_board", obj{"board": copied}), "lists")
	if len(lists) != 1 || len(list(lists[0], "cards")) != 1 {
		t.Fatalf("the copy has the list and the card: %v", lists)
	}

	card := tools.call("create_card", obj{"board": "Kit", "list": "To do", "template_card": template, "labels": []string{"green"}})
	if str(card, "title") != "Bug report" {
		t.Fatalf("title of a card made from a template: %v", card)
	}
	detail := tools.call("get_card", obj{"card_id": str(card, "id")})
	if str(detail, "description") != "Steps" || len(list(detail, "checklists")) != 1 {
		t.Fatalf("copied card: %v", detail)
	}
}
