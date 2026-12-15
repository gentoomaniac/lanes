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
	var body struct {
		UserID string `json:"user_id"`
		Email  string `json:"email"`
		TeamID string `json:"team_id"`
	}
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
		if err := lockBoardOwnerTarget(r.Context(), tx, target); err != nil {
			return err
		}
		if err := lockBoard(r.Context(), tx, boardID); err != nil {
			return err
		}
		if err := recheckBoardRole(r.Context(), tx, me, boardID, roleOwner); err != nil {
			return err
		}
		from, err := transferBoardOwnership(r.Context(), tx, boardID, target)
		if err != nil {
			return err
		}
		entry := activityEntry{
			BoardID: &boardID, ActorID: me.ID, Kind: "board_transferred",
			Data: map[string]any{"from": from, "to": target},
		}
		if target.UserID != nil {
			entry.Direct = []string{*target.UserID}
		}
		return recordActivity(r.Context(), tx, entry)
	})
	if err != nil {
		return err
	}
	s.notifyBoardAccessChanged(r, boardID)
	updated, err := s.loadBoard(r.Context(), me.ID, boardID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, updated)
	return nil
}

// lockBoardOwnerTarget locks the new owner before the board (lock order: user, team, board):
// an account must be active and stay so until the commit, a team must still exist.
func lockBoardOwnerTarget(ctx context.Context, tx pgx.Tx, target boardOwner) error {
	if target.TeamID != nil {
		return lockTeam(ctx, tx, *target.TeamID)
	}
	var isActive bool
	err := tx.QueryRow(ctx, `SELECT NOT deactivated FROM users WHERE id = $1 FOR SHARE`, *target.UserID).Scan(&isActive)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !isActive) {
		return badRequest("the owner must be an active user")
	}
	return err
}

// transferBoardOwnership makes target the owner and returns the previous one. The previous
// owner stays as an editor, so that a transfer does not lock out the person who made the board;
// the new owner needs no member row of their own. Call it with the board locked.
func transferBoardOwnership(ctx context.Context, tx pgx.Tx, boardID string, target boardOwner) (boardOwner, error) {
	var from boardOwner
	err := tx.QueryRow(ctx, `SELECT owner_user_id, owner_team_id FROM boards WHERE id = $1`, boardID).Scan(&from.UserID, &from.TeamID)
	if err != nil {
		return from, err
	}
	if from.equals(target) {
		return from, nil
	}
	_, err = tx.Exec(ctx, `UPDATE boards SET owner_user_id = $2, owner_team_id = $3 WHERE id = $1`, boardID, target.UserID, target.TeamID)
	if err != nil {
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
func (s *Server) notifyBoardAccessChanged(r *http.Request, boardID string) {
	s.notify(r, event{BoardID: boardID, Type: "board.updated"})
	s.notify(r, event{BoardID: boardID, Type: "members.changed"})
	s.notifyChannelsChanged(r, "")
}
