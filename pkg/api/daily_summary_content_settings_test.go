package api_test

import (
	"net/http"
	"strconv"
	"testing"
)

func boardsOf(settings obj) []string {
	boards := []string{}
	for _, id := range settings["daily_summary_boards"].([]any) {
		boards = append(boards, id.(string))
	}
	return boards
}

func TestSummaryContentSettingsStartAtTheDefaults(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	got := bob.expect(http.StatusOK, "GET", mailSettingsPath, nil)
	for _, key := range []string{
		"daily_summary_all_boards", "daily_summary_assigned_only", "daily_summary_overdue", "daily_summary_due",
		"daily_summary_soon", "daily_summary_changed", "daily_summary_notifications",
	} {
		if got[key] != true {
			t.Errorf("%s = %v, want true", key, got[key])
		}
	}
	if got["daily_summary_soon_days"] != float64(7) || len(boardsOf(got)) != 0 {
		t.Errorf("soon days and boards: %v", got)
	}
}

func TestSummaryContentIsValidated(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	for _, days := range []int{0, 15, -1} {
		bob.expectStatus(http.StatusBadRequest, "PATCH", mailSettingsPath, obj{"daily_summary_soon_days": days})
	}
	for _, days := range []int{1, 14} {
		bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"daily_summary_soon_days": days})
	}

	// The last section stays on, and a refused patch changes nothing of it.
	bob.expect(http.StatusOK, "PATCH", mailSettingsPath,
		obj{"daily_summary_overdue": false, "daily_summary_due": false, "daily_summary_soon": false, "daily_summary_changed": false})
	bob.expectStatus(http.StatusBadRequest, "PATCH", mailSettingsPath, obj{"daily_summary_notifications": false})
	bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"daily_summary_notifications": false, "daily_summary_overdue": true})
	bob.expectStatus(http.StatusBadRequest, "PATCH", mailSettingsPath, obj{"daily_summary_overdue": false})
	got := bob.expect(http.StatusOK, "GET", mailSettingsPath, nil)
	if got["daily_summary_overdue"] != true || got["daily_summary_notifications"] != false {
		t.Fatalf("sections: %v", got)
	}
}

func TestSummaryBoardsAreTheMemberBoardsOfTheUser(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	f := newBoardFixture(m.env)
	bob := m.register("bob")
	f.addBoardMember(bob, "viewer")
	own := createBoard(bob, obj{"title": "Mine"})
	elsewhere := createBoard(f.owner, obj{"title": "Private"})

	bob.expectStatus(http.StatusBadRequest, "PATCH", mailSettingsPath, obj{"daily_summary_boards": []string{elsewhere}})
	bob.expectStatus(http.StatusBadRequest, "PATCH", mailSettingsPath, obj{"daily_summary_boards": []string{"not-an-id"}})
	bob.expectStatus(http.StatusBadRequest, "PATCH", mailSettingsPath,
		obj{"daily_summary_boards": []string{own, "00000000-0000-4000-8000-000000000000"}})
	if got := boardsOf(bob.expect(http.StatusOK, "GET", mailSettingsPath, nil)); len(got) != 0 {
		t.Fatalf("a refused patch stored boards: %v", got)
	}

	// Duplicates are ignored, and the stored set is replaced, not added to.
	got := bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"daily_summary_boards": []string{own, own, f.boardID}})
	if boards := boardsOf(got); len(boards) != 2 {
		t.Fatalf("boards: %v", boards)
	}
	got = bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"daily_summary_boards": []string{own}})
	if boards := boardsOf(got); len(boards) != 1 || boards[0] != own {
		t.Fatalf("replaced boards: %v", boards)
	}
	// A patch without the field leaves them alone; an empty list is allowed.
	bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"daily_summary_all_boards": false})
	if got := boardsOf(bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"daily_summary_hour": 8})); len(got) != 1 {
		t.Fatalf("boards after another field: %v", got)
	}
	if got := boardsOf(bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"daily_summary_boards": []string{}})); len(got) != 0 {
		t.Fatalf("empty list: %v", got)
	}
}

func TestSummaryBoardsAreCappedAtOneHundred(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	boards := make([]string, 0, 101)
	for i := range 101 {
		boards = append(boards, createBoard(bob, obj{"title": "Board " + strconv.Itoa(i)}))
	}
	bob.expectStatus(http.StatusBadRequest, "PATCH", mailSettingsPath, obj{"daily_summary_boards": boards})
	if got := bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"daily_summary_boards": boards[:100]}); len(boardsOf(got)) != 100 {
		t.Fatalf("100 boards: %d", len(boardsOf(got)))
	}
}

func TestSummaryBoardsOfLostAccessAreHiddenAndKept(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	f := newBoardFixture(m.env)
	bob := m.register("bob")
	f.addBoardMember(bob, "editor")
	bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"daily_summary_boards": []string{f.boardID}})

	m.exec(`DELETE FROM board_members WHERE board_id = $1 AND user_id = $2`, f.boardID, bob.id)
	if got := boardsOf(bob.expect(http.StatusOK, "GET", mailSettingsPath, nil)); len(got) != 0 {
		t.Fatalf("a board the user lost is listed: %v", got)
	}
	if n := m.count(`SELECT count(*) FROM daily_summary_boards WHERE user_id = $1`, bob.id); n != 1 {
		t.Errorf("the choice was pruned: %d rows", n)
	}
	f.addBoardMember(bob, "viewer")
	if got := boardsOf(bob.expect(http.StatusOK, "GET", mailSettingsPath, nil)); len(got) != 1 {
		t.Fatalf("the choice did not come back with the access: %v", got)
	}

	// A deleted board is gone with its row.
	m.exec(`DELETE FROM boards WHERE id = $1`, f.boardID)
	if n := m.count(`SELECT count(*) FROM daily_summary_boards WHERE user_id = $1`, bob.id); n != 0 {
		t.Errorf("a deleted board left %d rows", n)
	}
}
