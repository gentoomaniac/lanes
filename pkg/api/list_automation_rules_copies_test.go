package api_test

import (
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/api"
)

// ruleCopyFixture is a list with two rules that make three copies together: two by the first, one
// by the second, and an allowance of copies that fits two arrivals.
func newRuleCopyFixture(t *testing.T, copiesPerHour int) (automationFixture, string) {
	lim := api.DefaultLimits()
	lim.CardCopiesPerUserPerHour = copiesPerHour
	f := newAutomationFixture(t, withLimits(lim))
	f.allowRules(2)
	f.addRule(f.owner, f.todo, obj{"kind": "copy", "list_id": f.done}, obj{"kind": "copy", "list_id": f.third})
	second := id(f.addRule(f.editor, f.todo, obj{"kind": "copy", "list_id": f.done}))
	return f, second
}

func TestTheCopyAllowanceIsChargedOnceForTheCopiesOfAllRules(t *testing.T) {
	t.Parallel()
	f, _ := newRuleCopyFixture(t, 4)

	first := f.createIn(f.editor, f.todo, "First")
	if got := len(f.cardsIn(f.done)) + len(f.cardsIn(f.third)); got != 3 {
		t.Fatalf("three copies by two rules: %d", got)
	}
	// One copy of the four is left: the three of the second arrival are refused together, in both rules.
	second := f.createIn(f.editor, f.todo, "Second")
	if got := len(f.cardsIn(f.done)) + len(f.cardsIn(f.third)); got != 3 {
		t.Fatalf("no copy of the second arrival: %d", got)
	}
	refused := "copy: too many cards created from copies"
	if got := f.stepsOf(id(second)); !slices.Equal(got, []string{refused}) {
		t.Fatalf("the newest run, the second rule's: %v", got)
	}
	for _, run := range f.runsOf(id(second)) {
		for _, step := range objsOf(t, objOf(t, run, "data"), "steps") {
			if step["skipped"] != "too many cards created from copies" {
				t.Fatalf("every copy of the second arrival is skipped: %v", step)
			}
		}
	}
	if got := f.stepsOf(id(first)); !slices.Equal(got, []string{"copy"}) {
		t.Fatalf("the first arrival: %v", got)
	}
}

func TestTheCopyAllowanceOfSeveralRulesIsTakenOnceWhenThePlanIsStale(t *testing.T) {
	t.Parallel()
	f, second := newRuleCopyFixture(t, 6)

	// The second rule passes to the owner while the request waits for the board lock: the plan
	// that locked its old setter is stale, and the transaction is planned again.
	lock := holdBoardLock(t, f)
	statuses := make(chan int)
	go func() { statuses <- f.editor.do("POST", "/api/lists/"+f.todo+"/cards", obj{"title": "Raced"}, nil) }()
	waitForLockWaits(t, f.e, 1)
	if _, err := lock.Exec(t.Context(), `UPDATE list_automations SET updated_by = $1 WHERE id = $2`, f.owner.id, second); err != nil {
		t.Fatal(err)
	}
	if err := lock.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if status := <-statuses; status != http.StatusCreated {
		t.Fatalf("the card is created after planning again: %d", status)
	}
	raced := idOfTitle(t, f, "Raced")
	if runs := f.runsOf(raced); len(runs) != 2 || runs[0]["user_id"] != f.owner.id {
		t.Fatalf("both rules ran, the second as its new setter: %v", runs)
	}

	// Three copies were paid for once: a second arrival has the other three, a third none.
	f.createIn(f.editor, f.todo, "Second")
	if got := len(f.cardsIn(f.done)) + len(f.cardsIn(f.third)); got != 6 {
		t.Fatalf("six copies in all: %d", got)
	}
	third := f.createIn(f.editor, f.todo, "Third")
	if got := len(f.cardsIn(f.done)) + len(f.cardsIn(f.third)); got != 6 {
		t.Fatalf("a stale plan did not take the allowance twice: %d copies, steps %v", got, f.stepsOf(id(third)))
	}
}

func TestAutomationRunsAgainstChangesOfSeveralRulesAndTheirOwners(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.allowRules(2)
	first := id(f.addRule(f.editor, f.todo, f.markerAction("✅"), obj{"kind": "add_member", "user_id": f.editor.id}))
	second := id(f.addRule(f.owner, f.todo, obj{"kind": "add_member", "user_id": f.editor.id}))

	const arrivals = 6
	var wg sync.WaitGroup
	statuses := make(chan int, arrivals+12)
	for i := range arrivals {
		wg.Go(func() {
			title := []string{"a", "b", "c", "d", "e", "f"}[i]
			statuses <- f.owner.do("POST", "/api/lists/"+f.todo+"/cards", obj{"title": title}, nil)
		})
	}
	wg.Go(func() {
		for i := range 4 {
			// The rules change hands and the person they run as is deactivated and back.
			body := obj{"actions": []obj{f.markerAction("🔥"), {"kind": "add_member", "user_id": f.editor.id}}}
			statuses <- 1000 + f.owner.do("PUT", "/api/automations/"+first, body, nil)
			statuses <- 1000 + f.editor.do("PUT", "/api/automations/"+second, body, nil)
			statuses <- 2000 + f.owner.do("PATCH", "/api/admin/users/"+f.editor.id, obj{"deactivated": i%2 == 0}, nil)
		}
	})
	wg.Wait()
	close(statuses)

	for status := range statuses {
		switch status {
		case http.StatusCreated, http.StatusConflict, 1000 + http.StatusOK, 1000 + http.StatusUnauthorized, 1000 + http.StatusForbidden, 2000 + http.StatusOK:
		default:
			t.Fatalf("unexpected status %d", status)
		}
	}
}
