package mcp_test

import (
	"strings"
	"testing"
)

// readTokenFixture makes what the tool arguments of the scope test name.
type readTokenFixture struct {
	board, card, other, inboxCard string
}

func newReadTokenFixture(tools *toolSession) readTokenFixture {
	board := str(tools.call("create_board", obj{"title": "Plans"}), "id")
	tools.call("create_list", obj{"board": board, "title": "Todo"})
	tools.call("create_label", obj{"board": board, "name": "bug", "color": "red"})
	card := str(tools.call("create_card", obj{"board": board, "list": "Todo", "title": "First"}), "id")
	other := str(tools.call("create_card", obj{"board": board, "list": "Todo", "title": "Second"}), "id")
	tools.call("add_checklist", obj{"card_id": card, "title": "Steps", "items": []string{"one"}})
	return readTokenFixture{board: board, card: card, other: other, inboxCard: str(tools.call("add_to_inbox", obj{"title": "later"}), "id")}
}

// TestAReadTokenReadsWithEveryReadToolAndChangesNothing: over /mcp, every tool that says it is
// read-only works with a read token, as does every resource and prompt, and every other tool is
// refused for the token's scope. The tables must name every tool and prompt, so a new one cannot
// be added without this check.
func TestAReadTokenReadsWithEveryReadToolAndChangesNothing(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	fixture := newReadTokenFixture(ada.connect())
	readToken := str(ada.session("POST", "/api/me/tokens", obj{"name": "ro", "scope": "read"}), "token")
	tools := (&person{token: readToken, stack: s}).connectHTTP()

	reads := map[string]obj{
		"list_boards":          nil,
		"get_board":            {"board": fixture.board},
		"get_board_log":        {"board": fixture.board},
		"search_cards":         {"query": "First"},
		"list_due_cards":       {"from": "2026-12-01", "to": "2027-01-01"},
		"get_card":             {"card_id": fixture.card},
		"list_inbox":           nil,
		"list_link_types":      nil,
		"list_notifications":   nil,
		"list_automations":     {"board": fixture.board, "list": "Todo"},
		"get_list_cleanup":     {"board": fixture.board, "list": "Todo"},
		"preview_list_cleanup": {"board": fixture.board, "list": "Todo", "days": 30},
	}
	writes := map[string]obj{
		"create_board":          {"title": "Another"},
		"update_board":          {"board": fixture.board, "title": "Renamed"},
		"create_label":          {"board": fixture.board, "name": "idea", "color": "blue"},
		"update_label":          {"board": fixture.board, "label": "bug", "name": "defect"},
		"create_card":           {"board": fixture.board, "list": "Todo", "title": "Third"},
		"update_card":           {"card_id": fixture.card, "title": "Renamed"},
		"move_card":             {"card_id": fixture.card, "list": "Todo", "position": "top"},
		"add_comment":           {"card_id": fixture.card, "body": "hello"},
		"react":                 {"kind": "card", "id": fixture.card, "emoji": "👍"},
		"create_list":           {"board": fixture.board, "title": "Doing"},
		"rename_list":           {"board": fixture.board, "list": "Todo", "title": "To do"},
		"archive_list":          {"board": fixture.board, "list": "Todo"},
		"add_checklist":         {"card_id": fixture.card, "title": "More"},
		"set_checklist_item":    {"card_id": fixture.card, "action": "add", "item": "two"},
		"link_cards":            {"card_id": fixture.card, "other_card_id": fixture.other, "link_type": "blocks"},
		"post_chat_message":     {"board": fixture.board, "body": "hello"},
		"add_to_inbox":          {"title": "x"},
		"move_from_inbox":       {"card_id": fixture.inboxCard, "board": fixture.board, "list": "Todo"},
		"add_automation":        {"board": fixture.board, "list": "Todo", "actions": []obj{{"kind": "archive"}}},
		"update_automation":     {"rule_id": "00000000-0000-0000-0000-000000000001", "actions": []obj{{"kind": "archive"}}},
		"order_automations":     {"board": fixture.board, "list": "Todo", "rule_ids": []string{}},
		"delete_automation":     {"rule_id": "00000000-0000-0000-0000-000000000001"},
		"watch_list":            {"board": fixture.board, "list": "Todo", "watching": true},
		"watch_board":           {"board": fixture.board, "watching": true},
		"star_board":            {"board": fixture.board, "starred": true},
		"add_board_member":      {"board": fixture.board, "user": "someone@example.com", "role": "viewer"},
		"set_board_member_role": {"board": fixture.board, "member": "me", "role": "viewer"},
		"remove_board_member":   {"board": fixture.board, "member": "me"},
		"watch_card":            {"card_id": fixture.card, "watching": true},
		"set_list_cleanup":      {"board": fixture.board, "list": "Todo", "days": 30},
		"remove_list_cleanup":   {"board": fixture.board, "list": "Todo"},
	}

	listed, err := tools.session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range listed.Tools {
		if tool.Annotations.ReadOnlyHint {
			if _, ok := reads[tool.Name]; !ok {
				t.Errorf("the read tool %s has no row in reads", tool.Name)
			}
		} else if _, ok := writes[tool.Name]; !ok {
			t.Errorf("the write tool %s has no row in writes", tool.Name)
		}
	}
	for name, args := range reads {
		tools.call(name, args)
	}
	for _, uri := range []string{"lanes://boards", "lanes://inbox", "lanes://notifications", "lanes://board/" + fixture.board, "lanes://card/" + fixture.card} {
		tools.resource(uri)
	}
	prompts := map[string]map[string]string{
		"summarize_board": {"board": fixture.board},
		"triage_inbox":    nil,
		"write_card":      {"text": "notes", "board": fixture.board},
	}
	listedPrompts, err := tools.session.ListPrompts(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, prompt := range listedPrompts.Prompts {
		if _, ok := prompts[prompt.Name]; !ok {
			t.Errorf("the prompt %s has no row in prompts", prompt.Name)
		}
	}
	for name, args := range prompts {
		tools.prompt(name, args)
	}
	for name, args := range writes {
		if failure := tools.fails(name, args); !strings.Contains(failure, "read scope") {
			t.Errorf("%s with a read token: %q, want the scope refusal", name, failure)
		}
	}
}
