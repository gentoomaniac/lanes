package api_test

import (
	"net/http"
	"testing"
)

// The new board's owner decides what the copied rules are, not the template's: a team's template
// copied to a person's board gives the person's rules, a person's template copied to a team's board
// gives the team's. The creator is the author in both.
func TestCopiedRulesFollowTheOwnerOfTheNewBoard(t *testing.T) {
	t.Parallel()
	t.Run("a team's template to a personal board", func(t *testing.T) {
		t.Parallel()
		f := newTeamAutomationFixture(t)
		f.putRule(f.owner, http.StatusOK, f.todo, f.markerAction("✅"))
		f.putCleanup(f.owner, http.StatusOK, f.todo, cleanupDays)
		f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"is_template": true})

		copied := id(f.member.expect(http.StatusCreated, "POST", "/api/boards", obj{"template_id": f.boardID}))
		todo := listsOf(t, f.member, copied)["To do"]
		rule := f.rulesOf(f.member, todo)[0]
		if rule["paused"] != false || objOf(t, rule, "updated_by")["id"] != f.member.id || objOf(t, rule, "created_by")["id"] != f.member.id {
			t.Fatalf("a personal rule of the person who made the board: %v", rule)
		}
		if cleanup := f.cleanupOf(f.member, todo); objOf(t, cleanup, "updated_by")["id"] != f.member.id || cleanup["paused"] != false {
			t.Fatalf("a personal clean-up of the person who made the board: %v", cleanup)
		}
		if owner := f.e.count(`SELECT count(*) FROM boards WHERE id = $1 AND owner_user_id = $2`, copied, f.member.id); owner != 1 {
			t.Fatal("the copy is the member's own board")
		}
	})
	t.Run("a personal template to a team's board", func(t *testing.T) {
		t.Parallel()
		f := newTeamAutomationFixture(t)
		own := id(f.member.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Template"}))
		ownTodo := createList(f.member, own, "To do")
		f.member.expect(http.StatusCreated, "POST", "/api/lists/"+ownTodo+"/automations", obj{"actions": []obj{f.markerAction("🔥")}})
		f.member.expect(http.StatusOK, "PATCH", "/api/boards/"+own, obj{"is_template": true})

		copied := id(f.member.expect(http.StatusCreated, "POST", "/api/boards", obj{"template_id": own, "owner_team_id": f.team}))
		todo := listsOf(t, f.member, copied)["To do"]
		rule := f.rulesOf(f.member, todo)[0]
		if rule["paused"] != false || objOf(t, rule, "created_by")["id"] != f.member.id || objOf(t, rule, "updated_by")["id"] != f.member.id {
			t.Fatalf("a rule of the team, first saved by the person who made the board: %v", rule)
		}
		// It is the team's: it keeps running when the creator is gone.
		f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+f.team+"/members/"+f.member.id, nil)
		card := f.owner.expect(http.StatusCreated, "POST", "/api/lists/"+todo+"/cards", obj{"title": "Runs"})
		if card["marker"] != "🔥" {
			t.Fatalf("the copied rule of the team runs without its creator: %v", card)
		}
	})
}
