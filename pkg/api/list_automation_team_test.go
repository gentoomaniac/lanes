package api_test

import (
	"net/http"
	"testing"
)

// teamAutomationFixture is a board that a team owns, with a team member who is not its owner.
type teamAutomationFixture struct {
	automationFixture
	team   string
	member *client
}

// newTeamAutomationFixture makes a team of the owner and a member, and a board of the team with
// the two lists "To do" and "Done". f.editor is the member: a team member edits the team's boards.
func newTeamAutomationFixture(t *testing.T, options ...envOption) teamAutomationFixture {
	e := newEnv(t, options...)
	owner := e.register("owner")
	member := e.register("member")
	team := id(owner.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	owner.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": member.id, "role": "member"})
	boardID := id(owner.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Team board", "owner_team_id": team}))
	board := boardFixture{
		owner: owner, boardID: boardID, boardViewPath: "/api/boards/" + boardID,
		todo: createList(owner, boardID, "To do"), done: createList(owner, boardID, "Done"),
	}
	f := automationFixture{boardFixture: board, e: e, editor: member}
	f.third = createList(owner, boardID, "Later")
	f.label = id(objsOf(t, owner.expect(http.StatusOK, "GET", board.boardViewPath, nil), "labels")[0])
	return teamAutomationFixture{automationFixture: f, team: team, member: member}
}

// A board that goes from a team to a person hands its rules and clean-ups to the new owner, who
// has all the rights they need; created_by stays, and the audit row says how many changed hands.
func TestTeamBoardTransferredToAPersonHandsItsAutomationToThem(t *testing.T) {
	t.Parallel()
	for _, byAdmin := range []bool{false, true} {
		name := "by the owner"
		if byAdmin {
			name = "by an admin"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newTeamAutomationFixture(t)
			carol := f.e.register("carol")
			f.putRule(f.member, http.StatusOK, f.todo, f.markerAction("✅"))
			f.putRule(f.member, http.StatusOK, f.done, f.markerAction("🔥"))
			f.putCleanup(f.member, http.StatusOK, f.todo, 30)

			if byAdmin {
				f.owner.expect(http.StatusOK, "PATCH", "/api/admin/boards/"+f.boardID, obj{"owner_user_id": carol.id})
			} else {
				f.owner.expect(http.StatusOK, "POST", "/api/boards/"+f.boardID+"/transfer", obj{"user_id": carol.id})
			}

			for _, rule := range append(f.rulesOf(f.owner, f.todo), f.rulesOf(f.owner, f.done)...) {
				if objOf(t, rule, "updated_by")["id"] != carol.id || objOf(t, rule, "created_by")["id"] != f.member.id {
					t.Errorf("a rule of the new owner, first saved by the member: %v", rule)
				}
			}
			cleanup := f.cleanupOf(f.owner, f.todo)
			if objOf(t, cleanup, "updated_by")["id"] != carol.id || objOf(t, cleanup, "created_by")["id"] != f.member.id {
				t.Errorf("a clean-up of the new owner, first saved by the member: %v", cleanup)
			}
			details := f.e.onlyAuditRow("board.transferred").Details
			if details["rules_reassigned"] != float64(2) || details["cleanups_reassigned"] != float64(1) {
				t.Errorf("the audit row counts what changed hands: %v", details)
			}
		})
	}
}

// Only the team-to-person direction writes: handing a personal board to a team keeps the authors,
// and so does a transfer to somebody who already is the last saver of everything.
func TestTransfersThatKeepTheAuthorsWriteNothing(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	crew := id(f.owner.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	f.putRule(f.editor, http.StatusOK, f.todo, f.markerAction("✅"))
	f.putCleanup(f.editor, http.StatusOK, f.todo, 30)

	f.owner.expect(http.StatusOK, "POST", "/api/boards/"+f.boardID+"/transfer", obj{"team_id": crew})
	if rule := f.ruleOf(f.owner, f.todo); objOf(t, rule, "updated_by")["id"] != f.editor.id {
		t.Errorf("a rule keeps its last saver when the board goes to a team: %v", rule)
	}
	if cleanup := f.cleanupOf(f.owner, f.todo); objOf(t, cleanup, "updated_by")["id"] != f.editor.id {
		t.Errorf("a clean-up keeps its last saver when the board goes to a team: %v", cleanup)
	}
	details := f.e.onlyAuditRow("board.transferred").Details
	if _, hasCount := details["rules_reassigned"]; hasCount {
		t.Errorf("nothing was reassigned: %v", details)
	}
}
