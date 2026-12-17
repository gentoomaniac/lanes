package api_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/api"
)

// addTeamMember registers a person and makes them a plain member of the team, which makes them an
// editor of its boards.
func (f teamAutomationFixture) addTeamMember(name string) *client {
	member := f.e.register(name)
	f.owner.expect(http.StatusCreated, "POST", "/api/teams/"+f.team+"/members", obj{"user_id": member.id, "role": "member"})
	return member
}

// expectRanAsTheTeam checks the "automation ran" entry of the card: nobody's, and naming the list
// and the two people who set the rule up.
func (f teamAutomationFixture) expectRanAsTheTeam(cardID string, setUpBy, changedBy *client) {
	f.e.t.Helper()
	for _, item := range f.activityOf(cardID) {
		if item["kind"] != "automation_ran" {
			continue
		}
		data := objOf(f.e.t, item, "data")
		if item["user_id"] != nil || data["automation_list_id"] != f.todo || data["list_id"] != f.todo ||
			objOf(f.e.t, data, "set_up_by")["id"] != setUpBy.id || objOf(f.e.t, data, "changed_by")["id"] != changedBy.id ||
			objOf(f.e.t, data, "set_up_by")["name"] == "" {
			f.e.t.Fatalf("the run entry is the team's, with the list and both authors: %v", item)
		}
		return
	}
	f.e.t.Fatalf("card %s has no run entry", cardID)
}

// A rule of a team board does not depend on the person who saved it: whatever happens to them, it
// runs, is not paused and is credited to nobody. The same losses pause a rule on a personal board
// (TestAutomationStopsWhenItsOwnerLosesTheRight).
func TestTeamAutomationKeepsRunningWhenItsAuthorLosesTheirRights(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		lose func(f teamAutomationFixture)
	}{
		{"removed from the team", func(f teamAutomationFixture) {
			f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+f.team+"/members/"+f.member.id, nil)
		}},
		{"a viewer who is no team member", func(f teamAutomationFixture) {
			f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+f.team+"/members/"+f.member.id, nil)
			f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/members", obj{"user_id": f.member.id, "role": "viewer"})
		}},
		{"deactivated", func(f teamAutomationFixture) {
			f.owner.expect(http.StatusOK, "PATCH", "/api/admin/users/"+f.member.id, obj{"deactivated": true})
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newTeamAutomationFixture(t)
			f.putRule(f.member, http.StatusOK, f.todo, f.markerAction("✅"), obj{"kind": "move", "list_id": f.done})
			c.lose(f)

			created := f.createIn(f.owner, f.todo, "After")
			if created["list_id"] != f.done || created["marker"] != "✅" {
				t.Fatalf("the rule ran as the team: %v", created)
			}
			f.expectRanAsTheTeam(id(created), f.member, f.member)
			moved := f.activityOf(id(created))[1]
			if moved["kind"] != "card_moved" || moved["user_id"] != nil || objOf(t, moved, "data")["automation_list_id"] != f.todo {
				t.Fatalf("the move is nobody's and names the list: %v", moved)
			}
			rule := f.ruleOf(f.owner, f.todo)
			if rule["paused"] != false || rule["paused_reason"] != nil || objOf(t, rule, "created_by")["id"] != f.member.id || objOf(t, rule, "updated_by")["id"] != f.member.id {
				t.Fatalf("the listing is not paused and names the authors: %v", rule)
			}
			if flags := f.listInView(f.owner, f.todo); flags["has_automation"] != true || flags["automation_paused"] != false {
				t.Fatalf("the bolt of the list: %v", flags)
			}
		})
	}
}

// A row of a bot that was retired (the API refuses a rule from a bot, so it is put in by SQL) runs
// on a team board as well: nothing about its author is checked.
func TestTeamAutomationOfARetiredBotRuns(t *testing.T) {
	t.Parallel()
	f := newTeamAutomationFixture(t)
	botID, _ := newBot(t, f.e, f.owner, "Triage", "")
	f.e.exec(`INSERT INTO list_automations (list_id, position, created_by, updated_by) VALUES ($1, 0, $2, $2)`, f.todo, botID)
	f.e.exec(`INSERT INTO list_automation_actions (rule_id, position, kind, marker) SELECT id, 0, 'set_marker', '✅' FROM list_automations WHERE list_id = $1`, f.todo)
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/bots/"+botID, nil)

	if got := f.createIn(f.owner, f.todo, "After"); got["marker"] != "✅" {
		t.Fatalf("the rule of a retired bot on a team board: %v", got)
	}
}

// Every editor of a team board may change and remove its automation, also those who are not in the
// team, and becomes its last saver; a viewer may not.
func TestEveryEditorOfATeamBoardMayChangeItsAutomation(t *testing.T) {
	t.Parallel()
	f := newTeamAutomationFixture(t)
	outsider := f.e.register("outsider")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/members", obj{"user_id": outsider.id, "role": "editor"})
	viewer := f.e.register("viewer")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/members", obj{"user_id": viewer.id, "role": "viewer"})
	created := f.putRule(f.member, http.StatusOK, f.todo, f.markerAction("✅"))

	changed := outsider.expect(http.StatusOK, "PUT", "/api/automations/"+id(created), obj{"actions": []obj{f.markerAction("🔥")}})
	if objOf(t, changed, "updated_by")["id"] != outsider.id || objOf(t, changed, "created_by")["id"] != f.member.id {
		t.Fatalf("the outsider is the last saver, the member the first: %v", changed)
	}
	outsider.expect(http.StatusOK, "PUT", listCleanupPath(f.todo), obj{"days": 5})
	viewer.expect(http.StatusForbidden, "POST", f.rulesPath(f.todo), obj{"actions": []obj{f.markerAction("💥")}})
	viewer.expect(http.StatusForbidden, "PUT", "/api/automations/"+id(created), obj{"actions": []obj{f.markerAction("💥")}})
	viewer.expect(http.StatusForbidden, "PUT", listCleanupPath(f.todo), obj{"days": 5})
	viewer.expect(http.StatusForbidden, "DELETE", "/api/automations/"+id(created), nil)
	outsider.expectStatus(http.StatusNoContent, "DELETE", "/api/automations/"+id(created), nil)
	outsider.expectStatus(http.StatusNoContent, "DELETE", listCleanupPath(f.todo), nil)
	f.expectNoRule(f.todo)
}

// Who is told of what a team's rule does: the watchers of the target list, the person who was
// added, and the last saver of the rule like any watcher; not the person whose request caused it,
// who is the one the entries leave out now that nobody is the actor.
func TestTeamAutomationNotifiesLikeAPersonsChangeExceptForWhoCausedIt(t *testing.T) {
	t.Parallel()
	f := newTeamAutomationFixture(t)
	trigger := f.addTeamMember("trigger")
	watcher := f.addTeamMember("watcher")
	for _, c := range []*client{f.member, trigger, watcher} {
		c.expectStatus(http.StatusNoContent, "PUT", "/api/lists/"+f.done+"/watch", nil)
	}
	f.putRule(f.member, http.StatusOK, f.todo,
		obj{"kind": "add_member", "user_id": watcher.id}, obj{"kind": "add_member", "user_id": trigger.id}, obj{"kind": "move", "list_id": f.done})
	count := func(c *client) int { return len(f.e.notificationKindsInDB(c.id)) }
	before := map[*client]int{f.member: count(f.member), trigger: count(trigger), watcher: count(watcher)}

	f.createIn(trigger, f.todo, "Caused by trigger")

	if got := f.e.notificationKindsInDB(watcher.id)[before[watcher]:]; !slices.Equal(got, []string{"card_member_added", "card_moved"}) {
		t.Errorf("the watcher is told of the move and of being added: %v", got)
	}
	if got := f.e.notificationKindsInDB(f.member.id)[before[f.member]:]; !slices.Equal(got, []string{"card_moved"}) {
		t.Errorf("the last saver is told like any watcher: %v", got)
	}
	if got := f.e.notificationKindsInDB(trigger.id)[before[trigger]:]; len(got) != 0 {
		t.Errorf("the person who caused it is told of nothing, not of the move and not of being added: %v", got)
	}
}

// What a run may do is bounded by the board and the code, not by a person: a person who left is
// not added, a list or label of another board of the team is not a target (the API refuses it, and
// a row that SQL put in is skipped), and copies are charged to whoever triggers the rule, not to
// its author.
func TestTeamAutomationChecksItsTargetsAtRunTime(t *testing.T) {
	t.Parallel()
	lim := api.DefaultLimits()
	lim.CardCopiesPerUserPerHour = 1
	f := newTeamAutomationFixture(t, withLimits(lim))
	leaver := f.addTeamMember("leaver")
	otherBoard := id(f.owner.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Other board of the team", "owner_team_id": f.team}))
	otherList := createList(f.owner, otherBoard, "Elsewhere")
	otherLabel := id(objsOf(t, f.owner.expect(http.StatusOK, "GET", "/api/boards/"+otherBoard, nil), "labels")[0])

	// The API refuses a target on another board of the same team, with the same message as for a personal board.
	f.owner.expect(http.StatusBadRequest, "POST", f.rulesPath(f.todo), obj{"actions": []obj{{"kind": "move", "list_id": otherList}}})
	f.owner.expect(http.StatusBadRequest, "POST", f.rulesPath(f.todo), obj{"actions": []obj{{"kind": "copy", "list_id": otherList}}})
	f.owner.expect(http.StatusBadRequest, "POST", f.rulesPath(f.todo), obj{"actions": []obj{{"kind": "add_label", "label_id": otherLabel}}})

	f.putRule(f.member, http.StatusOK, f.todo, obj{"kind": "add_member", "user_id": leaver.id}, obj{"kind": "copy", "list_id": f.third}, obj{"kind": "move", "list_id": f.done})
	f.e.exec(`INSERT INTO list_automation_actions (rule_id, position, kind, target_list_id, placement) SELECT id, 5, 'move', $2, 'bottom' FROM list_automations WHERE list_id = $1`, f.todo, otherList)
	f.e.exec(`INSERT INTO list_automation_actions (rule_id, position, kind, label_id) SELECT id, 6, 'add_label', $2 FROM list_automations WHERE list_id = $1`, f.todo, otherLabel)
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+f.team+"/members/"+leaver.id, nil)

	first := f.createIn(f.owner, f.todo, "First")
	// The rows that SQL put in come last and must not reach another board.
	got := f.stepsOf(id(first))
	if len(got) != 5 || !slices.Equal(got[:4], []string{"add_member: not a member of this board", "copy", "move", "move: the list does not exist"}) || !strings.HasPrefix(got[4], "add_label: ") {
		t.Fatalf("steps of the first arrival: %v", got)
	}
	if labels := labelIDsOf(t, f.card(id(first))); len(labels) != 0 {
		t.Fatalf("the label of the other board was not added: %v", labels)
	}
	if got := f.cardsIn(f.third); len(got) != 1 {
		t.Fatalf("the copy was made on this board: %v", got)
	}
	if n := f.e.count(`SELECT count(*) FROM cards WHERE board_id = $1`, otherBoard); n != 0 {
		t.Fatalf("nothing reached the other board of the team: %d cards", n)
	}
	if got := listOf(t, f.card(id(first)), "members"); len(got) != 0 {
		t.Fatalf("the leaver was not added: %v", got)
	}

	// The copy allowance is one per user and hour: the owner's arrival has its own, the second
	// arrival of the same user has none left. The author never triggered anything and paid nothing.
	second := f.createIn(f.owner, f.todo, "Second")
	if got := f.stepsOf(id(second)); len(got) < 2 || got[1] != "copy: too many cards created from copies" {
		t.Fatalf("the allowance of the triggering user is used up: %v", got)
	}
	other := f.addTeamMember("other")
	third := f.createIn(other, f.todo, "Third")
	if got := f.stepsOf(id(third)); len(got) < 2 || got[1] != "copy" {
		t.Fatalf("somebody else triggers it with their own allowance: %v", got)
	}
}

// A card that moves out of an inbox into a team board runs the team's rule as the team, with the
// allowance of the person whose inbox it is.
func TestACardFromAnInboxRunsTheRulesOfATeamBoard(t *testing.T) {
	t.Parallel()
	f := newTeamAutomationFixture(t)
	f.putRule(f.member, http.StatusOK, f.todo, f.markerAction("📥"))
	cardID := addToInbox(f.member, obj{"title": "From the inbox"})

	moved := f.member.expect(http.StatusOK, "POST", "/api/inbox/cards/"+cardID+"/move", obj{"list_id": f.todo})
	if moved["marker"] != "📥" {
		t.Fatalf("the team's rule ran: %v", moved)
	}
	f.expectRanAsTheTeam(cardID, f.member, f.member)
}
