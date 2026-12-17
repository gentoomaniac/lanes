package api_test

import (
	"net/http"
	"testing"
)

// automationFixture is a board with three lists, a label and a second editor.
type automationFixture struct {
	boardFixture
	e      *env
	editor *client
	label  string
	third  string
}

func newAutomationFixture(t *testing.T, options ...envOption) automationFixture {
	e := newEnv(t, options...)
	f := automationFixture{boardFixture: newBoardFixture(e), e: e, editor: e.register("editor")}
	f.addBoardMember(f.editor, "editor")
	f.third = createList(f.owner, f.boardID, "Later")
	f.label = id(objsOf(t, f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil), "labels")[0])
	return f
}

// ruleOf returns the first rule of the list as c, which must be allowed to read it.
func (f automationFixture) ruleOf(c *client, listID string) obj {
	f.e.t.Helper()
	rules := f.rulesOf(c, listID)
	if len(rules) == 0 {
		f.e.t.Fatalf("list %s has no rule", listID)
	}
	return rules[0]
}

// expectNoRule checks that the list has no rule.
func (f automationFixture) expectNoRule(listID string) {
	f.e.t.Helper()
	if rules := f.rulesOf(f.owner, listID); len(rules) != 0 {
		f.e.t.Fatalf("list %s has rules: %v", listID, rules)
	}
}

// firstRulePath is the path of the first rule of the list.
func (f automationFixture) firstRulePath(listID string) string {
	f.e.t.Helper()
	return "/api/automations/" + id(f.ruleOf(f.owner, listID))
}

// listInView returns the list as the board view shows it.
func (f automationFixture) listInView(c *client, listID string) obj {
	for _, l := range objsOf(f.e.t, c.expect(http.StatusOK, "GET", f.boardViewPath, nil), "lists") {
		if l["id"] == listID {
			return l
		}
	}
	f.e.t.Fatalf("list %s is not in the board view", listID)
	return nil
}

// putRule saves the actions as c as the first rule of the list, which it makes when there is
// none, and expects the status (200 for a rule that is made as well as for one that is replaced).
func (f automationFixture) putRule(c *client, status int, listID string, actions ...obj) obj {
	body := obj{"actions": actions}
	if rules := f.rulesOf(f.owner, listID); len(rules) > 0 {
		return c.expect(status, "PUT", "/api/automations/"+id(rules[0]), body)
	}
	if status == http.StatusOK {
		status = http.StatusCreated
	}
	return c.expect(status, "POST", f.rulesPath(listID), body)
}

func (f automationFixture) markerAction(marker string) obj {
	return obj{"kind": "set_marker", "marker": marker}
}

func TestAutomationIsSavedReplacedAndDeleted(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	stream := f.owner.mustOpenStream(f.boardID)

	f.expectNoRule(f.todo)
	if flags := f.listInView(f.owner, f.todo); flags["has_automation"] != false || flags["automation_paused"] != false {
		t.Fatalf("a list without a rule: %v", flags)
	}

	saved := f.putRule(f.owner, http.StatusOK, f.todo,
		obj{"kind": "add_label", "label_id": f.label},
		f.markerAction("✅"),
		obj{"kind": "set_due", "days": 3},
		obj{"kind": "complete_due"},
		obj{"kind": "move", "list_id": f.done})
	if event := stream.next(); event["type"] != "list.updated" || event["list_id"] != f.todo {
		t.Fatalf("saving tells the board: %v", event)
	}
	actions := objsOf(t, saved, "actions")
	kinds := []string{}
	for _, action := range actions {
		kinds = append(kinds, strOf(t, action, "kind"))
	}
	if len(kinds) != 5 || kinds[0] != "add_label" || kinds[1] != "set_marker" || kinds[2] != "set_due" || kinds[3] != "complete_due" || kinds[4] != "move" {
		t.Fatalf("the actions keep their order: %v", kinds)
	}
	if actions[0]["label_id"] != f.label || actions[2]["days"] != float64(3) || actions[4]["list_id"] != f.done {
		t.Fatalf("the parameters: %v", actions)
	}
	if setBy := objOf(t, saved, "updated_by"); setBy["id"] != f.owner.id || saved["paused"] != false {
		t.Fatalf("who it runs as: %v", saved)
	}
	if flags := f.listInView(f.owner, f.todo); flags["has_automation"] != true || flags["automation_paused"] != false {
		t.Fatalf("the board view shows the bolt: %v", flags)
	}

	f.putRule(f.owner, http.StatusOK, f.todo, f.markerAction("🔥"))
	replaced := f.ruleOf(f.owner, f.todo)
	if got := objsOf(t, replaced, "actions"); len(got) != 1 || got[0]["marker"] != "🔥" {
		t.Fatalf("a new rule replaces the old: %v", replaced)
	}
	stream.next()

	renamed := f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.todo, obj{"title": "Inbox"})
	if renamed["has_automation"] != true {
		t.Fatalf("a rename keeps the bolt: %v", renamed)
	}
	stream.next()

	rulePath := f.firstRulePath(f.todo)
	f.owner.expectStatus(http.StatusNoContent, "DELETE", rulePath, nil)
	if event := stream.next(); event["type"] != "list.updated" {
		t.Fatalf("removing tells the board: %v", event)
	}
	f.expectNoRule(f.todo)
	f.owner.expect(http.StatusNotFound, "DELETE", rulePath, nil)
	stream.expectNoEvent()
	if flags := f.listInView(f.owner, f.todo); flags["has_automation"] != false {
		t.Fatalf("the bolt is gone: %v", flags)
	}
}

func TestAutomationRefusesWhatCannotRun(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	archived := createList(f.owner, f.boardID, "Old")
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+archived, obj{"archived": true})
	otherBoard := createBoard(f.owner, obj{"title": "Elsewhere"})
	foreignList := createList(f.owner, otherBoard, "Foreign")
	foreignLabel := id(objsOf(t, f.owner.expect(http.StatusOK, "GET", "/api/boards/"+otherBoard, nil), "labels")[0])
	stranger := f.e.register("stranger")
	retiredBot, _ := newBot(t, f.e, f.owner, "Triage", "")
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/bots/"+retiredBot, nil)

	tooMany := []obj{}
	for range 11 {
		tooMany = append(tooMany, f.markerAction("✅"))
	}
	cases := map[string][]obj{
		"no actions":               {},
		"11 actions":               tooMany,
		"unknown kind":             {{"kind": "explode"}},
		"a missing parameter":      {{"kind": "move"}},
		"a parameter too many":     {{"kind": "archive", "days": 1}},
		"the wrong parameter":      {{"kind": "add_label", "list_id": f.done}},
		"two parameters":           {{"kind": "set_due", "days": 1, "marker": "✅"}},
		"two moves":                {{"kind": "move", "list_id": f.done}, {"kind": "move", "list_id": f.third}},
		"four copies":              {{"kind": "copy", "list_id": f.done}, {"kind": "copy", "list_id": f.done}, {"kind": "copy", "list_id": f.done}, {"kind": "copy", "list_id": f.done}},
		"the list itself":          {{"kind": "move", "list_id": f.todo}},
		"a list of another board":  {{"kind": "copy", "list_id": foreignList}},
		"an archived list":         {{"kind": "move", "list_id": archived}},
		"no list at all":           {{"kind": "move", "list_id": "not-an-id"}},
		"a label of another board": {{"kind": "add_label", "label_id": foreignLabel}},
		"a person outside":         {{"kind": "add_member", "user_id": stranger.id}},
		"a retired bot":            {{"kind": "add_member", "user_id": retiredBot}},
		"days below the range":     {{"kind": "set_due", "days": -1}},
		"days above the range":     {{"kind": "set_due", "days": 366}},
		"text as the marker":       {{"kind": "set_marker", "marker": "done"}},
		"two emoji as the marker":  {{"kind": "set_marker", "marker": "✅✅"}},
	}
	for name, actions := range cases {
		t.Run(name, func(t *testing.T) {
			f.owner.expect(http.StatusBadRequest, "POST", f.rulesPath(f.todo), obj{"actions": actions})
		})
	}
	f.expectNoRule(f.todo)

	f.putRule(f.owner, http.StatusOK, f.todo,
		obj{"kind": "copy", "list_id": f.done}, obj{"kind": "copy", "list_id": f.done}, obj{"kind": "copy", "list_id": f.done},
		obj{"kind": "add_member", "user_id": f.editor.id}, obj{"kind": "set_due", "days": 0}, obj{"kind": "set_due", "days": 365})
}

func TestAutomationIsSetByEditorsAndReadByMembers(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	viewer := f.e.register("viewer")
	f.addBoardMember(viewer, "viewer")
	reader := f.e.register("reader")
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, f.owner.makeWorld())
	f.putRule(f.owner, http.StatusOK, f.todo, f.markerAction("✅"))

	f.putRule(viewer, http.StatusForbidden, f.todo, f.markerAction("🔥"))
	f.putRule(reader, http.StatusForbidden, f.todo, f.markerAction("🔥"))
	viewer.expectStatus(http.StatusForbidden, "DELETE", f.firstRulePath(f.todo), nil)
	f.ruleOf(viewer, f.todo)
	reader.expect(http.StatusForbidden, "GET", f.rulesPath(f.todo), nil)
	if flags := f.listInView(reader, f.todo); flags["has_automation"] != true {
		t.Fatalf("everybody who sees the board sees the bolt: %v", flags)
	}

	taken := f.putRule(f.editor, http.StatusOK, f.todo, f.markerAction("🔥"))
	if setBy := objOf(t, taken, "updated_by"); setBy["id"] != f.editor.id || setBy["name"] != "editor" {
		t.Fatalf("the person who saved it last owns it: %v", setBy)
	}
	f.editor.expectStatus(http.StatusNoContent, "DELETE", f.firstRulePath(f.todo), nil)
}

func TestABotCannotSaveAnAutomationButMayRemoveOne(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	botID, token := newBot(t, f.e, f.owner, "Triage", "")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/members", obj{"user_id": botID, "role": "editor"})
	f.putRule(f.owner, http.StatusOK, f.todo, f.markerAction("✅"))

	status, _ := f.e.withToken(token, "PUT", f.firstRulePath(f.todo), obj{"actions": []obj{f.markerAction("🔥")}})
	if status != http.StatusForbidden {
		t.Fatalf("a bot saves a rule: %d", status)
	}
	if status, _ := f.e.withToken(token, "DELETE", f.firstRulePath(f.todo), nil); status != http.StatusNoContent {
		t.Fatalf("a bot removes a rule: %d", status)
	}
}

func TestAutomationIsPausedWhenItsOwnerCannotEditAnyMore(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	viewer := f.e.register("viewer")
	f.addBoardMember(viewer, "viewer")
	f.putRule(f.editor, http.StatusOK, f.todo, f.markerAction("✅"))

	check := func(when, reason string) {
		t.Helper()
		asEditor := f.ruleOf(f.owner, f.todo)
		if asEditor["paused"] != true || asEditor["paused_reason"] != reason {
			t.Fatalf("%s: editors see why: %v", when, asEditor)
		}
		asViewer := f.ruleOf(viewer, f.todo)
		if asViewer["paused"] != true || asViewer["paused_reason"] != nil {
			t.Fatalf("%s: others only see that it is paused: %v", when, asViewer)
		}
		if flags := f.listInView(viewer, f.todo); flags["has_automation"] != true || flags["automation_paused"] != true {
			t.Fatalf("%s: the board view says so: %v", when, flags)
		}
	}

	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID+"/members/"+f.editor.id, obj{"role": "viewer"})
	check("demoted to viewer", "not_editor")
	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID+"/members/"+f.editor.id, obj{"role": "editor"})
	if got := f.ruleOf(f.owner, f.todo); got["paused"] != false {
		t.Fatalf("an editor again: %v", got)
	}

	f.owner.expect(http.StatusOK, "PATCH", "/api/admin/users/"+f.editor.id, obj{"deactivated": true})
	check("deactivated", "inactive")
	f.owner.expect(http.StatusOK, "PATCH", "/api/admin/users/"+f.editor.id, obj{"deactivated": false})
	if got := f.ruleOf(f.owner, f.todo); got["paused"] != false {
		t.Fatalf("reactivated: %v", got)
	}

	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+f.boardID+"/members/"+f.editor.id, nil)
	check("removed from the board", "not_editor")
	taken := f.putRule(f.owner, http.StatusOK, f.todo, f.markerAction("✅"))
	if taken["paused"] != false || objOf(t, taken, "updated_by")["id"] != f.owner.id {
		t.Fatalf("saving again takes the rule over: %v", taken)
	}
}

func TestAutomationLosesTheActionsWhoseTargetIsDeleted(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	archived := createList(f.owner, f.boardID, "Old")
	f.putRule(f.owner, http.StatusOK, f.todo,
		obj{"kind": "add_label", "label_id": f.label}, obj{"kind": "move", "list_id": archived}, f.markerAction("✅"))
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+archived, obj{"archived": true})

	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/labels/"+f.label, nil)
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/lists/"+archived, nil)
	rule := f.ruleOf(f.owner, f.todo)
	if actions := objsOf(t, rule, "actions"); len(actions) != 1 || actions[0]["kind"] != "set_marker" {
		t.Fatalf("what is left: %v", actions)
	}

	// A rule that lost its last action is no rule.
	f.putRule(f.owner, http.StatusOK, f.todo, obj{"kind": "move", "list_id": f.third})
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.third, obj{"archived": true})
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/lists/"+f.third, nil)
	f.expectNoRule(f.todo)
	if flags := f.listInView(f.owner, f.todo); flags["has_automation"] != false {
		t.Fatalf("no bolt without actions: %v", flags)
	}
}
