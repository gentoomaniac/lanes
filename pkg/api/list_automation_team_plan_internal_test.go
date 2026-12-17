package api

import (
	"errors"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

// makeTeamBoard hands the board to a new team by SQL.
func makeTeamBoard(t *testing.T, s *Server, boardID string) {
	t.Helper()
	teamID := insertReturningID(t, s.db, `INSERT INTO teams (name) VALUES ('crew') RETURNING id`)
	mustExec(t, s.db, `UPDATE boards SET owner_user_id = NULL, owner_team_id = $2 WHERE id = $1`, boardID, teamID)
}

// A team board's plan locks the board and no author, so a person's deactivation does not wait for a
// run and the run does not wait for it. The check under the lock still answers that the board has a
// clean-up: a team board has clean-ups and no setters, and "no setters" is not "no clean-ups".
func TestTheCleanupPlanOfATeamBoardLocksNoSetterAndKnowsItHasCleanups(t *testing.T) {
	t.Parallel()
	c := newCleanupBoard(t)
	makeTeamBoard(t, c.s, c.boardID)

	plan, requireSameSetters := c.s.listCleanupPlan(t.Context(), c.boardID)
	planned, err := plan()
	if err != nil {
		t.Fatal(err)
	}
	if len(planned.Users) != 0 || !slices.Equal(planned.Boards, []string{c.boardID}) {
		t.Fatalf("users %v, boards %v", planned.Users, planned.Boards)
	}
	var hasCleanups bool
	err = c.s.inTxPlanned(t.Context(), planned, func(tx pgx.Tx) (err error) {
		hasCleanups, err = requireSameSetters(tx)
		return err
	})
	if err != nil || !hasCleanups {
		t.Fatalf("a team board with a clean-up and no setters: %v, %v", hasCleanups, err)
	}
}

// A board that changes between a person and a team after the plan was made has another set of
// people to lock, which the check under the lock notices.
func TestThePlansNoticeABoardThatChangedHandsBetweenPlanAndLocks(t *testing.T) {
	t.Parallel()
	c := newCleanupBoard(t)
	plan, requireSameSetters := c.s.listCleanupPlan(t.Context(), c.boardID)
	planned, err := plan()
	if err != nil || planned.Users[c.ada] != lockShare {
		t.Fatalf("the plan of a personal board locks the setter: %v, %v", planned.Users, err)
	}
	makeTeamBoard(t, c.s, c.boardID)
	err = c.s.inTxPlanned(t.Context(), planned, func(tx pgx.Tx) error {
		_, err := requireSameSetters(tx)
		return err
	})
	if !errors.Is(err, errPlanStale) {
		t.Fatalf("the cleanup plan after a transfer: %v, want a stale plan", err)
	}
}

// The plan of an arrival: a personal board's rule locks its last saver and the people it adds, a
// team board's only the people it adds, and the change of kind between plan and locks is stale.
func TestTheAutomationPlanLocksNoAuthorOfATeamBoard(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}
	user := func(name string) string {
		return insertReturningID(t, pool, `INSERT INTO users (email, name, password_hash) VALUES ($1 || '@example.com', $1, 'x') RETURNING id`, name)
	}
	ada, bob := user("ada"), user("bob")
	boardID := insertReturningID(t, pool, `INSERT INTO boards (title, owner_user_id, created_by) VALUES ('b', $1, $1) RETURNING id`, ada)
	listID := insertReturningID(t, pool, `INSERT INTO lists (board_id, title, position) VALUES ($1, 'l', 1) RETURNING id`, boardID)
	ruleID := insertReturningID(t, pool, `INSERT INTO list_automations (list_id, position, created_by, updated_by) VALUES ($1, 0, $2, $2) RETURNING id`, listID, ada)
	mustExec(t, pool, `INSERT INTO list_automation_actions (rule_id, position, kind, user_id) VALUES ($1, 0, 'add_member', $2)`, ruleID, bob)

	plan, requireSamePeople := s.automationPlan(t.Context(), boardID, listID)
	personal, err := plan()
	if err != nil {
		t.Fatal(err)
	}
	if len(personal.Users) != 2 || personal.Users[ada] != lockShare || personal.Users[bob] != lockShare {
		t.Fatalf("a personal board's plan locks the last saver and the added person: %v", personal.Users)
	}

	makeTeamBoard(t, s, boardID)
	err = s.inTxPlanned(t.Context(), personal, requireSamePeople)
	if !errors.Is(err, errPlanStale) {
		t.Fatalf("the plan made for a personal board after it became a team's: %v, want a stale plan", err)
	}
	plan, requireSamePeople = s.automationPlan(t.Context(), boardID, listID)
	team, err := plan()
	if err != nil {
		t.Fatal(err)
	}
	if len(team.Users) != 1 || team.Users[bob] != lockShare || !slices.Equal(team.Boards, []string{boardID}) {
		t.Fatalf("a team board's plan locks the board and the added person only: %v", team.Users)
	}
	if err := s.inTxPlanned(t.Context(), team, requireSamePeople); err != nil {
		t.Fatalf("a plan that is not stale trips nothing: %v", err)
	}
}
