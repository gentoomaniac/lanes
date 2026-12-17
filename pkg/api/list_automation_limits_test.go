package api_test

import (
	"net/http"
	"testing"
)

// automationActions returns n actions that set the marker.
func (f automationFixture) automationActions(n int) []obj {
	actions := make([]obj, n)
	for i := range actions {
		actions[i] = f.markerAction("✅")
	}
	return actions
}

func TestAutomationActionsPerRuleIsAServerSetting(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	if got := f.owner.expect(http.StatusOK, "GET", "/api/admin/settings", nil)["automation_actions_per_rule"]; got != float64(10) {
		t.Fatalf("the default: %v", got)
	}
	f.putRule(f.owner, http.StatusOK, f.todo, f.automationActions(10)...)
	f.putRule(f.owner, http.StatusBadRequest, f.todo, f.automationActions(11)...)

	f.owner.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"automation_actions_per_rule": 12})
	f.putRule(f.owner, http.StatusOK, f.todo, f.automationActions(12)...)
	f.putRule(f.owner, http.StatusBadRequest, f.todo, f.automationActions(13)...)
}

func TestLoweringTheActionLimitOnlyAffectsSaves(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.putRuleAsOwner(f.todo, f.automationActions(5)...)
	f.putRuleAsOwner(f.done, f.automationActions(5)...)

	f.owner.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"automation_actions_per_rule": 2})
	// The rule is as it was and still runs.
	if got := objsOf(t, f.owner.expect(http.StatusOK, "GET", f.automationPath(f.todo), nil), "actions"); len(got) != 5 {
		t.Fatalf("the rule is kept: %d actions", len(got))
	}
	card := id(f.createIn(f.owner, f.todo, "Still runs"))
	if f.card(card)["marker"] != "✅" || len(f.stepsOf(card)) != 5 {
		t.Fatalf("the rule runs all its actions: %v", f.stepsOf(card))
	}

	// Saving it again is refused, with the number; trimming it or removing it works.
	body := f.putRule(f.owner, http.StatusBadRequest, f.todo, f.automationActions(5)...)
	if message := strOf(t, body, "error"); message != "at most 2 actions are allowed here" {
		t.Fatalf("the message names the limit: %q", message)
	}
	f.putRuleAsOwner(f.todo, f.automationActions(2)...)
	f.owner.expectStatus(http.StatusNoContent, "DELETE", f.automationPath(f.done), nil)
}
