package mcp_test

import (
	"strings"
	"testing"
)

// automationFixture is a board with the lists To do and Done and a label, owned by ada, with bob
// as a viewer and a bot as an editor, each with their own tools.
type automationFixture struct {
	owner             *person
	ada, viewer, bot  *toolSession
	board, todo, done string
	label             string
}

func newAutomationFixture(t *testing.T) automationFixture {
	t.Helper()
	s := newStack(t)
	ada := s.register("ada")
	bob := s.register("bob")
	f := automationFixture{owner: ada, ada: ada.connect()}
	f.board = str(f.ada.call("create_board", obj{"title": "Work"}), "id")
	f.todo = str(f.ada.call("create_list", obj{"board": f.board, "title": "To do"}), "id")
	f.done = str(f.ada.call("create_list", obj{"board": f.board, "title": "Done"}), "id")
	f.label = str(f.ada.call("create_label", obj{"board": f.board, "name": "urgent", "color": "red"}), "id")

	ada.session("POST", "/api/boards/"+f.board+"/members", obj{"user_id": bob.id, "role": "viewer"})
	f.viewer = bob.connect()

	bot := ada.session("POST", "/api/bots", obj{"name": "Helper"})
	ada.session("POST", "/api/boards/"+f.board+"/members", obj{"user_id": str(bot, "id"), "role": "editor"})
	botToken := str(ada.session("POST", "/api/bots/"+str(bot, "id")+"/tokens", obj{"name": "ci"}), "token")
	f.bot = (&person{token: botToken, stack: s}).connect()
	return f
}

func TestAutomationToolsAddReadUpdateOrderAndDeleteARule(t *testing.T) {
	f := newAutomationFixture(t)

	rule := f.ada.call("add_automation", obj{"board": f.board, "list": "To do", "actions": []obj{
		{"kind": "move", "list_id": "done", "placement": "top"},
		{"kind": "add_label", "label_id": "URGENT"},
		{"kind": "add_member", "user_id": "me"},
		{"kind": "set_marker", "marker": "✅"},
	}})
	actions := list(rule, "actions")
	if str(actions[0], "list_title") != "Done" || str(actions[1], "label_name") != "urgent" {
		t.Fatalf("the actions name their list and label: %v", actions)
	}
	if len(actions) != 4 || str(actions[0], "list_id") != f.done || str(actions[0], "placement") != "top" ||
		str(actions[1], "label_id") != f.label || str(actions[2], "user_id") != f.owner.id {
		t.Fatalf("names turn into ids, in run order: %v", actions)
	}
	if str(rule["updated_by"].(map[string]any), "name") != "ada" || rule["paused"] != false {
		t.Fatalf("who saved it and whether it runs: %v", rule)
	}

	listed := f.ada.call("list_automations", obj{"board": f.board, "list": "To do"})
	if named := list(list(listed, "rules")[0], "actions"); str(named[0], "list_title") != "Done" || str(named[1], "label_name") != "urgent" {
		t.Fatalf("list_automations names them too: %v", named)
	}
	if bare := list(list(f.ada.call("list_automations", obj{"list": f.todo}), "rules")[0], "actions"); bare[0]["list_title"] != nil {
		t.Fatalf("without a board there are no names: %v", bare)
	}
	if len(list(listed, "rules")) != 1 || listed["limits"].(map[string]any)["actions_per_rule"] == nil {
		t.Fatalf("rules and limits: %v", listed)
	}

	updated := f.ada.call("update_automation", obj{"rule_id": str(rule, "id"), "actions": []obj{{"kind": "clear_due"}}})
	if got := list(updated, "actions"); len(got) != 1 || str(got[0], "kind") != "clear_due" {
		t.Fatalf("update replaces the actions: %v", updated)
	}

	f.owner.session("PATCH", "/api/admin/settings", obj{"automation_rules_per_list": 2})
	second := f.ada.call("add_automation", obj{"list": f.todo, "actions": []obj{{"kind": "archive"}}})
	ordered := f.ada.call("order_automations", obj{"list": f.todo, "rule_ids": []string{str(second, "id"), str(rule, "id")}})
	if rules := list(ordered, "rules"); str(rules[0], "id") != str(second, "id") || str(rules[1], "id") != str(rule, "id") {
		t.Fatalf("new order: %v", rules)
	}

	f.ada.call("delete_automation", obj{"rule_id": str(rule, "id")})
	if rules := list(f.ada.call("list_automations", obj{"list": f.todo}), "rules"); len(rules) != 1 || str(rules[0], "id") != str(second, "id") {
		t.Fatalf("after delete: %v", rules)
	}
}

func TestAutomationToolsSurfaceTheLimitsAndRefusalsOfTheAPI(t *testing.T) {
	f := newAutomationFixture(t)
	archive := []obj{{"kind": "archive"}}
	f.ada.call("add_automation", obj{"list": f.todo, "actions": archive})

	if failure := f.ada.fails("add_automation", obj{"list": f.todo, "actions": archive}); !strings.Contains(failure, "at most 1 rules") {
		t.Errorf("too many rules: %q", failure)
	}
	tooMany := make([]obj, 11)
	for i := range tooMany {
		tooMany[i] = obj{"kind": "clear_marker"}
	}
	if failure := f.ada.fails("add_automation", obj{"list": f.done, "actions": tooMany}); !strings.Contains(failure, "at most") {
		t.Errorf("too many actions: %q", failure)
	}

	ruleID := str(list(f.ada.call("list_automations", obj{"list": f.todo}), "rules")[0], "id")
	for tool, args := range map[string]obj{
		"add_automation":    {"list": f.done, "actions": archive},
		"update_automation": {"rule_id": ruleID, "actions": archive},
		"order_automations": {"list": f.todo, "rule_ids": []string{ruleID}},
		"delete_automation": {"rule_id": ruleID},
	} {
		if failure := f.viewer.fails(tool, args); !strings.Contains(failure, "403") {
			t.Errorf("%s as a viewer: %q, want the API's refusal", tool, failure)
		}
	}
	if rules := list(f.viewer.call("list_automations", obj{"list": f.todo}), "rules"); len(rules) != 1 {
		t.Errorf("a viewer reads the rules: %v", rules)
	}
}

func TestABotTokenMayDeleteARuleButNotAddChangeOrOrderOne(t *testing.T) {
	f := newAutomationFixture(t)
	archive := []obj{{"kind": "archive"}}
	ruleID := str(f.ada.call("add_automation", obj{"list": f.todo, "actions": archive}), "id")

	for tool, args := range map[string]obj{
		"add_automation":    {"list": f.done, "actions": archive},
		"update_automation": {"rule_id": ruleID, "actions": archive},
		"order_automations": {"list": f.todo, "rule_ids": []string{ruleID}},
	} {
		if failure := f.bot.fails(tool, args); !strings.Contains(failure, "bot") {
			t.Errorf("%s with a bot token: %q, want the API's refusal", tool, failure)
		}
	}
	f.bot.call("delete_automation", obj{"rule_id": ruleID})
	if rules := list(f.ada.call("list_automations", obj{"list": f.todo}), "rules"); len(rules) != 0 {
		t.Errorf("the bot's delete: %v", rules)
	}
}

func TestOrderAutomationsWithAWrongSetOfIdsIsRefused(t *testing.T) {
	f := newAutomationFixture(t)
	f.owner.session("PATCH", "/api/admin/settings", obj{"automation_rules_per_list": 2})
	first := str(f.ada.call("add_automation", obj{"list": f.todo, "actions": []obj{{"kind": "archive"}}}), "id")
	f.ada.call("add_automation", obj{"list": f.todo, "actions": []obj{{"kind": "clear_due"}}})

	if failure := f.ada.fails("order_automations", obj{"list": f.todo, "rule_ids": []string{first}}); !strings.Contains(failure, "exactly the rules") {
		t.Errorf("a rule left out: %q", failure)
	}
	if failure := f.ada.fails("order_automations", obj{"list": f.todo, "rule_ids": []string{first, first}}); !strings.Contains(failure, "exactly the rules") {
		t.Errorf("a rule twice: %q", failure)
	}
}

func TestAutomationTargetsNeedTheirBoardAndMustExist(t *testing.T) {
	f := newAutomationFixture(t)

	if failure := f.ada.fails("add_automation", obj{"list": f.todo, "actions": []obj{{"kind": "move", "list_id": "Done"}}}); !strings.Contains(failure, "needs its board") {
		t.Errorf("a list name without a board: %q", failure)
	}
	for kind, field := range map[string]string{"move": "list_id", "add_label": "label_id", "add_member": "user_id"} {
		failure := f.ada.fails("add_automation", obj{"board": f.board, "list": f.todo, "actions": []obj{{"kind": kind, field: "nothing like it"}}})
		if !strings.Contains(failure, "action 1") || !strings.Contains(failure, "nothing like it") {
			t.Errorf("%s: an unknown name names the action: %q", kind, failure)
		}
	}
}

func TestAutomationLimitsOfMovesAndCopiesAreRefused(t *testing.T) {
	f := newAutomationFixture(t)
	f.owner.session("PATCH", "/api/admin/settings", obj{"automation_rules_per_list": 3})
	copyTo := obj{"kind": "copy", "list_id": f.done}

	if failure := f.ada.fails("add_automation", obj{"list": f.todo, "actions": []obj{{"kind": "move", "list_id": f.done}, {"kind": "move", "list_id": f.done}}}); !strings.Contains(failure, "moves the card at most once") {
		t.Errorf("two moves: %q", failure)
	}
	f.ada.call("add_automation", obj{"list": f.todo, "actions": []obj{copyTo, copyTo}})
	f.ada.call("add_automation", obj{"list": f.todo, "actions": []obj{copyTo}})
	if failure := f.ada.fails("add_automation", obj{"list": f.todo, "actions": []obj{copyTo}}); !strings.Contains(failure, "at most 3 copies") {
		t.Errorf("a fourth copy: %q", failure)
	}
}

func TestAutomationTargetListOfAnotherBoardIsRefused(t *testing.T) {
	f := newAutomationFixture(t)
	otherBoard := str(f.ada.call("create_board", obj{"title": "Other"}), "id")
	foreign := str(f.ada.call("create_list", obj{"board": otherBoard, "title": "Elsewhere"}), "id")

	// By id the API decides; by title the name is not on this board.
	if failure := f.ada.fails("add_automation", obj{"list": f.todo, "actions": []obj{{"kind": "move", "list_id": foreign}}}); !strings.Contains(failure, "list of this board") {
		t.Errorf("a list id of another board: %q", failure)
	}
	if failure := f.ada.fails("add_automation", obj{"board": f.board, "list": f.todo, "actions": []obj{{"kind": "move", "list_id": "Elsewhere"}}}); !strings.Contains(failure, "no list") {
		t.Errorf("a list title of another board: %q", failure)
	}
}
