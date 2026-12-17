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
	var lockedFor boardOwner
	plan := func() (txPlan, error) {
		var err error
		lockedFor, err = readBoardOwner(r.Context(), s.db, boardID)
		return transferPlan(boardID, me.ID, lockedFor, target), err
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
// the locks of transferPlan, which was made for expected: if the owner is not the one the locks
// were planned for, the plan is stale (inTxReplanned plans again).
func transferBoardOwnership(ctx context.Context, tx pgx.Tx, boardID string, target, expected boardOwner) (boardOwner, automationHandover, error) {
	var from boardOwner
	var handover automationHandover
	err := tx.QueryRow(ctx, `SELECT owner_user_id, owner_team_id FROM boards WHERE id = $1`, boardID).Scan(&from.UserID, &from.TeamID)
	if err != nil {
		return from, handover, err
	}
	if !from.equals(expected) {
		return from, handover, errPlanStale
	}
	if from.equals(target) {
		return from, handover, nil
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
	// are the new owner's from now on, who has them. The new owner is locked FOR SHARE by transferPlan.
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
	return from, handover, err
}

// reassignAutomation makes the person the last saver of the rules and clean-ups of the board, the
// ones they are not the last saver of yet, and counts them; created_by is history and stays.
func reassignAutomation(ctx context.Context, tx pgx.Tx, boardID, userID string) (automationHandover, error) {
	var handover automationHandover
	rules, err := tx.Exec(ctx,
		`UPDATE list_automations a SET updated_by = $2 FROM lists l
		 WHERE l.id = a.list_id AND l.board_id = $1 AND a.updated_by <> $2`, boardID, userID)
	if err != nil {
		return handover, err
	}
	cleanups, err := tx.Exec(ctx,
		`UPDATE list_cleanups k SET updated_by = $2 FROM lists l
		 WHERE l.id = k.list_id AND l.board_id = $1 AND k.updated_by <> $2`, boardID, userID)
	handover.rulesReassigned, handover.cleanupsReassigned = int(rules.RowsAffected()), int(cleanups.RowsAffected())
	return handover, err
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
