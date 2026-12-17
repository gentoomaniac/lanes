package api_test

import (
	"net/http"
	"slices"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/budgets"
)

func TestAutomationAddsPeopleAndTellsThem(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.putRuleAsOwner(f.todo, obj{"kind": "add_member", "user_id": f.editor.id})

	card := id(f.createIn(f.owner, f.todo, "Review me"))
	members := listOf(t, f.card(card), "members")
	if len(members) != 1 || members[0].(obj)["user_id"] != f.editor.id {
		t.Fatalf("members: %v", members)
	}
	// The editor was told of the board before; the card is one more notification.
	got := notificationKindsShownTo(f.editor)
	if n := len(got) - len(slices.DeleteFunc(slices.Clone(got), func(kind string) bool { return kind == "card_member_added" })); n != 1 {
		t.Fatalf("the person who is added is told once: %v", got)
	}
	if got := notificationKindsShownTo(f.owner); len(got) != 0 {
		t.Fatalf("the person whose rights it ran with is not told of their own rule: %v", got)
	}
	added := f.activityOf(card)[1]
	if added["kind"] != "card_member_added" || objOf(t, added, "data")["automation_list_id"] != f.todo || added["user_id"] != f.owner.id {
		t.Fatalf("the entry says the automation added the person: %v", added)
	}
	if watching := f.editor.expect(http.StatusOK, "GET", "/api/cards/"+card, nil)["watching"]; watching != true {
		t.Fatalf("somebody who is added watches the card, as for a manual add: %v", watching)
	}
}

func TestAutomationArchivingEndsTheRun(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.putRuleAsOwner(f.todo, f.markerAction("✅"), obj{"kind": "archive"}, f.markerAction("🔥"), obj{"kind": "add_label", "label_id": f.label})

	created := f.createIn(f.owner, f.todo, "Done at once")
	if created["archived"] != true || created["marker"] != "✅" || len(listOf(t, created, "labels")) != 0 {
		t.Fatalf("the card: %v", created)
	}
	want := []string{"set_marker", "archive", "set_marker: the card is archived", "add_label: the card is archived"}
	if got := f.stepsOf(id(created)); !slices.Equal(got, want) {
		t.Fatalf("steps: %v", got)
	}
	if got := f.cardsIn(f.todo); len(got) != 0 {
		t.Fatalf("an archived card is not on the board: %v", got)
	}
}

func TestAutomationSkipsWhatCannotRunAndGoesOn(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	leaver := f.e.register("leaver")
	f.addBoardMember(leaver, "viewer")
	f.putRuleAsOwner(f.todo,
		obj{"kind": "complete_due"},
		obj{"kind": "move", "list_id": f.third},
		obj{"kind": "add_member", "user_id": leaver.id},
		obj{"kind": "add_label", "label_id": f.label})
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.third, obj{"archived": true})
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+f.boardID+"/members/"+leaver.id, nil)

	card := id(f.createIn(f.owner, f.todo, "Stuck"))
	want := []string{
		"complete_due: the card has no due date",
		"move: the list is archived",
		"add_member: not a member of this board",
		"add_label",
	}
	if got := f.stepsOf(card); !slices.Equal(got, want) {
		t.Fatalf("steps: %v", got)
	}
	if got := f.card(card); got["list_id"] != f.todo || len(listOf(t, got, "labels")) != 1 || len(listOf(t, got, "members")) != 0 {
		t.Fatalf("the steps that could run did: %v", got)
	}
}

func TestAutomationCopiesRespectTheOpenCardBudget(t *testing.T) {
	t.Parallel()
	counts := budgets.Default()
	counts.OpenCardsPerBoard = 3
	f := newAutomationFixture(t, withOptions(func(o *api.Options) { o.Budgets = counts }))
	f.addCard(f.done, "One")
	f.addCard(f.done, "Two")
	f.putRuleAsOwner(f.todo, obj{"kind": "copy", "list_id": f.done}, obj{"kind": "move", "list_id": f.third})

	card := id(f.createIn(f.owner, f.todo, "Arriving"))
	want := []string{"copy: at most 3 open cards are allowed here", "move"}
	if got := f.stepsOf(card); !slices.Equal(got, want) {
		t.Fatalf("steps: %v", got)
	}
	if f.card(card)["list_id"] != f.third || len(f.cardsIn(f.done)) != 2 {
		t.Fatalf("the move stands and the copy was not made: %v", f.cardsIn(f.done))
	}
}

func TestAutomationCopiesAtMostWhatTheRuleAllows(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.putRuleAsOwner(f.todo,
		obj{"kind": "copy", "list_id": f.done}, obj{"kind": "copy", "list_id": f.done}, obj{"kind": "copy", "list_id": f.third})

	f.createIn(f.owner, f.todo, "Original")
	if got := f.cardsIn(f.done); !slices.Equal(got, []string{"Original", "Original"}) || len(f.cardsIn(f.third)) != 1 {
		t.Fatalf("three copies: %v %v", got, f.cardsIn(f.third))
	}
}

func TestAutomationCopiesTriggerNothingAndNeitherDoLoops(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	// A card that arrives in todo is sent to done, and one that arrives in done back to todo.
	f.putRuleAsOwner(f.todo, obj{"kind": "move", "list_id": f.done}, f.markerAction("✅"))
	f.putRuleAsOwner(f.done, obj{"kind": "move", "list_id": f.todo}, f.markerAction("🔥"))

	card := id(f.createIn(f.owner, f.todo, "Ping"))
	if got := f.card(card); got["list_id"] != f.done || got["marker"] != "✅" {
		t.Fatalf("the card is where the first rule sent it and the second did not run: %v", got)
	}
	runs := 0
	for _, kind := range f.activityKindsOf(card) {
		if kind == "automation_ran" {
			runs++
		}
	}
	if runs != 1 {
		t.Fatalf("one run entry: %v", f.activityKindsOf(card))
	}

	// A copy into a list that has a rule does not trigger that rule.
	f.putRuleAsOwner(f.third, f.markerAction("🔥"))
	f.putRuleAsOwner(f.todo, obj{"kind": "copy", "list_id": f.third})
	f.createIn(f.owner, f.todo, "Original")
	copied := objsOf(t, f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil), "cards")
	for _, c := range copied {
		if c["list_id"] == f.third && (c["marker"] != nil || f.runOf(id(c)) != nil) {
			t.Fatalf("a copy triggers nothing: %v", c)
		}
	}
}
