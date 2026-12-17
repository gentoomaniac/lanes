package mcp_test

import (
	"fmt"
	"strings"
	"testing"
)

func TestToolsWorkflow(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	tools := ada.connect()

	board := tools.call("create_board", obj{"title": "Roadmap", "visibility": "members"})
	boardID := str(board, "id")
	tools.call("create_list", obj{"board": "Roadmap", "title": "To do"})
	doing := tools.call("create_list", obj{"board": boardID, "title": "Doing"})
	tools.call("update_board", obj{"board": "Roadmap", "title": "Roadmap 2027"})
	tools.call("update_board", obj{"board": boardID, "title": "Roadmap"})
	label := tools.call("create_label", obj{"board": "Roadmap", "name": "urgnt", "color": "red"})
	tools.call("update_label", obj{"board": "Roadmap", "label": str(label, "id"), "name": "urgent", "color": "pink"})
	if failure := tools.fails("create_label", obj{"board": "Roadmap", "name": "x", "color": "#ff0000"}); !strings.Contains(failure, "not one of") {
		t.Fatalf("bad colour: %q", failure)
	}
	// New boards come with unnamed labels, which are known by their colour.
	tools.call("create_card", obj{"board": "Roadmap", "list": "To do", "title": "Coloured", "labels": []string{"green"}})

	boards := tools.call("list_boards", nil)
	if got := list(boards, "boards"); len(got) != 1 || str(got[0], "title") != "Roadmap" {
		t.Fatalf("list_boards: %v", boards)
	}

	// The list and the labels are found by name, whatever their case.
	card := tools.call("create_card", obj{
		"board": "roadmap", "list": "to DO", "title": "Write the docs", "description": "Cover **stdio** and HTTP",
		"labels": []string{"URGENT"}, "due": "2026-12-31", "members": []string{"ada"},
	})
	cardID := str(card, "id")
	if str(card, "list") != "To do" {
		t.Fatalf("create_card: %v", card)
	}

	tools.call("update_card", obj{"card_id": cardID, "title": "Write the MCP docs", "add_labels": []string{"urgent"}, "due": ""})
	tools.call("move_card", obj{"card_id": cardID, "list": "doing"})
	other := tools.call("create_card", obj{"board": boardID, "list": str(doing, "id"), "title": "Review"})
	tools.call("move_card", obj{"card_id": str(other, "id"), "list": "Doing", "position": "top"})

	view := tools.call("get_board", obj{"board": "Roadmap"})
	lists := list(view, "lists")
	if len(lists) != 2 {
		t.Fatalf("get_board lists: %v", lists)
	}
	cards := list(lists[1], "cards")
	if len(list(lists[0], "cards")) != 1 {
		t.Fatalf("the coloured card is missing: %v", lists[0])
	}
	if len(cards) != 2 || str(cards[0], "title") != "Review" || str(cards[1], "title") != "Write the MCP docs" {
		t.Fatalf("get_board cards after move: %v", cards)
	}
	if labels, _ := cards[1]["labels"].([]any); len(labels) != 1 || labels[0] != "urgent" {
		t.Fatalf("card labels: %v", cards[1])
	}
	only := tools.call("get_board", obj{"board": boardID, "list": "doing", "max_cards_per_list": 1})
	if got := list(only, "lists"); len(got) != 1 || len(list(got[0], "cards")) != 2 {
		t.Fatalf("get_board with list: %v", only)
	}

	comment := tools.call("add_comment", obj{"card_id": cardID, "body": "Started"})
	reacted := tools.call("react", obj{"kind": "comment", "id": str(comment, "id"), "emoji": "👍"})
	tools.call("react", obj{"kind": "card", "id": cardID, "emoji": "🎉"})
	message := tools.call("post_chat_message", obj{"board": "Roadmap", "body": "Docs are in progress"})
	tools.call("react", obj{"kind": "chat_message", "id": str(message, "id"), "emoji": "👀"})
	if fmt.Sprint(reacted["reactions"]) != "[👍 1 (ada)]" {
		t.Fatalf("react: %v", reacted)
	}
	shown := tools.call("get_card", obj{"card_id": cardID})
	if fmt.Sprint(shown["reactions"]) != "[🎉 1 (ada)]" || fmt.Sprint(list(shown, "comments")[0]["reactions"]) != "[👍 1 (ada)]" {
		t.Fatalf("get_card does not show the reactions: %v", shown)
	}
	if failure := tools.fails("react", obj{"kind": "card", "id": cardID, "emoji": "ok"}); !strings.Contains(failure, "emoji") {
		t.Fatalf("react with text: %q", failure)
	}
	if failure := tools.fails("react", obj{"kind": "board", "id": cardID, "emoji": "👍"}); !strings.Contains(failure, "not card") {
		t.Fatalf("react to a board: %q", failure)
	}
	if removed := tools.call("react", obj{"kind": "comment", "id": str(comment, "id"), "emoji": "👍", "remove": true}); len(list(removed, "reactions")) != 0 {
		t.Fatalf("react remove: %v", removed)
	}
	checklist := tools.call("add_checklist", obj{"card_id": cardID, "title": "Steps", "items": []string{"outline"}})
	if fmt.Sprint(checklist["items"]) != "1" {
		t.Fatalf("add_checklist: %v", checklist)
	}
	tools.call("set_checklist_item", obj{"card_id": cardID, "action": "add", "item": "write"})
	done := tools.call("set_checklist_item", obj{"card_id": cardID, "checklist": "steps", "action": "check", "item": "Outline"})
	if done["done"] != true {
		t.Fatalf("check item: %v", done)
	}

	types := list(tools.call("list_link_types", nil), "link_types")
	if len(types) == 0 {
		t.Fatal("no link types")
	}
	tools.call("link_cards", obj{"card_id": cardID, "other_card_id": str(other, "id"), "link_type": str(types[0], "name")})

	full := tools.call("get_card", obj{"card_id": cardID})
	if str(full, "title") != "Write the MCP docs" || str(full, "list") != "Doing" || str(full, "description") != "Cover **stdio** and HTTP" {
		t.Fatalf("get_card: %v", full)
	}
	if str(full, "due") != "" {
		t.Fatalf("due date should be cleared: %v", full["due"])
	}
	if got := list(full, "checklists"); len(got) != 1 || len(list(got[0], "items")) != 2 {
		t.Fatalf("get_card checklists: %v", full["checklists"])
	}
	if got := list(full, "comments"); len(got) != 1 || str(got[0], "body") != "Started" {
		t.Fatalf("get_card comments: %v", full["comments"])
	}
	if len(list(full, "links")) != 1 {
		t.Fatalf("get_card links: %v", full["links"])
	}

	found := list(tools.call("search_cards", obj{"query": "mcp docs", "board": "Roadmap"}), "cards")
	if len(found) != 1 || str(found[0], "id") != cardID {
		t.Fatalf("search_cards: %v", found)
	}
	if failure := tools.fails("search_cards", obj{"query": "mcp docs", "board": "Elsewhere"}); !strings.Contains(failure, "no board titled") {
		t.Fatalf("search_cards on an unknown board: %q", failure)
	}

	// Cards due in a range, across boards; the range end is exclusive.
	tools.call("update_card", obj{"card_id": cardID, "due": "2026-12-31"})
	tools.call("create_card", obj{"board": "Roadmap", "list": "Doing", "title": "Later", "due": "2027-02-01"})
	due := list(tools.call("list_due_cards", obj{"from": "2026-12-01", "to": "2027-01-01"}), "cards")
	if len(due) != 1 || str(due[0], "id") != cardID || str(due[0], "board") != "Roadmap" || str(due[0], "list") != "Doing" {
		t.Fatalf("list_due_cards: %v", due)
	}
	if got := list(tools.call("list_due_cards", obj{"from": "2026-12-01", "to": "2027-03-01", "assigned_to": "me"}), "cards"); len(got) != 1 {
		t.Fatalf("list_due_cards assigned to me: %v", got)
	}
	if failure := tools.fails("list_due_cards", obj{"from": "soon", "to": "2027-01-01"}); !strings.Contains(failure, "neither RFC 3339") {
		t.Fatalf("list_due_cards with a bad date: %q", failure)
	}

	tools.call("list_notifications", nil)

	tools.call("rename_list", obj{"list": "To do", "board": "Roadmap", "title": "Backlog"})
	tools.call("archive_list", obj{"list": "Backlog", "board": "Roadmap"})
	if got := list(tools.call("get_board", obj{"board": boardID}), "lists"); len(got) != 1 {
		t.Fatalf("archived list still shown: %v", got)
	}

	tools.call("update_card", obj{"card_id": cardID, "archived": true})
	if got := list(tools.call("search_cards", obj{"query": "mcp docs"}), "cards"); len(got) != 0 {
		t.Fatalf("archived card found: %v", got)
	}
}

func TestToolsRefuseBoardsTheUserCannotSee(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	bob := s.register("bob")
	adaTools, bobTools := ada.connect(), bob.connect()

	boardID := str(adaTools.call("create_board", obj{"title": "Secret", "visibility": "members"}), "id")
	listID := str(adaTools.call("create_list", obj{"board": boardID, "title": "Todo"}), "id")
	cardID := str(adaTools.call("create_card", obj{"board": boardID, "list": listID, "title": "Hidden card", "due": "2026-12-31"}), "id")

	if got := list(bobTools.call("list_boards", nil), "boards"); len(got) != 0 {
		t.Fatalf("bob sees %v", got)
	}
	attempts := []struct {
		tool string
		args obj
	}{
		{"get_board", obj{"board": boardID}},
		{"get_card", obj{"card_id": cardID}},
		{"create_card", obj{"board": boardID, "list": listID, "title": "Intruder"}},
		{"update_card", obj{"card_id": cardID, "title": "Mine now"}},
		{"add_comment", obj{"card_id": cardID, "body": "hi"}},
		{"create_list", obj{"board": boardID, "title": "Mine"}},
		{"post_chat_message", obj{"board": boardID, "body": "hi"}},
		{"react", obj{"kind": "card", "id": cardID, "emoji": "👍"}},
	}
	for _, attempt := range attempts {
		failure := bobTools.fails(attempt.tool, attempt.args)
		if !strings.Contains(failure, "not found") && !strings.Contains(failure, "not allowed") && !strings.Contains(failure, "no chat channel") {
			t.Errorf("%s: unexpected error %q", attempt.tool, failure)
		}
		if strings.Contains(failure, bob.token) {
			t.Errorf("%s leaked the token: %q", attempt.tool, failure)
		}
	}
	// By title the board does not exist for bob either.
	if failure := bobTools.fails("get_board", obj{"board": "Secret"}); !strings.Contains(failure, "no board titled") {
		t.Errorf("get_board by title: %q", failure)
	}
	if got := list(bobTools.call("search_cards", obj{"query": "Hidden"}), "cards"); len(got) != 0 {
		t.Fatalf("bob finds %v", got)
	}
	if got := list(bobTools.call("list_due_cards", obj{"from": "2026-12-01", "to": "2027-01-01"}), "cards"); len(got) != 0 {
		t.Fatalf("bob lists due cards %v", got)
	}
	if got := list(adaTools.call("list_due_cards", obj{"from": "2026-12-01", "to": "2027-01-01"}), "cards"); len(got) != 1 {
		t.Fatalf("ada lists due cards %v", got)
	}
	if card := adaTools.call("get_card", obj{"card_id": cardID}); str(card, "title") != "Hidden card" {
		t.Fatalf("the card was changed: %v", card)
	}
}

func TestListNamesAreResolvedWithClearErrors(t *testing.T) {
	s := newStack(t)
	tools := s.register("ada").connect()
	boardID := str(tools.call("create_board", obj{"title": "Work"}), "id")
	tools.call("create_list", obj{"board": boardID, "title": "Next"})
	tools.call("create_list", obj{"board": boardID, "title": "next"})
	tools.call("create_list", obj{"board": boardID, "title": "Done"})

	if failure := tools.fails("create_card", obj{"board": boardID, "list": "Next", "title": "x"}); !strings.Contains(failure, "2 lists are titled") {
		t.Errorf("ambiguous list: %q", failure)
	}
	if failure := tools.fails("create_card", obj{"board": boardID, "list": "Later", "title": "x"}); !strings.Contains(failure, "Done") {
		t.Errorf("unknown list should name the lists: %q", failure)
	}
	if failure := tools.fails("create_card", obj{"board": boardID, "list": "Done", "title": "x", "labels": []string{"nope"}}); !strings.Contains(failure, `no label "nope"`) {
		t.Errorf("unknown label: %q", failure)
	}
	// The failed calls above must not have created cards.
	for _, l := range list(tools.call("get_board", obj{"board": boardID}), "lists") {
		if fmt.Sprint(l["card_count"]) != "0" {
			t.Errorf("list %v has cards", l["title"])
		}
	}
	if failure := tools.fails("rename_list", obj{"list": "Done", "title": "Finished"}); !strings.Contains(failure, "board") {
		t.Errorf("a list by title needs its board: %q", failure)
	}
	if failure := tools.fails("get_card", obj{"card_id": "not-an-id"}); !strings.Contains(failure, "not a card id or a reference") {
		t.Errorf("bad card id: %q", failure)
	}
	if failure := tools.fails("add_comment", obj{"card_id": "../boards", "body": "x"}); !strings.Contains(failure, "not an id") {
		t.Errorf("a path in place of an id: %q", failure)
	}
}
