package api

import (
	"slices"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

// The plan of a transaction that may run the rules of a list locks the setters and the added
// people of all of them, not of the first alone.
func TestAutomationPlanLocksThePeopleOfAllRules(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}
	user := func(name string) string {
		return insertReturningID(t, pool, `INSERT INTO users (email, name, password_hash) VALUES ($1 || '@example.com', $1, 'x') RETURNING id`, name)
	}
	ada, bob, carol, dave, erin := user("ada"), user("bob"), user("carol"), user("dave"), user("erin")
	boardID := insertReturningID(t, pool, `INSERT INTO boards (title, owner_user_id, created_by) VALUES ('b', $1, $1) RETURNING id`, ada)
	listID := insertReturningID(t, pool, `INSERT INTO lists (board_id, title, position) VALUES ($1, 'l', 1) RETURNING id`, boardID)
	otherListID := insertReturningID(t, pool, `INSERT INTO lists (board_id, title, position) VALUES ($1, 'o', 2) RETURNING id`, boardID)
	rule := func(listID string, position int, setBy, addedPerson string) {
		ruleID := insertReturningID(t, pool, `INSERT INTO list_automations (list_id, position, created_by, updated_by) VALUES ($1, $2, $3, $3) RETURNING id`, listID, position, setBy)
		mustExec(t, pool, `INSERT INTO list_automation_actions (rule_id, position, kind, user_id) VALUES ($1, 0, 'add_member', $2)`, ruleID, addedPerson)
	}
	rule(listID, 0, ada, carol)
	rule(listID, 1, bob, dave)
	rule(otherListID, 0, erin, erin)

	plan, _ := s.automationPlan(t.Context(), boardID, listID)
	planned, err := plan()
	if err != nil {
		t.Fatal(err)
	}
	var locked []string
	for userID, lock := range planned.Users {
		if lock != lockShare {
			t.Errorf("user %s is locked %v, want share", userID, lock)
		}
		locked = append(locked, userID)
	}
	slices.Sort(locked)
	want := []string{ada, bob, carol, dave}
	slices.Sort(want)
	if !slices.Equal(locked, want) {
		t.Errorf("locked %v, want the setters and added people of both rules, %v", locked, want)
	}
	if !slices.Equal(planned.Boards, []string{boardID}) {
		t.Errorf("boards %v", planned.Boards)
	}
}
