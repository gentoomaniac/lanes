package api_test

import (
	"net/http"
	"sync"
	"testing"
	"time"
)

// holdUserLock holds the user's row FOR UPDATE, as the change of an admin that deactivates the
// account does while it runs, until the returned function is called.
func holdUserLock(t *testing.T, f automationFixture, userID string) (release func()) {
	t.Helper()
	tx, err := f.owner.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tx.Rollback(t.Context()) }) //nolint:errcheck // no-op after commit
	if _, err := tx.Exec(t.Context(), `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, userID); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := tx.Commit(t.Context()); err != nil {
			t.Error(err)
		}
	}
}

// A team's rule locks no author: an arrival is not held up by a change of the account of the person
// who saved the rule. On a personal board it is, which is the lock that keeps a deactivation from
// racing a run.
func TestTeamAutomationIsNotHeldUpByTheChangeOfItsAuthor(t *testing.T) {
	t.Parallel()
	team := newTeamAutomationFixture(t)
	team.putRule(team.member, http.StatusOK, team.todo, team.markerAction("✅"))
	personal := newAutomationFixture(t)
	personal.putRule(personal.editor, http.StatusOK, personal.todo, personal.markerAction("✅"))

	release := holdUserLock(t, team.automationFixture, team.member.id)
	done := make(chan obj, 1)
	go func() { done <- team.createIn(team.owner, team.todo, "Not held up") }()
	select {
	case created := <-done:
		if created["marker"] != "✅" {
			t.Fatalf("the rule ran: %v", created)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the arrival on a team board waits for the account of the rule's author")
	}
	release()

	release = holdUserLock(t, personal, personal.editor.id)
	statuses := make(chan int, 1)
	go func() {
		statuses <- personal.owner.do("POST", "/api/lists/"+personal.todo+"/cards", obj{"title": "Held up"}, nil)
	}()
	waitForLockWaits(t, personal.e, 1)
	select {
	case <-statuses:
		t.Fatal("the arrival on a personal board did not wait for the account of the rule's setter")
	default:
	}
	release()
	if status := <-statuses; status != http.StatusCreated {
		t.Fatalf("the arrival goes on after the change: %d", status)
	}
}

// A run and the removal of a team member, and a run and the deletion of the team, at the same time:
// each ends cleanly and in one of the two possible orders, the run never half-way. Run with -race.
func TestTeamAutomationRunRacingDeleteTeamMemberAndDeleteTeam(t *testing.T) {
	t.Parallel()
	f := newTeamAutomationFixture(t)
	leaver := f.addTeamMember("leaver")
	f.putRule(f.member, http.StatusOK, f.todo, obj{"kind": "add_member", "user_id": leaver.id}, f.markerAction("✅"))

	var wg sync.WaitGroup
	wg.Add(2)
	var created obj
	go func() {
		defer wg.Done()
		created = f.createIn(f.owner, f.todo, "Raced with a removal")
	}()
	go func() {
		defer wg.Done()
		f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+f.team+"/members/"+leaver.id, nil)
	}()
	wg.Wait()
	// Whichever came first, the card has the marker, and the person is on it only if the run saw them on the board.
	if created["marker"] != "✅" {
		t.Fatalf("the rest of the rule ran: %v", created)
	}
	steps := f.stepsOf(id(created))
	if steps[0] != "add_member" && steps[0] != "add_member: not a member of this board" {
		t.Fatalf("the member step: %v", steps)
	}

	wg.Add(2)
	var status int
	go func() {
		defer wg.Done()
		status = f.owner.do("POST", "/api/lists/"+f.todo+"/cards", obj{"title": "Raced with the deletion"}, nil)
	}()
	go func() {
		defer wg.Done()
		f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+f.team, nil)
	}()
	wg.Wait()
	if status != http.StatusCreated && status != http.StatusNotFound {
		t.Fatalf("a card on a board whose team is deleted meanwhile: %d", status)
	}
}
