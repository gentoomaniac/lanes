package api_test

import (
	"net/http"
	"sync"
	"testing"
)

// transferRaceFixture is a person's board with a rule and a clean-up of an active editor, and a
// team of the owner that the board can go to.
func transferRaceFixture(t *testing.T) (f automationFixture, crew string) {
	f = newAutomationFixture(t)
	crew = id(f.owner.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	f.addRule(f.editor, f.todo, f.markerAction("✅"))
	f.putCleanup(f.editor, http.StatusOK, f.todo, cleanupDays)
	return f, crew
}

// A deactivation that is under way when a person's board goes to a team: the transfer locks the
// authors of the automation, so it waits for it and then sees the deactivated account, and flags
// what is paused. Without the lock it could have read the account as active.
func TestATransferToATeamWaitsForTheDeactivationOfAnAuthor(t *testing.T) {
	t.Parallel()
	f, crew := transferRaceFixture(t)
	// The deactivation of an admin change: it holds the row FOR UPDATE and writes before it commits.
	deactivation, err := f.e.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { deactivation.Rollback(t.Context()) }) //nolint:errcheck // no-op after commit
	if _, err := deactivation.Exec(t.Context(), `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, f.editor.id); err != nil {
		t.Fatal(err)
	}
	done := make(chan int, 1)
	go func() {
		done <- f.owner.do("POST", "/api/boards/"+f.boardID+"/transfer", obj{"team_id": crew}, nil)
	}()
	waitForLockWaits(t, f.e, 1)
	if _, err := deactivation.Exec(t.Context(), `UPDATE users SET deactivated = true WHERE id = $1`, f.editor.id); err != nil {
		t.Fatal(err)
	}
	if err := deactivation.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if status := <-done; status != http.StatusOK {
		t.Fatalf("transfer: %d", status)
	}
	if rules, cleanups := f.reviewFlags(); rules != 1 || cleanups != 1 {
		t.Fatalf("the deactivation came first, so both are flagged: %d rules, %d clean-ups", rules, cleanups)
	}
}

// The same race without a forced order ends in one of the two serial outcomes, never a mixed one:
// the rule and the clean-up of the same author are flagged both or neither. Run with -race.
func TestDeactivationRacingATransferToATeamEndsInASerialOutcome(t *testing.T) {
	t.Parallel()
	f, crew := transferRaceFixture(t)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		f.owner.expect(http.StatusOK, "PATCH", "/api/admin/users/"+f.editor.id, obj{"deactivated": true})
	}()
	go func() {
		defer wg.Done()
		f.owner.expect(http.StatusOK, "POST", "/api/boards/"+f.boardID+"/transfer", obj{"team_id": crew})
	}()
	wg.Wait()
	if rules, cleanups := f.reviewFlags(); rules != cleanups {
		t.Fatalf("a mixed outcome: %d rules and %d clean-ups flagged", rules, cleanups)
	}
}
