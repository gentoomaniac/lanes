package api

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Automation on a team board belongs to the team: it runs as nobody and is never paused for a
// person. See "Team-owned automation" in docs/design.md. This file holds what the rules and the
// clean-ups share for that: the pause test, the actor of a run and the record of a change.

// automationPausedSQL is true when the rule or clean-up `row` (an alias of list_automations or
// list_cleanups) does not run now. On a team board that is decided by the row's flag alone (set
// when it became the team's while it was paused, cleared by the next save of an editor): no fact
// about a person is read. On a personal board the last saver must be active and an editor.
// `board` is the alias of the row's board, `saver` the alias of the users row of its updated_by
// and minRole the SQL expression of the lowest role that may run (an editor).
func automationPausedSQL(row, board, saver, minRole string) string {
	return fmt.Sprintf(`CASE WHEN %[2]s.owner_team_id IS NOT NULL THEN %[1]s.needs_review
	  ELSE %[3]s.deactivated OR board_access_level(%[2]s.id, %[1]s.updated_by) < %[4]s END`, row, board, saver, minRole)
}

// pausedReason says why a row that is paused is, as the API reports it.
func pausedReason(isTeamOwned, needsReview, isDeactivated, isNotEditor bool) string {
	switch {
	case isTeamOwned && needsReview:
		return pausedNeedsReview
	case isTeamOwned:
		return ""
	case isDeactivated:
		return pausedInactive
	case isNotEditor:
		return pausedNotEditor
	}
	return ""
}

// The reasons a rule or clean-up is paused.
const (
	pausedInactive    = "inactive"
	pausedNotEditor   = "not_editor"
	pausedNeedsReview = "needs_review"
)

// automationAuthor is a person who saved a rule or a clean-up, as the entries of a run name them.
type automationAuthor struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// automationActor is who the changes of an automation are credited to. A personal rule acts as its
// last saver (id). A team's acts as nobody (id empty, so the entries have no user) and its entries
// name the two people who saved it, as they were when the entry was written.
type automationActor struct {
	id                 string
	isTeam             bool
	setUpBy, changedBy automationAuthor
}

func newAutomationActor(isTeam bool, createdBy, updatedBy automationAuthor) automationActor {
	if !isTeam {
		return automationActor{id: updatedBy.ID}
	}
	return automationActor{isTeam: true, setUpBy: createdBy, changedBy: updatedBy}
}

// stamp adds to the data of an entry what says that the team's automation of the list made it. The
// data of a personal run stays as it is: its actor says whose rights ran.
func (a automationActor) stamp(data map[string]any, listID string) map[string]any {
	if a.isTeam {
		data["automation_list_id"] = listID
		data["set_up_by"] = a.setUpBy
		data["changed_by"] = a.changedBy
	}
	return data
}

// automationChange is a rule or a clean-up that was saved or removed on a board.
type automationChange struct {
	boardID, listID string
	// ruleID is empty for the clean-up of the list.
	ruleID string
	// createdBy and updatedBy are the ids of the authors after the change, empty for a removed row.
	createdBy, updatedBy string
	// kinds are the kinds of the actions of a rule; days the days of a clean-up.
	kinds     []string
	days      int
	isRemoved bool
}

// recordAutomationChange records the change of a rule or clean-up, in the transaction of the
// change and by the person who made it: as an entry of the board's activity, which the people of
// the board read and which notifies nobody, and, for a team board, in the audit log, which only
// admins read. The rules of a personal board run as its owner on cards that editors share, so
// the editors see that one was saved or removed, but it is no matter for the instance's audit.
func recordAutomationChange(ctx context.Context, tx pgx.Tx, actorID string, change automationChange) error {
	var isTeamBoard bool
	var listTitle string
	err := tx.QueryRow(ctx,
		`SELECT b.owner_team_id IS NOT NULL, l.title FROM boards b JOIN lists l ON l.board_id = b.id WHERE b.id = $1 AND l.id = $2`,
		change.boardID, change.listID).Scan(&isTeamBoard, &listTitle)
	if err != nil {
		return err
	}
	details := map[string]any{"list_id": change.listID}
	data := map[string]any{"list_id": change.listID, "list_title": listTitle, "removed": change.isRemoved}
	if change.ruleID != "" {
		details["rule_id"], data["rule_id"] = change.ruleID, change.ruleID
		if change.kinds != nil {
			details["action_kinds"] = change.kinds
		}
	} else {
		details["cleanup"], data["cleanup"] = true, true
		if change.days > 0 {
			details["days"] = change.days
		}
	}
	if change.createdBy != "" {
		details["created_by"], details["updated_by"] = change.createdBy, change.updatedBy
	}
	kind := auditAutomationSaved
	if change.isRemoved {
		kind = auditAutomationRemoved
	}
	if isTeamBoard {
		err := recordAudit(ctx, tx, auditEntry{Kind: kind, TargetType: auditTargetBoard, TargetID: change.boardID, Details: details})
		if err != nil {
			return err
		}
	}
	return recordActivity(ctx, tx, activityEntry{BoardID: &change.boardID, ActorID: actorID, Kind: activityAutomationChanged, Data: data})
}
