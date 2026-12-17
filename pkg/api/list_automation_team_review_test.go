package api_test

import (
	"net/http"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/api"
)

// reviewFlags counts the rules and clean-ups of the board that are flagged for review.
func (f automationFixture) reviewFlags() (rules, cleanups int) {
	f.e.t.Helper()
	rules = f.e.count(`SELECT count(*) FROM list_automations a JOIN lists l ON l.id = a.list_id WHERE l.board_id = $1 AND a.needs_review`, f.boardID)
	cleanups = f.e.count(`SELECT count(*) FROM list_cleanups k JOIN lists l ON l.id = k.list_id WHERE l.board_id = $1 AND k.needs_review`, f.boardID)
	return rules, cleanups
}

// A rule or clean-up that is flagged does not run and says why; a save by an editor starts it. The
// order route saves nobody's rule and leaves the flag alone.
func TestAFlaggedTeamRuleAndCleanupWaitForTheNextSave(t *testing.T) {
	t.Parallel()
	f := newTeamAutomationFixture(t)
	f.addRule(f.member, f.todo, f.markerAction("✅"))
	f.putCleanup(f.member, http.StatusOK, f.todo, cleanupDays)
	f.e.exec(`UPDATE list_automations SET needs_review = true`)
	f.e.exec(`UPDATE list_cleanups SET needs_review = true`)
	old := f.addCard(f.todo, "Old")
	f.e.ageByDays(cleanupDays+1, old)

	rule := f.ruleOf(f.owner, f.todo)
	if rule["paused"] != true || rule["paused_reason"] != "needs_review" {
		t.Fatalf("the rule says why it is paused: %v", rule)
	}
	if cleanup := f.cleanupOf(f.owner, f.todo); cleanup["paused"] != true || cleanup["paused_reason"] != "needs_review" {
		t.Fatalf("the clean-up says why it is paused: %v", cleanup)
	}
	if flags := f.listInView(f.owner, f.todo); flags["automation_paused"] != true || flags["cleanup_paused"] != true {
		t.Fatalf("the bolt of the list says paused: %v", flags)
	}
	if got := f.createIn(f.owner, f.todo, "New"); got["marker"] != nil {
		t.Fatalf("a flagged rule does not run: %v", got)
	}
	f.e.sweep()
	if f.e.isArchived(old) {
		t.Fatal("a flagged clean-up archives nothing")
	}

	f.owner.expect(http.StatusOK, "PUT", f.rulesPath(f.todo)+"/order", obj{"rule_ids": []string{id(rule)}})
	if rules, _ := f.reviewFlags(); rules != 1 {
		t.Fatal("putting the rules in order is nobody's review of them")
	}

	f.owner.expect(http.StatusOK, "PUT", "/api/automations/"+id(rule), obj{"actions": []obj{f.markerAction("✅")}})
	f.putCleanup(f.owner, http.StatusOK, f.todo, cleanupDays)
	if rules, cleanups := f.reviewFlags(); rules != 0 || cleanups != 0 {
		t.Fatalf("a save is the review: %d rules and %d clean-ups are still flagged", rules, cleanups)
	}
	if got := f.createIn(f.owner, f.todo, "After the review"); got["marker"] != "✅" {
		t.Fatalf("the rule runs again: %v", got)
	}
	f.e.sweep()
	if !f.e.isArchived(old) {
		t.Fatal("the clean-up runs again")
	}
}

// When a person's board goes to a team, what is paused at that moment is flagged and stays
// paused; the rest runs on as the team's. "Paused" is decided with the rights of the old model:
// somebody who left the board but is in the team the board goes to would be an editor in the new
// one. Going back to a person clears the flags: the new owner has the rules.
func TestAPersonsBoardGoingToATeamFlagsWhatWasPausedAndBackClearsIt(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	crew := id(f.owner.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	f.owner.expect(http.StatusCreated, "POST", "/api/teams/"+crew+"/members", obj{"user_id": f.editor.id, "role": "member"})
	f.addRule(f.editor, f.todo, f.markerAction("✅"))
	f.addRule(f.owner, f.done, f.markerAction("🔥"))
	f.putCleanup(f.editor, http.StatusOK, f.todo, cleanupDays)
	f.putCleanup(f.owner, http.StatusOK, f.done, cleanupDays)
	// The editor leaves the board (a member of the team it goes to, but no editor of this board),
	// which pauses their rule and clean-up.
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+f.boardID+"/members/"+f.editor.id, nil)
	if f.ruleOf(f.owner, f.todo)["paused_reason"] != "not_editor" {
		t.Fatal("the rule is paused before the transfer (the control of this test)")
	}

	f.owner.expect(http.StatusOK, "POST", "/api/boards/"+f.boardID+"/transfer", obj{"team_id": crew})

	if rule := f.ruleOf(f.owner, f.todo); rule["paused"] != true || rule["paused_reason"] != "needs_review" {
		t.Fatalf("the rule that was paused stays paused, although its author is now an editor: %v", rule)
	}
	if rule := f.ruleOf(f.owner, f.done); rule["paused"] != false {
		t.Fatalf("the rule that ran keeps running: %v", rule)
	}
	if cleanup := f.cleanupOf(f.owner, f.todo); cleanup["paused_reason"] != "needs_review" {
		t.Fatalf("the clean-up that was paused: %v", cleanup)
	}
	if cleanup := f.cleanupOf(f.owner, f.done); cleanup["paused"] != false {
		t.Fatalf("the clean-up that ran: %v", cleanup)
	}
	if got := f.createIn(f.owner, f.todo, "Stays paused"); got["marker"] != nil {
		t.Fatalf("the flagged rule does not run: %v", got)
	}
	if got := f.createIn(f.owner, f.done, "Runs"); got["marker"] != "🔥" {
		t.Fatalf("the other one runs as the team: %v", got)
	}
	details := f.e.onlyAuditRow("board.transferred").Details
	if details["rules_flagged"] != float64(1) || details["cleanups_flagged"] != float64(1) {
		t.Fatalf("the audit row counts the flagged rows: %v", details)
	}

	f.owner.expect(http.StatusOK, "POST", "/api/boards/"+f.boardID+"/transfer", obj{"user_id": f.owner.id})
	if rules, cleanups := f.reviewFlags(); rules != 0 || cleanups != 0 {
		t.Fatalf("the flags are gone when the board is a person's again: %d, %d", rules, cleanups)
	}
	if rule := f.ruleOf(f.owner, f.todo); rule["paused"] != false || objOf(t, rule, "updated_by")["id"] != f.owner.id {
		t.Fatalf("the rule is the owner's and runs: %v", rule)
	}
	if got := f.createIn(f.owner, f.todo, "Runs again"); got["marker"] != "✅" {
		t.Fatalf("the new owner's rule: %v", got)
	}
}

// A transfer between a person and a team that races an arrival: the arrival was planned for the
// other kind of board, the locks notice, and it is planned again; whichever kind the board is when
// it runs decides what happens.
func TestAnArrivalPlannedBeforeATransferPlansAgain(t *testing.T) {
	t.Parallel()
	for _, toTeam := range []bool{false, true} {
		name := "team board that became a person's"
		if toTeam {
			name = "person's board that became a team's"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var f automationFixture
			var crew string
			var author *client
			if toTeam {
				f = newAutomationFixture(t)
				crew = id(f.owner.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
				author = f.editor
			} else {
				team := newTeamAutomationFixture(t)
				f, author = team.automationFixture, team.member
			}
			f.addRule(author, f.todo, f.markerAction("✅"))
			// The arrival is planned and waits for the board lock; the board changes hands meanwhile by SQL.
			lock := holdBoardLock(t, f)
			statuses := make(chan int)
			go func() { statuses <- f.owner.do("POST", "/api/lists/"+f.todo+"/cards", obj{"title": "Raced"}, nil) }()
			waitForLockWaits(t, f.e, 1)
			if toTeam {
				if _, err := lock.Exec(t.Context(), `UPDATE boards SET owner_user_id = NULL, owner_team_id = $2 WHERE id = $1`, f.boardID, crew); err != nil {
					t.Fatal(err)
				}
			} else if _, err := lock.Exec(t.Context(), `UPDATE boards SET owner_team_id = NULL, owner_user_id = $2 WHERE id = $1`, f.boardID, f.owner.id); err != nil {
				t.Fatal(err)
			}
			if err := lock.Commit(t.Context()); err != nil {
				t.Fatal(err)
			}
			if status := <-statuses; status != http.StatusCreated {
				t.Fatalf("the card is created after planning again: %d", status)
			}
			ran := f.runOf(idOfTitle(t, f, "Raced"))
			// The author of the rule has no rights on the personal board and is not paused on the team board.
			if (ran != nil) != toTeam {
				t.Fatalf("the rule ran %v, want %v: the rights are those of the board as it was under the lock", ran != nil, toTeam)
			}
		})
	}
}

// A sweep that was planned for a team board (no setters to lock) and finds a personal board under the
// lock plans again with the setters, and archives nothing for one who has no rights there.
func TestACleanupSweepIsStillPlannedWhenTheBoardChangesHands(t *testing.T) {
	t.Parallel()
	f := newTeamAutomationFixture(t)
	f.putCleanup(f.member, http.StatusOK, f.todo, cleanupDays)
	f.e.overdueCards(f.boardID, f.todo, 3)
	lock := holdBoardLock(t, f.automationFixture)
	done := make(chan error, 1)
	go func() {
		_, err := api.CleanUpListBoard(t.Context(), f.e.pool, f.boardID)
		done <- err
	}()
	waitForLockWaits(t, f.e, 1)
	// The board becomes the owner's own while the sweep waits: the setter is now a person without rights.
	if _, err := lock.Exec(t.Context(), `UPDATE boards SET owner_team_id = NULL, owner_user_id = $2 WHERE id = $1`, f.boardID, f.owner.id); err != nil {
		t.Fatal(err)
	}
	if err := lock.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := f.e.openCards(f.boardID); got != 3 {
		t.Fatalf("a personal board whose setter is no editor archives nothing: %d open", got)
	}
}
