package api_test

import (
	"net/http"
	"slices"
	"testing"
)

func TestAutomationPlacementDefaultsToTheBottomAndIsShown(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	saved := f.putRule(f.owner, http.StatusOK, f.todo,
		obj{"kind": "move", "list_id": f.done},
		obj{"kind": "copy", "list_id": f.done, "placement": "top"},
		obj{"kind": "add_label", "label_id": f.label})
	got := f.owner.expect(http.StatusOK, "GET", f.automationPath(f.todo), nil)
	for _, rule := range []obj{saved, got} {
		actions := objsOf(t, rule, "actions")
		if actions[0]["placement"] != "bottom" || actions[1]["placement"] != "top" || actions[2]["placement"] != nil {
			t.Fatalf("placements: %v", actions)
		}
	}

	for name, action := range map[string]obj{
		"placement on a label action": {"kind": "add_label", "label_id": f.label, "placement": "top"},
		"placement on a kind without": {"kind": "archive", "placement": "bottom"},
		"a placement that is none":    {"kind": "move", "list_id": f.done, "placement": "middle"},
	} {
		t.Run(name, func(t *testing.T) {
			f.putRule(f.owner, http.StatusBadRequest, f.todo, action)
		})
	}
}

func TestAutomationPutsTheCardAtTheTopOrTheBottom(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"move", "copy"} {
		for _, placement := range []string{"top", "bottom"} {
			t.Run(kind+" to the "+placement, func(t *testing.T) {
				t.Parallel()
				f := newAutomationFixture(t)
				// An archived card at the top of the target list must not matter for the order shown.
				f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+f.addCard(f.third, "Archived"), obj{"archived": true})
				f.addCard(f.third, "First")
				f.addCard(f.third, "Last")
				f.putRuleAsOwner(f.todo, obj{"kind": kind, "list_id": f.third, "placement": placement})

				f.createIn(f.owner, f.todo, "Arriving")
				want := []string{"Arriving", "First", "Last"}
				if placement == "bottom" {
					want = []string{"First", "Last", "Arriving"}
				}
				if got := f.cardsIn(f.third); !slices.Equal(got, want) {
					t.Fatalf("%s to the %s: %v, want %v", kind, placement, got, want)
				}
			})
		}
	}
}

func TestAutomationPlacementInAnEmptyList(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.putRuleAsOwner(f.todo, obj{"kind": "copy", "list_id": f.third, "placement": "top"}, obj{"kind": "move", "list_id": f.done, "placement": "top"})

	f.createIn(f.owner, f.todo, "Only")
	if got := f.cardsIn(f.third); !slices.Equal(got, []string{"Only"}) {
		t.Fatalf("copy: %v", got)
	}
	if got := f.cardsIn(f.done); !slices.Equal(got, []string{"Only"}) {
		t.Fatalf("move: %v", got)
	}
}
