package api_test

import (
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/gentoomaniac/lanes/pkg/api"
)

// holdBoardLock locks the board like a request that is about to change it and returns the
// transaction that holds the lock. A request for the board waits for it, and whatever the test
// changes through the transaction is there when the request goes on.
func holdBoardLock(t *testing.T, f automationFixture) pgx.Tx {
	t.Helper()
	tx, err := f.owner.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tx.Rollback(t.Context()) }) //nolint:errcheck // no-op after commit
	if _, err := tx.Exec(t.Context(), `SELECT 1 FROM boards WHERE id = $1 FOR UPDATE`, f.boardID); err != nil {
		t.Fatal(err)
	}
	return tx
}

func TestAutomationCopiesCountAgainstTheHourlyCopyAllowance(t *testing.T) {
	t.Parallel()
	lim := api.DefaultLimits()
	lim.CardCopiesPerUserPerHour = 4
	f := newAutomationFixture(t, withLimits(lim))
	archived := f.addCard(f.done, "Archived")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+archived, obj{"archived": true})
	template := f.addCard(f.done, "Template")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+template, obj{"is_template": true})
	resting := f.addCard(f.todo, "Resting")
	f.putRuleAsOwner(f.todo, obj{"kind": "copy", "list_id": f.done}, obj{"kind": "copy", "list_id": f.third}, f.markerAction("✅"))
	// The copies are the cards of the arrivals that are not in the list they arrived in.
	copies := func() int {
		n := 0
		for _, card := range objsOf(t, f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil), "cards") {
			if card["list_id"] != f.todo && slices.Contains([]string{"First", "Second", "Third"}, card["title"].(string)) {
				n++
			}
		}
		return n
	}

	// What is no arrival of a card that counts costs nothing.
	f.moveCardTo(f.editor, archived, f.todo)
	f.moveCardTo(f.editor, template, f.todo)
	f.editor.expect(http.StatusOK, "POST", "/api/cards/"+resting+"/move", obj{"list_id": f.todo, "index": 0})
	if got := copies(); got != 0 {
		t.Fatalf("no copies for those: %d", got)
	}

	// The first two arrivals use the allowance of four, the third is refused its copies only.
	f.createIn(f.editor, f.todo, "First")
	f.createIn(f.editor, f.todo, "Second")
	third := f.createIn(f.editor, f.todo, "Third")
	if got := copies(); got != 4 {
		t.Fatalf("four copies of two cards: %d", got)
	}
	if got := f.stepsOf(id(third)); !slices.Equal(got, []string{"copy: too many cards created from copies", "copy: too many cards created from copies", "set_marker"}) {
		t.Fatalf("the third arrival: %v", got)
	}
	if third["marker"] != "✅" {
		t.Fatalf("the rest of the rule runs: %v", third)
	}
}

func TestAutomationTakesTheCopyAllowanceOnceWhenItsPlanIsStale(t *testing.T) {
	t.Parallel()
	lim := api.DefaultLimits()
	lim.CardCopiesPerUserPerHour = 4
	f := newAutomationFixture(t, withLimits(lim))
	f.putRuleAsOwner(f.todo, obj{"kind": "copy", "list_id": f.done}, obj{"kind": "copy", "list_id": f.third})

	// The request is planned for the owner of the rule, then waits for the board lock; the rule
	// passes to the editor meanwhile, so the plan is stale and the transaction is planned again.
	lock := holdBoardLock(t, f)
	statuses := make(chan int)
	go func() { statuses <- f.editor.do("POST", "/api/lists/"+f.todo+"/cards", obj{"title": "Raced"}, nil) }()
	waitForLockWaits(t, f.e, 1)
	if _, err := lock.Exec(t.Context(), `UPDATE list_automations SET updated_by = $1 WHERE list_id = $2`, f.editor.id, f.todo); err != nil {
		t.Fatal(err)
	}
	if err := lock.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if status := <-statuses; status != http.StatusCreated {
		t.Fatalf("the card is created after planning again: %d", status)
	}
	raced := f.cardsIn(f.todo)[0]
	if got := f.runOf(idOfTitle(t, f, raced)); got == nil {
		t.Fatal("the rule ran for the new plan")
	}

	// Two copies were paid for once: a second arrival has the other two.
	f.createIn(f.editor, f.todo, "Second")
	if got := len(f.cardsIn(f.done)) + len(f.cardsIn(f.third)); got != 4 {
		t.Fatalf("four copies in all: %d", got)
	}
	third := f.createIn(f.editor, f.todo, "Third")
	if got := f.stepsOf(id(third)); !slices.Equal(got, []string{"copy: too many cards created from copies", "copy: too many cards created from copies"}) {
		t.Fatalf("a stale plan did not take the allowance twice: %v", got)
	}
}

// idOfTitle finds the card with the title on the board.
func idOfTitle(t *testing.T, f automationFixture, title string) string {
	t.Helper()
	for _, card := range objsOf(t, f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil), "cards") {
		if card["title"] == title {
			return id(card)
		}
	}
	t.Fatalf("no card %q", title)
	return ""
}

func TestAutomationMakesNoMoreCopiesThanWerePaidFor(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.putRuleAsOwner(f.todo, obj{"kind": "copy", "list_id": f.done})

	// The rule gets two more copies between the allowance and the lock.
	lock := holdBoardLock(t, f)
	statuses := make(chan int)
	go func() { statuses <- f.editor.do("POST", "/api/lists/"+f.todo+"/cards", obj{"title": "Raced"}, nil) }()
	waitForLockWaits(t, f.e, 1)
	_, err := lock.Exec(t.Context(),
		`INSERT INTO list_automation_actions (rule_id, position, kind, target_list_id, placement)
		 SELECT a.id, v.position, 'copy', $2, 'bottom' FROM list_automations a, (VALUES (1), (2)) AS v(position) WHERE a.list_id = $1`, f.todo, f.done)
	if err != nil {
		t.Fatal(err)
	}
	if err := lock.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if status := <-statuses; status != http.StatusCreated {
		t.Fatalf("status %d", status)
	}
	if got := f.cardsIn(f.done); !slices.Equal(got, []string{"Raced"}) {
		t.Fatalf("one copy was paid for: %v", got)
	}
	steps := f.stepsOf(idOfTitle(t, f, f.cardsIn(f.todo)[0]))
	if !slices.Equal(steps, []string{"copy", "copy: too many cards created from copies", "copy: too many cards created from copies"}) {
		t.Fatalf("steps: %v", steps)
	}
}

func TestAutomationRunsAgainstChangesOfTheRuleAndItsOwner(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.putRule(f.editor, http.StatusOK, f.todo, f.markerAction("✅"), obj{"kind": "add_member", "user_id": f.editor.id})
	rulePath := f.firstRulePath(f.todo)

	const arrivals = 6
	var wg sync.WaitGroup
	statuses := make(chan int, arrivals+8)
	for i := range arrivals {
		wg.Go(func() {
			title := []string{"a", "b", "c", "d", "e", "f"}[i]
			statuses <- f.owner.do("POST", "/api/lists/"+f.todo+"/cards", obj{"title": title}, nil)
		})
	}
	wg.Go(func() {
		for i := range 4 {
			// The rule changes hands and the person it runs as is deactivated and back.
			body := obj{"actions": []obj{f.markerAction("🔥"), {"kind": "add_member", "user_id": f.editor.id}}}
			statuses <- 1000 + f.owner.do("PUT", rulePath, body, nil)
			statuses <- 2000 + f.owner.do("PATCH", "/api/admin/users/"+f.editor.id, obj{"deactivated": i%2 == 0}, nil)
		}
	})
	wg.Wait()
	close(statuses)

	for status := range statuses {
		switch status {
		case http.StatusCreated, http.StatusConflict, 1000 + http.StatusOK, 2000 + http.StatusOK:
		default:
			t.Fatalf("unexpected status %d", status)
		}
	}
}
