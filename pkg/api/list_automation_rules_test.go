package api_test

import (
	"net/http"
	"slices"
	"testing"
)

func (f automationFixture) rulesPath(listID string) string {
	return "/api/lists/" + listID + "/automations"
}

// allowRules lets a list have n rules, as an instance admin.
func (f automationFixture) allowRules(n int) {
	f.owner.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"automation_rules_per_list": n})
}

// addRule adds a rule as c, which must be allowed to.
func (f automationFixture) addRule(c *client, listID string, actions ...obj) obj {
	return c.expect(http.StatusCreated, "POST", f.rulesPath(listID), obj{"actions": actions})
}

func (f automationFixture) rulesOf(c *client, listID string) []obj {
	return objsOf(f.e.t, c.expect(http.StatusOK, "GET", f.rulesPath(listID), nil), "rules")
}

// ruleIDs returns the ids of the list's rules in the order they run.
func (f automationFixture) ruleIDs(listID string) []string {
	ids := []string{}
	for _, rule := range f.rulesOf(f.owner, listID) {
		ids = append(ids, id(rule))
	}
	return ids
}

// runsOf returns the "automation ran" entries of the card, newest first.
func (f automationFixture) runsOf(cardID string) []obj {
	runs := []obj{}
	for _, item := range f.activityOf(cardID) {
		if item["kind"] == "automation_ran" {
			runs = append(runs, item)
		}
	}
	return runs
}

func TestAutomationRulesAreAddedReplacedAndRemoved(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.allowRules(3)
	stream := f.owner.mustOpenStream(f.boardID)

	empty := f.owner.expect(http.StatusOK, "GET", f.rulesPath(f.todo), nil)
	if rules := listOf(t, empty, "rules"); rules == nil || len(rules) != 0 {
		t.Fatalf("a list without rules answers an empty list: %v", empty)
	}
	if limits := objOf(t, empty, "limits"); limits["rules"] != float64(3) || limits["actions_per_rule"] != float64(10) || limits["copies"] != float64(3) {
		t.Fatalf("the limits: %v", limits)
	}

	first := f.addRule(f.editor, f.todo, f.markerAction("✅"))
	if event := stream.next(); event["type"] != "list.updated" || event["list_id"] != f.todo {
		t.Fatalf("adding tells the board: %v", event)
	}
	second := f.addRule(f.owner, f.todo, f.markerAction("🔥"))
	if objOf(t, first, "set_by")["id"] != f.editor.id || objOf(t, second, "set_by")["id"] != f.owner.id {
		t.Fatalf("each rule is its saver's: %v %v", first, second)
	}
	if got := f.ruleIDs(f.todo); !slices.Equal(got, []string{id(first), id(second)}) {
		t.Fatalf("new rules go to the end: %v", got)
	}

	replaced := f.owner.expect(http.StatusOK, "PUT", "/api/automations/"+id(first), obj{"actions": []obj{f.markerAction("🎉")}})
	if objOf(t, replaced, "set_by")["id"] != f.owner.id || objsOf(t, replaced, "actions")[0]["marker"] != "🎉" || id(replaced) != id(first) {
		t.Fatalf("replacing makes the caller the setter and keeps the place: %v", replaced)
	}
	stream.next()
	stream.next()
	if got := f.rulesOf(f.editor, f.todo); objOf(t, got[1], "set_by")["id"] != f.owner.id || len(got) != 2 {
		t.Fatalf("the other rule is untouched: %v", got)
	}

	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/automations/"+id(first), nil)
	if event := stream.next(); event["type"] != "list.updated" {
		t.Fatalf("removing tells the board: %v", event)
	}
	if got := f.ruleIDs(f.todo); !slices.Equal(got, []string{id(second)}) {
		t.Fatalf("what is left: %v", got)
	}
	f.owner.expect(http.StatusNotFound, "PUT", "/api/automations/"+id(first), obj{"actions": []obj{f.markerAction("🔥")}})
	f.owner.expect(http.StatusNotFound, "DELETE", "/api/automations/"+id(first), nil)
	stream.expectNoEvent()
}

func TestAutomationRulesStopAtTheLimitAndLoweringItKeepsWhatExists(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.expectOneRuleByDefault(t)
	f.allowRules(3)
	for range 3 {
		f.addRule(f.owner, f.todo, f.markerAction("✅"))
	}
	f.owner.expect(http.StatusBadRequest, "POST", f.rulesPath(f.todo), obj{"actions": []obj{f.markerAction("✅")}})

	f.allowRules(1)
	if got := len(f.ruleIDs(f.todo)); got != 3 {
		t.Fatalf("lowering removes nothing: %d rules", got)
	}
	if got := f.createIn(f.owner, f.todo, "Runs all"); len(f.runsOf(id(got))) != 3 {
		t.Fatalf("and the rules still run: %v", f.activityKindsOf(id(got)))
	}
	// An existing rule can still be replaced, also while the list has more rules than allowed.
	f.owner.expect(http.StatusOK, "PUT", "/api/automations/"+f.ruleIDs(f.todo)[0], obj{"actions": []obj{f.markerAction("🔥")}})
	f.owner.expect(http.StatusBadRequest, "POST", f.rulesPath(f.todo), obj{"actions": []obj{f.markerAction("🔥")}})
	f.addRule(f.owner, f.done, f.markerAction("✅"))
}

// expectOneRuleByDefault checks that a list may have one rule until an admin allows more.
func (f automationFixture) expectOneRuleByDefault(t *testing.T) {
	t.Helper()
	f.addRule(f.owner, f.todo, f.markerAction("✅"))
	f.owner.expect(http.StatusBadRequest, "POST", f.rulesPath(f.todo), obj{"actions": []obj{f.markerAction("🔥")}})
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/automations/"+f.ruleIDs(f.todo)[0], nil)
}

func TestAutomationRulesAreSavedByEditorsAndReadByMembers(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.allowRules(2)
	viewer := f.e.register("viewer")
	f.addBoardMember(viewer, "viewer")
	reader := f.e.register("reader")
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, f.owner.makeWorld())
	botID, token := newBot(t, f.e, f.owner, "Triage", "")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/members", obj{"user_id": botID, "role": "editor"})
	rule := id(f.addRule(f.owner, f.todo, f.markerAction("✅")))
	second := id(f.addRule(f.owner, f.todo, f.markerAction("🎉")))
	body := obj{"actions": []obj{f.markerAction("🔥")}}

	for _, c := range []*client{viewer, reader} {
		c.expect(http.StatusForbidden, "POST", f.rulesPath(f.todo), body)
		c.expect(http.StatusForbidden, "PUT", "/api/automations/"+rule, body)
		c.expect(http.StatusForbidden, "PUT", f.rulesPath(f.todo)+"/order", obj{"rule_ids": []string{rule}})
		c.expectStatus(http.StatusForbidden, "DELETE", "/api/automations/"+rule, nil)
	}
	viewer.expect(http.StatusOK, "GET", f.rulesPath(f.todo), nil)
	reader.expect(http.StatusForbidden, "GET", f.rulesPath(f.todo), nil)
	if flags := f.listInView(reader, f.todo); flags["has_automation"] != true {
		t.Fatalf("everybody who sees the board sees the bolt: %v", flags)
	}

	// A bot cannot make a rule its own or change which rules run first, but may take one away.
	if status, _ := f.e.withToken(token, "PUT", f.rulesPath(f.todo)+"/order", obj{"rule_ids": []string{second, rule}}); status != http.StatusForbidden {
		t.Fatalf("a bot orders the rules: %d", status)
	}
	if got := f.ruleIDs(f.todo); !slices.Equal(got, []string{rule, second}) {
		t.Fatalf("the order is unchanged: %v", got)
	}
	if status, _ := f.e.withToken(token, "POST", f.rulesPath(f.todo), body); status != http.StatusForbidden {
		t.Fatalf("a bot adds a rule: %d", status)
	}
	if status, _ := f.e.withToken(token, "PUT", "/api/automations/"+rule, body); status != http.StatusForbidden {
		t.Fatalf("a bot replaces a rule: %d", status)
	}
	if status, _ := f.e.withToken(token, "DELETE", "/api/automations/"+rule, nil); status != http.StatusNoContent {
		t.Fatalf("a bot removes a rule: %d", status)
	}
}

func TestAutomationRulesRefuseWhatNoRuleCanDoAndUnknownIds(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.allowRules(3)
	const unknown = "6f1e4b1e-0000-4000-8000-000000000000"
	body := obj{"actions": []obj{f.markerAction("✅")}}

	f.owner.expect(http.StatusNotFound, "PUT", "/api/automations/"+unknown, body)
	f.owner.expect(http.StatusNotFound, "DELETE", "/api/automations/"+unknown, nil)
	f.owner.expect(http.StatusNotFound, "PUT", "/api/automations/not-an-id", body)
	f.owner.expect(http.StatusNotFound, "POST", f.rulesPath(unknown), body)
	f.owner.expect(http.StatusNotFound, "GET", f.rulesPath(unknown), nil)
	f.owner.expect(http.StatusNotFound, "PUT", f.rulesPath(unknown)+"/order", obj{"rule_ids": []string{}})
	for name, actions := range map[string][]obj{
		"no actions":    {},
		"two moves":     {{"kind": "move", "list_id": f.done}, {"kind": "move", "list_id": f.third}},
		"the list":      {{"kind": "move", "list_id": f.todo}},
		"a bad kind":    {{"kind": "explode"}},
		"too many acts": slices.Repeat([]obj{f.markerAction("✅")}, 11),
	} {
		t.Run(name, func(t *testing.T) {
			f.owner.expect(http.StatusBadRequest, "POST", f.rulesPath(f.todo), obj{"actions": actions})
		})
	}

	// The copies of all rules of a list together stay within the limit.
	copies := func(n int) []obj {
		return slices.Repeat([]obj{{"kind": "copy", "list_id": f.done}}, n)
	}
	first := id(f.addRule(f.owner, f.todo, copies(2)...))
	f.owner.expect(http.StatusBadRequest, "POST", f.rulesPath(f.todo), obj{"actions": copies(2)})
	second := id(f.addRule(f.owner, f.todo, copies(1)...))
	f.owner.expect(http.StatusBadRequest, "PUT", "/api/automations/"+second, obj{"actions": copies(2)})
	f.owner.expect(http.StatusOK, "PUT", "/api/automations/"+first, obj{"actions": copies(2)})
	f.owner.expect(http.StatusOK, "PUT", "/api/automations/"+second, obj{"actions": copies(1)})
}

func TestAutomationOrderRouteSetsTheOrderAndDeletesEmptyRulesFirst(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.allowRules(4)
	a := id(f.addRule(f.owner, f.todo, f.markerAction("✅")))
	b := id(f.addRule(f.owner, f.todo, f.markerAction("🔥")))
	c := id(f.addRule(f.owner, f.todo, f.markerAction("🎉")))
	// The last action of a rule goes with its label: the rule is empty and hidden.
	doomed := id(f.addRule(f.owner, f.todo, obj{"kind": "add_label", "label_id": f.label}))
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/labels/"+f.label, nil)
	if got := f.ruleIDs(f.todo); slices.Contains(got, doomed) || len(got) != 3 {
		t.Fatalf("an empty rule is hidden: %v", got)
	}
	otherList := id(f.addRule(f.owner, f.done, f.markerAction("🔥")))
	stream := f.owner.mustOpenStream(f.boardID)

	orderPath := f.rulesPath(f.todo) + "/order"
	for name, ids := range map[string][]string{
		"a rule missing":     {a, b},
		"a rule twice":       {a, b, b},
		"a rule too many":    {a, b, c, a},
		"an unknown rule":    {a, b, "6f1e4b1e-0000-4000-8000-000000000000"},
		"not ids":            {a, b, "c"},
		"the empty rule":     {a, b, c, doomed},
		"nothing":            {},
		"a rule of the list": {otherList, a, b},
	} {
		t.Run(name, func(t *testing.T) {
			f.owner.expect(http.StatusBadRequest, "PUT", orderPath, obj{"rule_ids": ids})
		})
	}
	stream.expectNoEvent()
	if got := f.ruleIDs(f.todo); !slices.Equal(got, []string{a, b, c}) {
		t.Fatalf("a refused order changes nothing: %v", got)
	}

	answered := f.owner.expect(http.StatusOK, "PUT", orderPath, obj{"rule_ids": []string{c, a, b}})
	if got := objsOf(t, answered, "rules"); id(got[0]) != c || id(got[1]) != a || id(got[2]) != b {
		t.Fatalf("the answer is the new order: %v", got)
	}
	if event := stream.next(); event["type"] != "list.updated" || event["list_id"] != f.todo {
		t.Fatalf("ordering tells the board: %v", event)
	}
	if got := f.ruleIDs(f.todo); !slices.Equal(got, []string{c, a, b}) {
		t.Fatalf("the order: %v", got)
	}
	var rows int
	if err := f.owner.pool.QueryRow(t.Context(), `SELECT count(*) FROM list_automations WHERE list_id = $1`, f.todo).Scan(&rows); err != nil || rows != 3 {
		t.Fatalf("the empty rule is deleted by the order route: %d rows, %v", rows, err)
	}
}

func TestAddingARuleDeletesTheListsEmptyRulesFirst(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.addRule(f.owner, f.todo, obj{"kind": "add_label", "label_id": f.label})
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/labels/"+f.label, nil)
	if got := f.ruleIDs(f.todo); len(got) != 0 {
		t.Fatalf("hidden: %v", got)
	}
	// With the default of one rule per list, the empty rule does not count against the limit.
	f.addRule(f.owner, f.todo, f.markerAction("✅"))
	if got := f.ruleIDs(f.todo); len(got) != 1 {
		t.Fatalf("the new rule: %v", got)
	}
}

func TestTheOldAutomationRoutesActOnTheFirstRule(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.allowRules(2)
	first := id(f.addRule(f.owner, f.todo, f.markerAction("✅")))
	second := id(f.addRule(f.owner, f.todo, f.markerAction("🔥")))

	if got := f.owner.expect(http.StatusOK, "GET", f.automationPath(f.todo), nil); id(got) != first {
		t.Fatalf("GET: %v", got)
	}
	f.putRule(f.editor, http.StatusOK, f.todo, f.markerAction("🎉"))
	if got := f.rulesOf(f.owner, f.todo); id(got[0]) != first || got[0]["set_by"].(obj)["id"] != f.editor.id || id(got[1]) != second || got[1]["set_by"].(obj)["id"] != f.owner.id {
		t.Fatalf("PUT replaces the first and leaves the other: %v", got)
	}
	f.owner.expectStatus(http.StatusNoContent, "DELETE", f.automationPath(f.todo), nil)
	if got := f.ruleIDs(f.todo); !slices.Equal(got, []string{second}) {
		t.Fatalf("DELETE removes the first: %v", got)
	}
}

func TestEachRuleRunsAsItsOwnSetterInOrder(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.allowRules(2)
	first := id(f.addRule(f.editor, f.todo, f.markerAction("🔥"), obj{"kind": "add_label", "label_id": f.label}))
	second := id(f.addRule(f.owner, f.todo, obj{"kind": "clear_marker"}, obj{"kind": "move", "list_id": f.done}))

	card := id(f.createIn(f.editor, f.todo, "Both"))
	got := f.card(card)
	if got["list_id"] != f.done || got["marker"] != nil || len(labelIDsOf(t, got)) != 1 {
		t.Fatalf("the second rule sees what the first did: %v", got)
	}
	runs := f.runsOf(card)
	if len(runs) != 2 || runs[0]["user_id"] != f.owner.id || runs[1]["user_id"] != f.editor.id {
		t.Fatalf("each entry has the actor of its rule: %v", runs)
	}
	if objOf(t, runs[0], "data")["rule_id"] != second || objOf(t, runs[1], "data")["rule_id"] != first {
		t.Fatalf("and the id of its rule: %v", runs)
	}
	moved := f.activityOf(card)[1]
	if moved["kind"] != "card_moved" || moved["user_id"] != f.owner.id {
		t.Fatalf("the move is the setter's of the rule that moved: %v", moved)
	}
}

func TestAPausedRuleIsSkippedAndTheOthersRun(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.allowRules(2)
	f.addRule(f.editor, f.todo, f.markerAction("🔥"))
	second := id(f.addRule(f.owner, f.todo, obj{"kind": "add_label", "label_id": f.label}))
	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID+"/members/"+f.editor.id, obj{"role": "viewer"})

	if flags := f.listInView(f.owner, f.todo); flags["has_automation"] != true || flags["automation_paused"] != true {
		t.Fatalf("one of two rules paused shows: %v", flags)
	}
	rules := f.rulesOf(f.owner, f.todo)
	if rules[0]["paused"] != true || rules[0]["paused_reason"] != "not_editor" || rules[1]["paused"] != false {
		t.Fatalf("which one: %v", rules)
	}
	created := f.createIn(f.owner, f.todo, "One runs")
	runs := f.runsOf(id(created))
	if created["marker"] != nil || len(labelIDsOf(t, created)) != 1 || len(runs) != 1 || objOf(t, runs[0], "data")["rule_id"] != second {
		t.Fatalf("the second ran alone: %v %v", created, runs)
	}
}

func TestRulesAfterOneThatMovesOrArchivesDoNotRun(t *testing.T) {
	t.Parallel()
	endings := map[string]func(f automationFixture) obj{
		"moves":    func(f automationFixture) obj { return obj{"kind": "move", "list_id": f.done} },
		"archives": func(automationFixture) obj { return obj{"kind": "archive"} },
	}
	for name, ending := range endings {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newAutomationFixture(t)
			f.allowRules(3)
			first := id(f.addRule(f.owner, f.todo, f.markerAction("✅"), ending(f)))
			f.addRule(f.editor, f.todo, f.markerAction("🔥"))
			f.addRule(f.editor, f.todo, obj{"kind": "add_label", "label_id": f.label})

			card := id(f.createIn(f.owner, f.todo, "Ended"))
			runs := f.runsOf(card)
			if len(runs) != 1 || objOf(t, runs[0], "data")["rule_id"] != first {
				t.Fatalf("one entry, the first rule's: %v", runs)
			}
			if got := f.card(card); got["marker"] != "✅" || len(labelIDsOf(t, got)) != 0 {
				t.Fatalf("what the later rules would have done is not there: %v", got)
			}
		})
	}
}

func TestARuleWhoseMoveIsSkippedLeavesTheCardForTheNextRule(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.allowRules(2)
	f.addRule(f.owner, f.todo, obj{"kind": "move", "list_id": f.third})
	f.addRule(f.owner, f.todo, f.markerAction("✅"))
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.third, obj{"archived": true})

	card := id(f.createIn(f.owner, f.todo, "Stays"))
	if got := f.card(card); got["list_id"] != f.todo || got["marker"] != "✅" || len(f.runsOf(card)) != 2 {
		t.Fatalf("the second rule ran: %v %v", got, f.activityKindsOf(card))
	}
}
