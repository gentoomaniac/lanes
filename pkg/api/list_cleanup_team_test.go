package api_test

import (
	"net/http"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/api"
)

// A clean-up of a team board is the team's: it archives whatever happened to the person who saved
// it, and the board has no setters to lock (the sweep must not read that as "no clean-ups").
func TestTeamCleanupArchivesWhateverHappensToItsSetter(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		lose func(f teamAutomationFixture)
	}{
		{"nothing (the control of this test)", func(f teamAutomationFixture) {}},
		{"the setter left the team", func(f teamAutomationFixture) {
			f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+f.team+"/members/"+f.member.id, nil)
		}},
		{"the setter was deactivated", func(f teamAutomationFixture) {
			f.owner.expect(http.StatusOK, "PATCH", "/api/admin/users/"+f.member.id, obj{"deactivated": true})
		}},
		{"the setter is a viewer", func(f teamAutomationFixture) {
			f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+f.team+"/members/"+f.member.id, nil)
			f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/members", obj{"user_id": f.member.id, "role": "viewer"})
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newTeamAutomationFixture(t)
			f.putCleanup(f.member, http.StatusOK, f.todo, cleanupDays)
			f.owner.expectStatus(http.StatusNoContent, "PUT", "/api/boards/"+f.boardID+"/watch", nil)
			f.e.overdueCards(f.boardID, f.todo, 3)
			c.lose(f)
			watched := len(f.e.notificationKindsInDB(f.owner.id))

			boards, _, err := api.ListCleanupRound(t.Context(), f.e.pool, nil)
			if err != nil || len(boards) != 1 || boards[0] != f.boardID {
				t.Fatalf("the hint keeps a team board whose setter lost their rights: %v, %v", boards, err)
			}
			f.e.sweep()
			if got := f.e.openCards(f.boardID); got != 0 {
				t.Fatalf("%d cards are left", got)
			}
			archived := f.e.count(`SELECT count(*) FROM activity WHERE kind = 'card_archived' AND user_id IS NULL AND data->>'automation_list_id' = $1
				AND data->'set_up_by'->>'id' = $2 AND data->'changed_by'->>'id' = $2 AND data->'set_up_by'->>'name' = 'member'`, f.todo, f.member.id)
			if archived != 3 {
				t.Fatalf("%d archive entries of the team with the list and both authors, want 3", archived)
			}
			summaries := f.e.count(`SELECT count(*) FROM activity WHERE kind = 'automation_ran' AND card_id IS NULL AND user_id IS NULL AND data->>'automation_list_id' = $1
				AND (data->>'archived')::int = 3 AND data ? 'set_up_by'`, f.todo)
			if summaries != 1 {
				t.Fatalf("%d summaries, want 1", summaries)
			}
			if got := len(f.e.notificationKindsInDB(f.owner.id)); got != watched {
				t.Fatalf("a watcher of the board was told of the sweep: %d, was %d", got, watched)
			}

			lane := objsOf(t, f.owner.expect(http.StatusOK, "GET", f.boardViewPath+"/archived?kind=cards", nil), "cards")
			if len(lane) != 3 || lane[0]["archived_by"] != nil || lane[0]["archived_by_cleanup_list_id"] != f.todo || lane[0]["archived_at"] == nil {
				t.Fatalf("the archive lane names the list's clean-up, not a person: %v", lane)
			}
		})
	}
}

// The control of the test above: on a personal board a clean-up whose setter lost their rights is
// paused, archives nothing, and the hint does not name the board.
func TestPersonalCleanupWithALostSetterIsStillPaused(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.putCleanup(f.editor, http.StatusOK, f.todo, cleanupDays)
	f.e.overdueCards(f.boardID, f.todo, 2)
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+f.boardID+"/members/"+f.editor.id, nil)

	boards, _, err := api.ListCleanupRound(t.Context(), f.e.pool, nil)
	if err != nil || len(boards) != 0 {
		t.Fatalf("the hint leaves the board out: %v, %v", boards, err)
	}
	f.e.sweep()
	if got := f.e.openCards(f.boardID); got != 2 {
		t.Fatalf("nothing is archived: %d open", got)
	}
	if cleanup := f.cleanupOf(f.owner, f.todo); cleanup["paused"] != true || cleanup["paused_reason"] != "not_editor" {
		t.Fatalf("paused as before: %v", cleanup)
	}
	archived := f.e.activityCount(f.boardID, "card_archived")
	if archived != 0 {
		t.Fatalf("%d entries", archived)
	}
}

// The rule and clean-up routes know no list of an inbox, which is never a team board.
func TestAnInboxListHasNoAutomationToSaveOrRead(t *testing.T) {
	t.Parallel()
	f := newInboxFixture(t)
	listPath := "/api/lists/" + f.listID
	f.owner.expect(http.StatusNotFound, "GET", listPath+"/automations", nil)
	f.owner.expect(http.StatusNotFound, "POST", listPath+"/automations", obj{"actions": []obj{{"kind": "set_marker", "marker": "✅"}}})
	f.owner.expect(http.StatusNotFound, "GET", listCleanupPath(f.listID), nil)
	f.owner.expect(http.StatusNotFound, "PUT", listCleanupPath(f.listID), obj{"days": 7})
}
