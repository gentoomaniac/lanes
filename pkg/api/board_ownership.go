package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
)

// boardOwner is who owns a board: exactly one of the two is set.
type boardOwner struct {
	UserID *string `json:"user_id"`
	TeamID *string `json:"team_id"`
}

func (o boardOwner) equals(other boardOwner) bool {
	return equalIDs(o.UserID, other.UserID) && equalIDs(o.TeamID, other.TeamID)
}

// equalIDs compares optional ids, which are in the database's spelling (see parseID).
func equalIDs(a, b *string) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

type transferBoardRequest struct {
	UserID string `json:"user_id" doc:"The new owner by id; give this, email or team_id."`
	Email  string `json:"email" doc:"The new owner by email."`
	TeamID string `json:"team_id" doc:"A team the caller is in, as the new owner."`
}

func (s *Server) registerBoardOwnershipRoutes() {
	s.routeAuthed("POST /api/boards/{id}/transfer", s.transferBoardByOwner)
}

// transferBoardByOwner hands the board to another account or to a team the owner is in. The
// previous owner stays on the board as an editor.
func (s *Server) transferBoardByOwner(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.requireBoardRole(r.Context(), me, boardID, roleOwner); err != nil {
		return err
	}
	var body transferBoardRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	var target boardOwner
	if body.TeamID != "" {
		teamID, err := parseID(body.TeamID)
		if err != nil {
			return badRequest("team_id is not a team id")
		}
		if _, err := s.requireTeamRole(r.Context(), me, teamID, teamRoleMember); err != nil {
			return err
		}
		target.TeamID = &teamID
	} else {
		userID, err := s.resolveUser(r.Context(), memberRequest{UserID: body.UserID, Email: body.Email})
		if err != nil {
			return err
		}
		target.UserID = &userID
	}

	// The owner is read before the locks to know what to lock, and checked again under them, see
	// transferBoardOwnership.
	var lockedFor transferLocks
	plan := func() (txPlan, error) {
		var plan txPlan
		var err error
		plan, lockedFor, err = s.planTransfer(r.Context(), boardID, me.ID, target)
		return plan, err
	}
	var updated board
	err = s.inTxReplanned(r.Context(), plan, func(tx pgx.Tx) error {
		if err := requireActiveTransferTarget(r.Context(), tx, target); err != nil {
			return err
		}
		if err := requireSudoTx(r, tx, me); err != nil {
			return err
		}
		if target.TeamID != nil {
			if _, err := requireTeamRoleIn(r.Context(), tx, me, *target.TeamID, teamRoleMember); err != nil {
				return err
			}
		}
		from, handover, err := transferBoardOwnership(r.Context(), tx, boardID, target, lockedFor)
		if err != nil {
			return err
		}
		if err := recordBoardTransfer(r.Context(), tx, boardID, from, target, handover, false); err != nil {
			return err
		}
		entry := activityEntry{
			BoardID: &boardID, ActorID: me.ID, Kind: activityBoardTransferred,
			Data: map[string]any{"from": from, "to": target},
		}
		if target.UserID != nil {
			entry.Direct = []string{*target.UserID}
		}
		if err := recordActivity(r.Context(), tx, entry); err != nil {
			return err
		}
		if updated, err = s.loadBoard(r.Context(), tx, me.ID, boardID); err != nil {
			return err
		}
		return notifyBoardAccessChanged(r, tx, boardID)
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, updated)
	return nil
}

// automationHandover counts what a transfer did to the standing automation of the board.
type automationHandover struct {
	rulesReassigned, cleanupsReassigned int
	rulesFlagged, cleanupsFlagged       int
}

// recordBoardTransfer records a change of the owner in the audit log, with the counts of what
// happened to the board's automation when there are any; handing the board to its owner changes
// nothing and records nothing.
func recordBoardTransfer(ctx context.Context, tx pgx.Tx, boardID string, from, to boardOwner, handover automationHandover, asAdmin bool) error {
	if from.equals(to) {
		return nil
	}
	details := map[string]any{"from": from, "to": to, "as_admin": asAdmin}
	if handover.rulesReassigned > 0 {
		details["rules_reassigned"] = handover.rulesReassigned
	}
	if handover.cleanupsReassigned > 0 {
		details["cleanups_reassigned"] = handover.cleanupsReassigned
	}
	if handover.rulesFlagged > 0 {
		details["rules_flagged"] = handover.rulesFlagged
	}
	if handover.cleanupsFlagged > 0 {
		details["cleanups_flagged"] = handover.cleanupsFlagged
	}
	return recordAudit(ctx, tx, auditEntry{
		Kind: auditBoardTransferred, TargetType: auditTargetBoard, TargetID: boardID, Details: details,
	})
}

// readBoardOwner is the owner of the board as it is now, read without a lock: the snapshot that
// transferPlan locks for and transferBoardOwnership validates under the board lock.
func readBoardOwner(ctx context.Context, q querier, boardID string) (boardOwner, error) {
	var owner boardOwner
	err := q.QueryRow(ctx, `SELECT owner_user_id, owner_team_id FROM boards WHERE id = $1`, boardID).Scan(&owner.UserID, &owner.TeamID)
	return owner, err
}

// transferLocks is what a transfer was planned for, read before its locks: the owner, and for a
// person's board that goes to a team the people who last saved its rules and clean-ups.
type transferLocks struct {
	owner   boardOwner
	authors []string
}

// automationAuthorsSQL selects the people who last saved a rule or clean-up of the board $1.
const automationAuthorsSQL = `
	SELECT a.updated_by::text FROM list_automations a JOIN lists l ON l.id = a.list_id WHERE l.board_id = $1
	UNION SELECT k.updated_by::text FROM list_cleanups k JOIN lists l ON l.id = k.list_id WHERE l.board_id = $1`

// planTransfer reads what a transfer of the board to target must lock and returns its plan. The
// authors are locked only when the board goes from a person to a team: the transfer then decides
// from their account and rights which automation is paused, and a deactivation (which locks the
// user FOR UPDATE) must either come before it or wait for it. Moving a team's automation takes no
// author lock, as running it does not.
func (s *Server) planTransfer(ctx context.Context, boardID, actorID string, target boardOwner) (txPlan, transferLocks, error) {
	var locks transferLocks
	var err error
	if locks.owner, err = readBoardOwner(ctx, s.db, boardID); err != nil {
		return txPlan{}, locks, err
	}
	plan := transferPlan(boardID, actorID, locks.owner, target)
	if locks.owner.UserID != nil && target.TeamID != nil {
		if locks.authors, err = queryIDs(ctx, s.db, automationAuthorsSQL, boardID); err != nil {
			return txPlan{}, locks, err
		}
		for _, userID := range locks.authors {
			plan.Users.raise(userID, lockShare)
		}
	}
	return plan, locks, nil
}

// transferPlan is the lock plan of a transfer: the actor, the previous owner and a new owner that
// is an account (FOR SHARE), the teams of both owners (FOR SHARE) and the board. Nothing else may
// lock a user row first and then wait for the board: the foreign keys of the rows the transfer
// writes would lock them later in another order. Planning them all up front, in the one global
// order, also keeps a transfer from holding the actor's row while it waits for a user that a
// change of an admin (patchUser, which locks users in id order) holds.
func transferPlan(boardID, actorID string, current, target boardOwner) txPlan {
	plan := txPlan{Users: rowLocks{}, Teams: rowLocks{}}.readBoards(boardID)
	plan.Users.raise(actorID, lockShare)
	for _, owner := range []boardOwner{current, target} {
		if owner.UserID != nil {
			plan.Users.raise(*owner.UserID, lockShare)
		}
		if owner.TeamID != nil {
			plan.Teams.raise(*owner.TeamID, lockShare)
		}
	}
	return plan
}

// requireActiveTransferTarget refuses a new owner that is not an active person. Call it under the
// locks of transferPlan.
func requireActiveTransferTarget(ctx context.Context, tx pgx.Tx, target boardOwner) error {
	if target.UserID == nil {
		return nil
	}
	var isActive bool
	err := tx.QueryRow(ctx, `SELECT NOT deactivated AND NOT is_bot FROM users WHERE id = $1`, *target.UserID).Scan(&isActive)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !isActive) {
		return badRequest("the owner must be an active person")
	}
	return err
}

// transferBoardOwnership makes target the owner and returns the previous one and what happened to
// the board's automation. The previous owner stays as an editor, so that a transfer does not lock
// out the person who made the board; the new owner needs no member row of their own. Call it under
// the locks of planTransfer, which was made for expected: if the owner or the authors of the automation
// are not the ones the locks were planned for, the plan is stale (inTxReplanned plans again).
func transferBoardOwnership(ctx context.Context, tx pgx.Tx, boardID string, target boardOwner, expected transferLocks) (boardOwner, automationHandover, error) {
	var from boardOwner
	var handover automationHandover
	err := tx.QueryRow(ctx, `SELECT owner_user_id, owner_team_id FROM boards WHERE id = $1`, boardID).Scan(&from.UserID, &from.TeamID)
	if err != nil {
		return from, handover, err
	}
	if !from.equals(expected.owner) {
		return from, handover, errPlanStale
	}
	if from.equals(target) {
		return from, handover, nil
	}
	// What is paused is decided with the rights of the old model: the board is still a person's here,
	// and after the update the team's rights would answer.
	if from.UserID != nil && target.TeamID != nil {
		// The authors are locked FOR SHARE (planTransfer); a rule saved by somebody else since is stale.
		if err := requireSameIDs(ctx, tx, expected.authors, automationAuthorsSQL, boardID); err != nil {
			return from, handover, err
		}
		if handover, err = flagPausedAutomation(ctx, tx, boardID); err != nil {
			return from, handover, err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE boards SET owner_user_id = $2, owner_team_id = $3 WHERE id = $1`, boardID, target.UserID, target.TeamID)
	if err != nil {
		return from, handover, err
	}
	// The board's photo must stay usable: it moves into the new owner's library.
	if err := movePhotoToOwner(ctx, tx, boardID, target); err != nil {
		return from, handover, err
	}
	// The rules of a team board have authors with no rights on the person's board it becomes: they
	// are the new owner's from now on, who has them, and nothing is left to review. The new owner is
	// locked FOR SHARE by transferPlan.
	if from.TeamID != nil && target.UserID != nil {
		if handover, err = reassignAutomation(ctx, tx, boardID, *target.UserID); err != nil {
			return from, handover, err
		}
	}
	if target.UserID != nil {
		_, err = tx.Exec(ctx, `DELETE FROM board_members WHERE board_id = $1 AND user_id = $2`, boardID, target.UserID)
	} else {
		_, err = tx.Exec(ctx, `DELETE FROM board_member_teams WHERE board_id = $1 AND team_id = $2`, boardID, target.TeamID)
	}
	if err != nil {
		return from, handover, err
	}
	if from.UserID != nil {
		err = addBoardEditor(ctx, tx, boardID, *from.UserID)
	} else {
		_, err = tx.Exec(ctx,
			`INSERT INTO board_member_teams (board_id, team_id, role) VALUES ($1, $2, 'editor')
			 ON CONFLICT (board_id, team_id) DO UPDATE SET role = 'editor'`, boardID, from.TeamID)
	}
	if err != nil {
		return from, handover, err
	}
	// The new owner gains the board; the previous one stays an editor and knows it already.
	who := overviewAudience{}
	if target.UserID != nil {
		who.UserIDs = []string{*target.UserID}
	} else {
		who.TeamID = *target.TeamID
	}
	return from, handover, emitOverviewHints(ctx, tx, eventOverviewChanged, who)
}

// reassignAutomation makes the person the last saver of the rules and clean-ups of the board, the
// ones they are not the last saver of yet, and counts them; created_by is history and stays. The
// review flags go too: a personal row is paused by the rights of its saver, not by a flag.
func reassignAutomation(ctx context.Context, tx pgx.Tx, boardID, userID string) (automationHandover, error) {
	var handover automationHandover
	counts := []*int{&handover.rulesReassigned, &handover.cleanupsReassigned}
	for i, table := range []string{"list_automations", "list_cleanups"} {
		tag, err := tx.Exec(ctx,
			`UPDATE `+table+` t SET updated_by = $2 FROM lists l WHERE l.id = t.list_id AND l.board_id = $1 AND t.updated_by <> $2`, boardID, userID)
		if err != nil {
			return handover, err
		}
		*counts[i] = int(tag.RowsAffected())
		_, err = tx.Exec(ctx, `UPDATE `+table+` t SET needs_review = false FROM lists l WHERE l.id = t.list_id AND l.board_id = $1 AND t.needs_review`, boardID)
		if err != nil {
			return handover, err
		}
	}
	return handover, nil
}

// flagPausedAutomation flags the rules and clean-ups of a person's board that are paused now (their
// last saver is deactivated or no editor of the board), so that they do not start when the board
// becomes a team's, whose automation is never paused for a person. Call it before the owner changes.
func flagPausedAutomation(ctx context.Context, tx pgx.Tx, boardID string) (automationHandover, error) {
	var handover automationHandover
	counts := []*int{&handover.rulesFlagged, &handover.cleanupsFlagged}
	for i, table := range []string{"list_automations", "list_cleanups"} {
		tag, err := tx.Exec(ctx,
			`UPDATE `+table+` t SET needs_review = true FROM lists l, users u
			 WHERE l.id = t.list_id AND l.board_id = $1 AND u.id = t.updated_by AND NOT t.needs_review
			   AND (u.deactivated OR board_access_level($1, t.updated_by) < $2)`, boardID, int(roleEditor))
		if err != nil {
			return handover, err
		}
		*counts[i] = int(tag.RowsAffected())
	}
	return handover, nil
}

// notifyBoardAccessChanged tells everybody who has the board open, and the chat streams, that
// who may do what on the board has changed.
func notifyBoardAccessChanged(r *http.Request, tx pgx.Tx, boardID string) error {
	if err := notify(r, tx, event{BoardID: boardID, Type: eventBoardUpdated}); err != nil {
		return err
	}
	if err := notify(r, tx, event{BoardID: boardID, Type: eventMembersChanged}); err != nil {
		return err
	}
	return notifyChannelsChanged(r, tx, "")
}
