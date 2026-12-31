package api_test

import (
	"net/http"
	"slices"
	"testing"
)

// Saving and removing the automation of a team board is recorded for the admins (audit log) and for
// the team (an entry of the board's activity that notifies nobody). A personal board's is its
// owner's affair and records neither.
func TestChangesToATeamBoardsAutomationAreAuditedAndShownToTheTeam(t *testing.T) {
	t.Parallel()
	f := newTeamAutomationFixture(t)
	f.owner.expectStatus(http.StatusNoContent, "PUT", "/api/boards/"+f.boardID+"/watch", nil)
	watched := len(f.e.notificationKindsInDB(f.owner.id))

	rule := f.putRule(f.member, http.StatusOK, f.todo, f.markerAction("✅"), obj{"kind": "move", "list_id": f.done})
	f.putCleanup(f.member, http.StatusOK, f.todo, 14)
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/automations/"+id(rule), nil)
	f.owner.expectStatus(http.StatusNoContent, "DELETE", listCleanupPath(f.todo), nil)

	saved := f.e.auditRows("board.automation_saved")
	if len(saved) != 2 {
		t.Fatalf("%d saved rows, want 2: %v", len(saved), saved)
	}
	ruleRow, cleanupRow := saved[0], saved[1]
	if ruleRow.TargetType != "board" || ruleRow.TargetID != f.boardID || *ruleRow.ActorID != f.member.id ||
		ruleRow.Details["list_id"] != f.todo || ruleRow.Details["rule_id"] != id(rule) ||
		ruleRow.Details["created_by"] != f.member.id || ruleRow.Details["updated_by"] != f.member.id {
		t.Fatalf("the rule row: %+v", ruleRow)
	}
	if kinds, _ := ruleRow.Details["action_kinds"].([]any); !slices.Equal(kinds, []any{"set_marker", "move"}) {
		t.Fatalf("the kinds of the actions and nothing of a card: %v", ruleRow.Details)
	}
	if cleanupRow.Details["cleanup"] != true || cleanupRow.Details["days"] != float64(14) || cleanupRow.Details["rule_id"] != nil {
		t.Fatalf("the clean-up row: %+v", cleanupRow)
	}
	removed := f.e.auditRows("board.automation_removed")
	if len(removed) != 2 || removed[0].Details["rule_id"] != id(rule) || removed[1].Details["cleanup"] != true || *removed[0].ActorID != f.owner.id {
		t.Fatalf("the removal rows, by the person who removed: %+v", removed)
	}

	items := objsOf(t, f.owner.expect(http.StatusOK, "GET", f.boardViewPath+"/activity", nil), "items")
	var changes []obj
	for _, item := range items {
		if item["kind"] == "automation_changed" {
			changes = append(changes, item)
		}
	}
	if len(changes) != 4 {
		t.Fatalf("%d board entries, want 4: %v", len(changes), items)
	}
	newest, oldest := changes[0], changes[3]
	if newest["user_id"] != f.owner.id || objOf(t, newest, "data")["removed"] != true || objOf(t, newest, "data")["cleanup"] != true || objOf(t, newest, "data")["list_id"] != f.todo {
		t.Fatalf("the newest entry is the removal of the clean-up: %v", newest)
	}
	if oldest["user_id"] != f.member.id || objOf(t, oldest, "data")["removed"] != false || objOf(t, oldest, "data")["rule_id"] != id(rule) {
		t.Fatalf("the oldest entry is the member's save: %v", oldest)
	}
	if got := len(f.e.notificationKindsInDB(f.owner.id)); got != watched {
		t.Fatalf("a watcher of the board was told of a change of the automation: %d, was %d", got, watched)
	}
}

// The editors of a personal board see that its rules changed, because the rules run on cards they
// share; the instance's audit log is for the teams' automation.
func TestChangesToAPersonalBoardsAutomationAreInTheBoardLogButNotInTheAudit(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	rule := f.putRule(f.editor, http.StatusOK, f.todo, f.markerAction("✅"))
	f.putCleanup(f.editor, http.StatusOK, f.todo, 14)
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/automations/"+id(rule), nil)
	f.owner.expectStatus(http.StatusNoContent, "DELETE", listCleanupPath(f.todo), nil)

	if rows := append(f.e.auditRows("board.automation_saved"), f.e.auditRows("board.automation_removed")...); len(rows) != 0 {
		t.Fatalf("audit rows: %+v", rows)
	}
	if n := f.e.activityCount(f.boardID, "automation_changed"); n != 4 {
		t.Fatalf("%d board entries, want 4", n)
	}
	if n := f.e.count(`SELECT count(*) FROM activity WHERE board_id = $1 AND kind = 'automation_changed' AND data->>'list_title' = 'To do'`, f.boardID); n != 4 {
		t.Errorf("%d entries name the list as it was titled, want 4", n)
	}
}
