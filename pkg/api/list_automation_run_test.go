package api_test

import (
	"net/http"
	"slices"
	"testing"
	"time"
)

// createIn adds a card to the list as c.
func (f automationFixture) createIn(c *client, listID, title string) obj {
	return c.expect(http.StatusCreated, "POST", "/api/lists/"+listID+"/cards", obj{"title": title})
}

// moveCardTo moves the card to the end of the list as c.
func (f automationFixture) moveCardTo(c *client, cardID, listID string) obj {
	return c.expect(http.StatusOK, "POST", "/api/cards/"+cardID+"/move", obj{"list_id": listID, "index": 1000})
}

func (f automationFixture) card(cardID string) obj {
	return f.owner.expect(http.StatusOK, "GET", "/api/cards/"+cardID, nil)
}

// activityOf returns the recorded changes of the card, newest first.
func (f automationFixture) activityOf(cardID string) []obj {
	return objsOf(f.e.t, f.owner.expect(http.StatusOK, "GET", f.boardViewPath+"/activity?card="+cardID, nil), "items")
}

func (f automationFixture) activityKindsOf(cardID string) []string {
	kinds := []string{}
	for _, item := range f.activityOf(cardID) {
		kinds = append(kinds, strOf(f.e.t, item, "kind"))
	}
	return kinds
}

// runOf returns the data of the card's newest "automation ran" entry, nil when there is none.
func (f automationFixture) runOf(cardID string) obj {
	for _, item := range f.activityOf(cardID) {
		if item["kind"] == "automation_ran" {
			return objOf(f.e.t, item, "data")
		}
	}
	return nil
}

// stepsOf returns the steps of the card's run as "kind" or "kind: reason" when skipped.
func (f automationFixture) stepsOf(cardID string) []string {
	run := f.runOf(cardID)
	if run == nil {
		return nil
	}
	steps := []string{}
	for _, step := range objsOf(f.e.t, run, "steps") {
		text := strOf(f.e.t, step, "kind")
		if reason, ok := step["skipped"].(string); ok {
			text += ": " + reason
		}
		steps = append(steps, text)
	}
	return steps
}

func (f automationFixture) cardsIn(listID string) []string { return f.cardTitles(listID) }

func labelIDsOf(t testing.TB, card obj) []string {
	ids := []string{}
	for _, l := range objsOf(t, card, "labels") {
		ids = append(ids, id(l))
	}
	return ids
}

// putRuleAsOwner saves the rule as the owner, who becomes the person whose rights it runs with.
func (f automationFixture) putRuleAsOwner(listID string, actions ...obj) {
	f.putRule(f.owner, http.StatusOK, listID, actions...)
}

func TestAutomationRunsWhenACardIsCreatedInTheList(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.addCard(f.done, "Already there")
	f.putRuleAsOwner(f.todo, obj{"kind": "add_label", "label_id": f.label}, f.markerAction("✅"), obj{"kind": "move", "list_id": f.done})
	stream := f.owner.mustOpenStream(f.boardID)

	created := f.createIn(f.editor, f.todo, "Fresh")
	if created["list_id"] != f.done || created["marker"] != "✅" || len(listOf(t, created, "labels")) != 1 {
		t.Fatalf("the answer shows the card as the rule left it: %v", created)
	}
	if got := f.cardsIn(f.done); !slices.Equal(got, []string{"Already there", "Fresh"}) || len(f.cardsIn(f.todo)) != 0 {
		t.Fatalf("moved to the end of the other list: %v", got)
	}
	if got := f.stepsOf(id(created)); !slices.Equal(got, []string{"add_label", "set_marker", "move"}) {
		t.Fatalf("the run entry lists the steps in order: %v", got)
	}
	// The run has the rights of the person who set it up, the move is a change of its own.
	moved := f.activityOf(id(created))[1]
	if moved["kind"] != "card_moved" || moved["user_id"] != f.owner.id || objOf(t, moved, "data")["automation_list_id"] != f.todo {
		t.Fatalf("the move is recorded as the setter's: %v", moved)
	}
	if run := f.activityOf(id(created))[0]; run["user_id"] != f.owner.id {
		t.Fatalf("the run is recorded as the setter's: %v", run)
	}

	// The run's events come first and carry no client id, so the tab that made the change takes them too.
	var types []any
	for len(types) < 3 {
		event := stream.next()
		if event["type"] == nil {
			continue // a notification for the owner, who watches the board
		}
		if event["client_id"] != nil {
			t.Fatalf("the run's events carry no client id: %v", event)
		}
		types = append(types, event["type"])
	}
	if !slices.Equal(types, []any{"card.updated", "card.moved", "card.created"}) {
		t.Fatalf("events: %v", types)
	}
}

func TestAutomationRunsWhenACardIsMovedIntoTheList(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.putRuleAsOwner(f.done, f.markerAction("✅"), obj{"kind": "move", "list_id": f.third})
	card := id(f.createIn(f.editor, f.todo, "Work"))

	moved := f.moveCardTo(f.editor, card, f.done)
	if moved["automation_ran"] != true || moved["list_id"] != f.third {
		t.Fatalf("the answer says where the card is now: %v", moved)
	}
	if f.card(card)["list_id"] != f.third || f.card(card)["marker"] != "✅" {
		t.Fatalf("card: %v", f.card(card))
	}
	if got := f.activityKindsOf(card); !slices.Equal(got, []string{"automation_ran", "card_moved", "card_moved", "card_created"}) {
		t.Fatalf("both moves and the run are recorded: %v", got)
	}
}

func TestAutomationStepsEachDoTheirPart(t *testing.T) {
	t.Parallel()
	someday := time.Now().UTC().Add(72 * time.Hour)
	cases := []struct {
		name    string
		actions func(f automationFixture) []obj
		prepare func(f automationFixture, card string)
		check   func(t *testing.T, f automationFixture, card obj)
	}{
		{
			name:    "copy",
			actions: func(f automationFixture) []obj { return []obj{{"kind": "copy", "list_id": f.done}} },
			prepare: func(f automationFixture, card string) {
				f.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/labels/"+f.label, nil)
				f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/checklists", obj{"title": "Steps"})
				f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"marker": "🔥", "description": "Body"})
			},
			check: func(t *testing.T, f automationFixture, card obj) {
				copies := f.cardsIn(f.done)
				if len(copies) != 1 || copies[0] != "Subject" {
					t.Fatalf("a copy at the end of the list: %v", copies)
				}
				copied := objsOf(t, f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil), "cards")
				var theCopy obj
				for _, c := range copied {
					if c["list_id"] == f.done {
						theCopy = c
					}
				}
				if theCopy == nil || theCopy["id"] == card["id"] || theCopy["marker"] != "🔥" || numOf(t, theCopy, "number") == numOf(t, card, "number") ||
					len(listOf(t, theCopy, "label_ids")) != 1 || numOf(t, theCopy, "checklist_total") != 0 {
					t.Fatalf("the copy is what a template card copy is: %v", theCopy)
				}
				if card["list_id"] != f.todo {
					t.Fatalf("the original stays: %v", card["list_id"])
				}
			},
		},
		{
			name: "add and remove labels",
			actions: func(f automationFixture) []obj {
				return []obj{{"kind": "add_label", "label_id": f.label}, {"kind": "remove_label", "label_id": f.label}, {"kind": "add_label", "label_id": f.label}}
			},
			check: func(t *testing.T, f automationFixture, card obj) {
				if got := labelIDsOf(t, card); !slices.Equal(got, []string{f.label}) {
					t.Fatalf("labels: %v", got)
				}
			},
		},
		{
			name:    "set the due date",
			actions: func(automationFixture) []obj { return []obj{{"kind": "set_due", "days": 2}} },
			check: func(t *testing.T, f automationFixture, card obj) {
				due, err := time.Parse(time.RFC3339, strOf(t, card, "due_at"))
				if err != nil || due.Sub(time.Now().Add(48*time.Hour)).Abs() > 2*time.Minute || due.Second() != 0 {
					t.Fatalf("due: %v %v", card["due_at"], err)
				}
			},
		},
		{
			name:    "clear the due date",
			actions: func(automationFixture) []obj { return []obj{{"kind": "clear_due"}} },
			prepare: func(f automationFixture, card string) {
				f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"due_at": someday.Format(time.RFC3339)})
			},
			check: func(t *testing.T, f automationFixture, card obj) {
				if card["due_at"] != nil {
					t.Fatalf("due: %v", card["due_at"])
				}
			},
		},
		{
			name:    "complete the due date",
			actions: func(automationFixture) []obj { return []obj{{"kind": "complete_due"}} },
			prepare: func(f automationFixture, card string) {
				f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"due_at": someday.Format(time.RFC3339)})
			},
			check: func(t *testing.T, f automationFixture, card obj) {
				if card["due_complete"] != true {
					t.Fatalf("not complete: %v", card)
				}
			},
		},
		{
			name: "set and clear the marker",
			actions: func(f automationFixture) []obj {
				return []obj{f.markerAction("🔥"), {"kind": "clear_marker"}, f.markerAction("✅")}
			},
			check: func(t *testing.T, f automationFixture, card obj) {
				if card["marker"] != "✅" {
					t.Fatalf("marker: %v", card["marker"])
				}
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newAutomationFixture(t)
			card := id(f.createIn(f.owner, f.done, "Subject"))
			if c.prepare != nil {
				c.prepare(f, card)
			}
			f.putRuleAsOwner(f.todo, c.actions(f)...)
			f.moveCardTo(f.editor, card, f.todo)
			c.check(t, f, f.card(card))
			if f.runOf(card) == nil {
				t.Fatal("the run is not recorded")
			}
		})
	}
}
