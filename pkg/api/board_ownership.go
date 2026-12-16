package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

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

// equalIDs compares optional ids; the database spells them in lower case, clients may not.
func equalIDs(a, b *string) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && strings.EqualFold(*a, *b))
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
		if _, err := parseID(body.TeamID); err != nil {
			return badRequest("team_id is not a team id")
		}
		if _, err := s.requireTeamRole(r.Context(), me, body.TeamID, teamRoleMember); err != nil {
			return err
		}
		target.TeamID = &body.TeamID
	} else {
		userID, err := s.resolveUser(r.Context(), memberRequest{UserID: body.UserID, Email: body.Email})
		if err != nil {
			return err
		}
		target.UserID = &userID
	}

	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		// Lock order: users, teams, board (see lockBoard); lockBoard also checks the owner's access again.
		lockedFor, err := readBoardOwner(r.Context(), tx, boardID)
		if err != nil {
			return err
		}
		if err := lockTransferUsers(r.Context(), tx, me.ID, lockedFor, target); err != nil {
			return err
		}
		if err := requireSudoTx(r, tx, me); err != nil {
			return err
		}
		if err := lockTransferTeams(r.Context(), tx, lockedFor, target); err != nil {
			return err
		}
		if target.TeamID != nil {
			if _, err := requireTeamRoleIn(r.Context(), tx, me, *target.TeamID, teamRoleMember); err != nil {
				return err
			}
		}
		if err := lockBoard(r.Context(), tx, boardID); err != nil {
			return err
		}
		from, err := transferBoardOwnership(r.Context(), tx, boardID, target, lockedFor)
		if err != nil {
			return err
		}
		if err := recordBoardTransfer(r.Context(), tx, boardID, from, target, false); err != nil {
			return err
		}
		entry := activityEntry{
			BoardID: &boardID, ActorID: me.ID, Kind: "board_transferred",
			Data: map[string]any{"from": from, "to": target},
		}
		if target.UserID != nil {
			entry.Direct = []string{*target.UserID}
		}
		if err := recordActivity(r.Context(), tx, entry); err != nil {
			return err
		}
		return notifyBoardAccessChanged(r, tx, boardID)
	})
	if err != nil {
		return err
	}
	updated, err := s.loadBoard(r.Context(), me.ID, boardID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, updated)
	return nil
}

// recordBoardTransfer records a change of the owner in the audit log; handing the board to its
// owner changes nothing and records nothing.
func recordBoardTransfer(ctx context.Context, tx pgx.Tx, boardID string, from, to boardOwner, asAdmin bool) error {
	if from.equals(to) {
		return nil
	}
	return recordAudit(ctx, tx, auditEntry{
		Kind: auditBoardTransferred, TargetType: auditTargetBoard, TargetID: boardID,
		Details: map[string]any{"from": from, "to": to, "as_admin": asAdmin},
	})
}

// errOwnerChanged answers a transfer that lost a race with another change of the owner.
var errOwnerChanged = newError(http.StatusConflict, "the owner of the board changed meanwhile, try again")

// readBoardOwner is the owner of the board as it is now, read without a lock: the snapshot that
// lockTransferUsers and lockTransferTeams lock for and transferBoardOwnership validates under
// the board lock.
func readBoardOwner(ctx context.Context, q rowQuerier, boardID string) (boardOwner, error) {
	var owner boardOwner
	err := q.QueryRow(ctx, `SELECT owner_user_id, owner_team_id FROM boards WHERE id = $1`, boardID).Scan(&owner.UserID, &owner.TeamID)
	return owner, err
}

// lockTransferUsers share-locks, together and in id order, the accounts a transfer involves: the
// actor, the previous owner and a new owner that is an account (see the lock order at lockBoard).
// The new owner must be active. Nothing else may lock a user row first and then wait for the
// board: the foreign keys of the rows the transfer writes would lock them later in another order.
func lockTransferUsers(ctx context.Context, tx pgx.Tx, actorID string, current, target boardOwner) error {
	ids := []string{strings.ToLower(actorID)}
	for _, id := range []*string{current.UserID, target.UserID} {
		if id != nil {
			ids = append(ids, strings.ToLower(*id))
		}
	}
	if err := lockUsersInOrder(ctx, tx, sortedUnique(ids...)...); err != nil {
		return err
	}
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

// lockTransferTeams locks FOR SHARE, in id order and after the users, the teams a transfer
// involves: the team that owns the board now and the target team. Team deletion and team
// membership changes take a team lock first and the boards after, so the board must be locked
// after the teams here.
func lockTransferTeams(ctx context.Context, tx pgx.Tx, current, target boardOwner) error {
	var teamIDs []string
	for _, id := range []*string{current.TeamID, target.TeamID} {
		if id != nil {
			teamIDs = append(teamIDs, strings.ToLower(*id))
		}
	}
	teamIDs = sortedUnique(teamIDs...)
	if len(teamIDs) == 0 {
		return nil
	}
	tag, err := tx.Exec(ctx, `SELECT 1 FROM teams WHERE id = ANY($1::uuid[]) ORDER BY id FOR SHARE`, teamIDs)
	if err == nil && int(tag.RowsAffected()) != len(teamIDs) {
		return errNotFound
	}
	return err
}

// transferBoardOwnership makes target the owner and returns the previous one. The previous
// owner stays as an editor, so that a transfer does not lock out the person who made the board;
// the new owner needs no member row of their own. Call it with the teams (lockTransferTeams, which
// returns expected) and then the board locked: if the owner is not the one the teams were locked
// for, the transfer fails with 409.
func transferBoardOwnership(ctx context.Context, tx pgx.Tx, boardID string, target, expected boardOwner) (boardOwner, error) {
	var from boardOwner
	err := tx.QueryRow(ctx, `SELECT owner_user_id, owner_team_id FROM boards WHERE id = $1`, boardID).Scan(&from.UserID, &from.TeamID)
	if err != nil {
		return from, err
	}
	if !from.equals(expected) {
		return from, errOwnerChanged
	}
	if from.equals(target) {
		return from, nil
	}
	_, err = tx.Exec(ctx, `UPDATE boards SET owner_user_id = $2, owner_team_id = $3 WHERE id = $1`, boardID, target.UserID, target.TeamID)
	if err != nil {
		return from, err
	}
	// The board's photo must stay usable: it moves into the new owner's library.
	if err := movePhotoToOwner(ctx, tx, boardID, target); err != nil {
		return from, err
	}
	if target.UserID != nil {
		_, err = tx.Exec(ctx, `DELETE FROM board_members WHERE board_id = $1 AND user_id = $2`, boardID, target.UserID)
	} else {
		_, err = tx.Exec(ctx, `DELETE FROM board_member_teams WHERE board_id = $1 AND team_id = $2`, boardID, target.TeamID)
	}
	if err != nil {
		return from, err
	}
	if from.UserID != nil {
		_, err = tx.Exec(ctx,
			`INSERT INTO board_members (board_id, user_id, role) VALUES ($1, $2, 'editor')
			 ON CONFLICT (board_id, user_id) DO UPDATE SET role = 'editor'`, boardID, from.UserID)
	} else {
		_, err = tx.Exec(ctx,
			`INSERT INTO board_member_teams (board_id, team_id, role) VALUES ($1, $2, 'editor')
			 ON CONFLICT (board_id, team_id) DO UPDATE SET role = 'editor'`, boardID, from.TeamID)
	}
	return from, err
}

// notifyBoardAccessChanged tells everybody who has the board open, and the chat streams, that
// who may do what on the board has changed.
func notifyBoardAccessChanged(r *http.Request, tx pgx.Tx, boardID string) error {
	if err := notify(r, tx, event{BoardID: boardID, Type: "board.updated"}); err != nil {
		return err
	}
	if err := notify(r, tx, event{BoardID: boardID, Type: "members.changed"}); err != nil {
		return err
	}
	return notifyChannelsChanged(r, tx, "")
}
