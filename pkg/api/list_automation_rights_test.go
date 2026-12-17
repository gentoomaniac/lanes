package api_test

import (
	"net/http"
	"testing"
)

func TestOnlyEditorsCanTriggerAnAutomation(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	viewer := f.e.register("viewer")
	f.addBoardMember(viewer, "viewer")
	reader := f.e.register("reader")
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, f.owner.makeWorld())
	card := f.addCard(f.done, "Mine")
	f.putRuleAsOwner(f.todo, f.markerAction("✅"))

	for _, c := range []*client{viewer, reader} {
		c.expect(http.StatusForbidden, "POST", "/api/lists/"+f.todo+"/cards", obj{"title": "Nope"})
		c.expect(http.StatusForbidden, "POST", "/api/cards/"+card+"/move", obj{"list_id": f.todo, "index": 0})
	}
	if got := f.cardsIn(f.todo); len(got) != 0 || f.runOf(card) != nil {
		t.Fatalf("nothing happened: %v", got)
	}
}

// rightsLost is a way for the person who set a rule to lose the right it runs with.
type rightsLost struct {
	name   string
	reason string
	lose   func(t *testing.T, f automationFixture)
}

func TestAutomationStopsWhenItsOwnerLosesTheRight(t *testing.T) {
	t.Parallel()
	cases := []rightsLost{
		{"demoted to viewer", "not_editor", func(t *testing.T, f automationFixture) {
			f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID+"/members/"+f.editor.id, obj{"role": "viewer"})
		}},
		{"removed from the board", "not_editor", func(t *testing.T, f automationFixture) {
			f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+f.boardID+"/members/"+f.editor.id, nil)
		}},
		{"deactivated", "inactive", func(t *testing.T, f automationFixture) {
			f.owner.expect(http.StatusOK, "PATCH", "/api/admin/users/"+f.editor.id, obj{"deactivated": true})
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newAutomationFixture(t)
			f.putRule(f.editor, http.StatusOK, f.todo, f.markerAction("✅"), obj{"kind": "move", "list_id": f.done})
			c.lose(t, f)

			// The request still works: a card is made and a card moves, the rule just does not run.
			created := f.createIn(f.owner, f.todo, "Stays")
			moved := f.moveCardTo(f.owner, f.addCard(f.done, "Moves"), f.todo)
			if created["list_id"] != f.todo || created["marker"] != nil || moved["list_id"] != f.todo || moved["automation_ran"] != nil {
				t.Fatalf("the rule ran: %v %v", created, moved)
			}
			if f.runOf(id(created)) != nil {
				t.Fatal("a skipped run records nothing")
			}
			if rule := f.ruleOf(f.owner, f.todo); rule["paused"] != true || rule["paused_reason"] != c.reason {
				t.Fatalf("the rule says it is paused: %v", rule)
			}

			// An editor saves it again and it runs as them.
			f.putRuleAsOwner(f.todo, f.markerAction("✅"))
			if got := f.createIn(f.owner, f.todo, "Runs again"); got["marker"] != "✅" {
				t.Fatalf("after taking it over: %v", got)
			}
		})
	}
}

// On a team board the automation is the team's: it keeps running when the person who saved it
// leaves the team. Its twin on a personal board is TestAutomationStopsWhenItsOwnerLosesTheRight.
func TestAutomationKeepsRunningWhenItsOwnerLeavesTheOwningTeam(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	owner := e.register("owner")
	member := e.register("member")
	team := id(owner.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	owner.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": member.id, "role": "member"})
	board := id(owner.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Team board", "owner_team_id": team}))
	todo := createList(owner, board, "To do")
	f := automationFixture{boardFixture: boardFixture{owner: owner, boardID: board, todo: todo, boardViewPath: "/api/boards/" + board}, e: e}
	f.putRule(member, http.StatusOK, todo, f.markerAction("✅"))
	if got := f.createIn(owner, todo, "Before"); got["marker"] != "✅" {
		t.Fatalf("the team member's rule runs: %v", got)
	}

	owner.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+team+"/members/"+member.id, nil)
	if got := f.createIn(owner, todo, "After"); got["marker"] != "✅" {
		t.Fatalf("the rule of somebody who left the team still runs: %v", got)
	}
	if rule := f.ruleOf(owner, todo); rule["paused"] != false {
		t.Fatalf("it is not paused: %v", rule)
	}
}

func TestAutomationOfADisabledBotDoesNotRun(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	botID, _ := newBot(t, f.e, f.owner, "Triage", "")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/members", obj{"user_id": botID, "role": "editor"})
	// The API refuses a rule from a bot, so a row of one is made by hand: the run must not trust the API alone.
	pool := f.owner.pool
	if _, err := pool.Exec(t.Context(), `INSERT INTO list_automations (list_id, position, created_by, updated_by) VALUES ($1, 0, $2, $2)`, f.todo, botID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO list_automation_actions (rule_id, position, kind, marker) SELECT id, 0, 'set_marker', '✅' FROM list_automations WHERE list_id = $1`, f.todo); err != nil {
		t.Fatal(err)
	}
	if got := f.createIn(f.owner, f.todo, "Bot rule"); got["marker"] != "✅" {
		t.Fatalf("the rule of an active bot runs (the control of this test): %v", got)
	}

	f.owner.expect(http.StatusOK, "PATCH", "/api/bots/"+botID, obj{"disabled": true})
	if got := f.createIn(f.owner, f.todo, "Disabled"); got["marker"] != nil {
		t.Fatalf("the rule of a disabled bot: %v", got)
	}
	f.owner.expect(http.StatusOK, "PATCH", "/api/bots/"+botID, obj{"disabled": false})
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/bots/"+botID, nil)
	if got := f.createIn(f.owner, f.todo, "Retired"); got["marker"] != nil {
		t.Fatalf("the rule of a retired bot: %v", got)
	}
}

func TestAutomationSendsNoNoticeToSomebodyWhoCannotRead(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	watcher := f.e.register("watcher")
	// The card moves into a list that somebody watches who can read nothing any more: watches
	// outlive a deactivation, the notice must not.
	f.addBoardMember(watcher, "editor")
	watcher.expectStatus(http.StatusNoContent, "PUT", "/api/lists/"+f.done+"/watch", nil)
	f.owner.expect(http.StatusOK, "PATCH", "/api/admin/users/"+watcher.id, obj{"deactivated": true})
	control := f.e.register("control")
	f.addBoardMember(control, "editor")
	control.expectStatus(http.StatusNoContent, "PUT", "/api/lists/"+f.done+"/watch", nil)
	f.putRuleAsOwner(f.todo, obj{"kind": "move", "list_id": f.done})
	before := len(f.e.notificationKindsInDB(watcher.id))
	controlBefore := len(f.e.notificationKindsInDB(control.id))

	f.createIn(f.owner, f.todo, "Secret")
	if got := len(f.e.notificationKindsInDB(control.id)); got != controlBefore+1 {
		t.Fatalf("a watcher of the list is told of the automation's move (the control of this test): %d, was %d", got, controlBefore)
	}
	if got := len(f.e.notificationKindsInDB(watcher.id)); got != before {
		t.Fatalf("somebody who cannot read the board is notified: %d, was %d", got, before)
	}
}
