package trelloimport

import "testing"

func TestCardsKeepTheirTrelloNumberAndTheRestFollowAboveIt(t *testing.T) {
	plan := boardPlan(t)

	// Trello numbers 12, 3, a repeated 12, none and 5 in export order: the repeated and the
	// missing one are numbered above the largest kept number, in that order.
	want := map[string]int{
		"Write launch plan": 12, "Set up CI": 3, "Idea: dark mode": 5, "Pick a CMS": 13, "Collect brand assets": 14,
	}
	for title, number := range want {
		if got := findCard(t, plan, title).Number; got != number {
			t.Errorf("number of %q: %d, want %d", title, got, number)
		}
	}
}
