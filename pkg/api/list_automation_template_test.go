package api_test

import (
	"net/http"
	"slices"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/budgets"
)

// newTemplateWithRules makes a template board with rules of two people on its lists and a card in
// the first list; the list "Old" is archived.
func newTemplateWithRules(t *testing.T) automationFixture {
	f := newAutomationFixture(t)
	f.allowRules(3)
	archived := createList(f.owner, f.boardID, "Old")
	f.addCard(f.todo, "Existing")
	// Rule 1 of "To do", the owner's: label, marker, a due date, a copy to a list that is archived at
	// the end, a member action for the owner and one for the editor, and a move to the top of "Done".
	f.addRule(f.owner, f.todo,
		obj{"kind": "add_label", "label_id": f.label}, f.markerAction("✅"), obj{"kind": "set_due", "days": 2},
		obj{"kind": "copy", "list_id": archived}, obj{"kind": "add_member", "user_id": f.owner.id},
		obj{"kind": "add_member", "user_id": f.editor.id}, obj{"kind": "move", "list_id": f.done, "placement": "top"})
	// Rule 2 is the editor's.
	f.addRule(f.editor, f.todo, obj{"kind": "add_member", "user_id": f.owner.id}, obj{"kind": "copy", "list_id": f.third, "placement": "top"})
	// The rule of "Later" has only actions that are dropped; the rule on the archived list is not copied.
	f.addRule(f.owner, f.third, obj{"kind": "add_member", "user_id": f.owner.id}, obj{"kind": "move", "list_id": archived})
	f.addRule(f.owner, archived, f.markerAction("🔥"))
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+archived, obj{"archived": true})
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"is_template": true})
	return f
}

// listsOf returns the open lists of the board by title.
func listsOf(t testing.TB, c *client, boardID string) map[string]string {
	lists := map[string]string{}
	for _, l := range objsOf(t, c.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil), "lists") {
		lists[strOf(t, l, "title")] = id(l)
	}
	return lists
}

func TestBoardFromATemplateCopiesTheRulesOfItsOpenLists(t *testing.T) {
	t.Parallel()
	f := newTemplateWithRules(t)
	// The editor makes the board, so the rules run as the editor.
	newBoard := id(f.editor.expect(http.StatusCreated, "POST", "/api/boards", obj{"template_id": f.boardID}))
	lists := listsOf(t, f.editor, newBoard)
	labels := map[string]bool{}
	for _, l := range objsOf(t, f.editor.expect(http.StatusOK, "GET", "/api/boards/"+newBoard, nil), "labels") {
		labels[id(l)] = true
	}

	rules := f.rulesOf(f.editor, lists["To do"])
	if len(rules) != 2 {
		t.Fatalf("both rules of the list: %v", rules)
	}
	templateRules := f.rulesOf(f.owner, f.todo)
	for i, rule := range rules {
		if id(rule) == id(templateRules[i]) || objOf(t, rule, "updated_by")["id"] != f.editor.id || objOf(t, rule, "created_by")["id"] != f.editor.id || rule["paused"] != false {
			t.Fatalf("a new rule that runs as the person who made the board: %v", rule)
		}
	}
	first := objsOf(t, rules[0], "actions")
	var kinds []string
	for _, action := range first {
		kinds = append(kinds, strOf(t, action, "kind"))
	}
	// The copy into the archived list is gone, and so is the member action for somebody else.
	if want := []string{"add_label", "set_marker", "set_due", "add_member", "move"}; !slices.Equal(kinds, want) {
		t.Fatalf("actions of rule 1: %v, want %v", kinds, want)
	}
	if !labels[strOf(t, first[0], "label_id")] || strOf(t, first[0], "label_id") == f.label || first[3]["user_id"] != f.editor.id {
		t.Fatalf("the label is the new board's and the member the creator: %v", first)
	}
	if first[4]["list_id"] != lists["Done"] || first[4]["placement"] != "top" || first[2]["days"] != float64(2) || first[1]["marker"] != "✅" {
		t.Fatalf("the move targets the new board's list, with its placement: %v", first[4])
	}
	second := objsOf(t, rules[1], "actions")
	if len(second) != 1 || second[0]["kind"] != "copy" || second[0]["list_id"] != lists["Later"] || second[0]["placement"] != "top" {
		t.Fatalf("rule 2 lost the member action for the owner: %v", second)
	}

	// Rules without a surviving action are not made, and neither are those of archived lists.
	if got := f.rulesOf(f.editor, lists["Later"]); len(got) != 0 {
		t.Fatalf("a rule without a surviving action is not made: %v", got)
	}
	var count int
	err := f.e.pool.QueryRow(t.Context(),
		`SELECT count(*) FROM list_automations a JOIN lists l ON l.id = a.list_id WHERE l.board_id = $1`, newBoard).Scan(&count)
	if err != nil || count != 2 {
		t.Fatalf("two rules on the new board: %d, %v", count, err)
	}
	if got := len(f.ruleIDs(f.todo)); got != 2 {
		t.Fatalf("the template keeps its rules: %d", got)
	}
	for _, l := range objsOf(t, f.editor.expect(http.StatusOK, "GET", "/api/boards/"+newBoard, nil), "lists") {
		if l["title"] == "To do" && (l["has_automation"] != true || l["automation_paused"] != false) {
			t.Fatalf("the bolt of the new list: %v", l)
		}
	}
}

func TestRulesCopiedToATeamBoardRunAsTheMemberWhoMadeItAndNoRuleRanDuringTheCopy(t *testing.T) {
	t.Parallel()
	f := newTemplateWithRules(t)
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"visibility": "instance"})
	member := f.e.register("member")
	team := id(f.owner.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	f.owner.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": member.id, "role": "member"})

	newBoard := id(member.expect(http.StatusCreated, "POST", "/api/boards", obj{"template_id": f.boardID, "owner_team_id": team}))
	lists := listsOf(t, member, newBoard)
	rules := f.rulesOf(member, lists["To do"])
	if len(rules) != 2 || objOf(t, rules[0], "updated_by")["id"] != member.id || rules[0]["paused"] != false {
		t.Fatalf("rules of a team board run as the member who made it: %v", rules)
	}
	// Both of the template's rules would mark or change every card that arrives: none was run.
	view := member.expect(http.StatusOK, "GET", "/api/boards/"+newBoard, nil)
	for _, card := range objsOf(t, view, "cards") {
		if card["marker"] != nil || card["due_at"] != nil || len(listOf(t, card, "label_ids")) != 0 {
			t.Fatalf("a rule ran during the copy: %v", card)
		}
	}
	for _, entry := range objsOf(t, member.expect(http.StatusOK, "GET", "/api/boards/"+newBoard+"/activity", nil), "items") {
		if entry["kind"] == "automation_ran" || entry["kind"] == "card_moved" {
			t.Fatalf("a run entry in the new board: %v", entry)
		}
	}
	if got := f.cardsIn(f.todo); !slices.Equal(got, []string{"Existing"}) {
		t.Fatalf("the template's cards are as they were: %v", got)
	}
}

func TestABotThatMakesATeamBoardFromATemplateGetsNoRules(t *testing.T) {
	t.Parallel()
	f := newTemplateWithRules(t)
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"visibility": "instance"})
	team := id(f.owner.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	botID, token := newBot(t, f.e, f.owner, "Builder", "")
	f.owner.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": botID, "role": "member"})
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/members", obj{"user_id": botID, "role": "viewer"})

	status, created := f.e.withToken(token, "POST", "/api/boards", obj{"template_id": f.boardID, "owner_team_id": team})
	if status != http.StatusCreated {
		t.Fatalf("the bot makes the board: %d %v", status, created)
	}
	var count int
	err := f.e.pool.QueryRow(t.Context(),
		`SELECT count(*) FROM list_automations a JOIN lists l ON l.id = a.list_id WHERE l.board_id = $1`, id(created)).Scan(&count)
	if err != nil || count != 0 {
		t.Fatalf("no rules for a bot: %d, %v", count, err)
	}
	if lists := listsOf(t, f.owner, id(created)); len(lists) != 3 {
		t.Fatalf("the board itself is copied: %v", lists)
	}
}

func TestATemplateWhoseRulesExceedTheLoweredSettingsStillCopies(t *testing.T) {
	t.Parallel()
	f := newTemplateWithRules(t)
	f.owner.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"automation_rules_per_list": 1, "automation_actions_per_rule": 2})

	newBoard := id(f.owner.expect(http.StatusCreated, "POST", "/api/boards", obj{"template_id": f.boardID}))
	rules := f.rulesOf(f.owner, listsOf(t, f.owner, newBoard)["To do"])
	if len(rules) != 2 || len(objsOf(t, rules[0], "actions")) != 5 {
		t.Fatalf("the copy has what the template has: %v", rules)
	}
}

func TestATemplateIsTooBigToCopyWhenItsRulesAndActionsAreCounted(t *testing.T) {
	t.Parallel()
	counts := budgets.Default()
	counts.TemplateRows = 6
	f := newAutomationFixture(t, withOptions(func(o *api.Options) { o.Budgets = counts }))
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"is_template": true})
	f.addCard(f.todo, "One")
	// A card, a rule and four actions are six rows.
	f.addRule(f.owner, f.todo, f.automationActions(4)...)
	f.owner.expect(http.StatusCreated, "POST", "/api/boards", obj{"template_id": f.boardID})

	// One more action, and a rule on an archived list does not count.
	f.owner.expect(http.StatusOK, "PUT", "/api/automations/"+f.ruleIDs(f.todo)[0], obj{"actions": f.automationActions(5)})
	body := f.owner.expect(http.StatusBadRequest, "POST", "/api/boards", obj{"template_id": f.boardID})
	if message := strOf(t, body, "error"); message != "the template is too big to copy: at most 6 cards, checklists, items, labels on cards, automation rules and actions and 16777216 bytes of text" {
		t.Fatalf("the message names the rules and actions: %q", message)
	}
	f.owner.expect(http.StatusOK, "PUT", "/api/automations/"+f.ruleIDs(f.todo)[0], obj{"actions": f.automationActions(4)})
	archived := createList(f.owner, f.boardID, "Old")
	f.addRule(f.owner, archived, f.automationActions(9)...)
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+archived, obj{"archived": true})
	f.owner.expect(http.StatusCreated, "POST", "/api/boards", obj{"template_id": f.boardID})
}
