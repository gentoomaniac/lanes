package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// mergeMembers adds the team members that have no explicit board row, with the role their
// team role gives them on the board.
func mergeMembers(explicit, fromTeam []boardMember) []boardMember {
	hasRole := make(map[string]bool, len(explicit))
	for _, m := range explicit {
		hasRole[m.UserID] = true
	}
	for _, m := range fromTeam {
		if !hasRole[m.UserID] {
			m.Role = teamRoleOnBoard(m.Role).String()
			m.Source = memberSourceTeam
			explicit = append(explicit, m)
		}
	}
	return explicit
}

func sortMembersByName(members []boardMember) {
	slices.SortFunc(members, func(a, b boardMember) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
}

func (s *Server) addBoardMember(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.requireBoardRole(r.Context(), me, boardID, roleAdmin); err != nil {
		return err
	}
	var body memberRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if parseBoardRole(body.Role) == roleNone {
		return badRequest("role must be admin, member or observer")
	}
	userID, err := s.resolveUser(r.Context(), body)
	if err != nil {
		return err
	}
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `INSERT INTO board_members (board_id, user_id, role) VALUES ($1, $2, $3)`,
			boardID, userID, body.Role); err != nil {
			return err
		}
		return recordActivity(r.Context(), tx, activityEntry{
			BoardID: &boardID, ActorID: me.ID, Kind: "board_member_added",
			Data: map[string]any{"user_id": userID, "role": body.Role}, Direct: []string{userID},
		})
	})
	if err != nil {
		return err
	}
	s.notify(r, event{BoardID: boardID, Type: "members.changed"})
	s.notifyChannelsChanged(r, userID)
	return s.writeBoardMember(w, http.StatusCreated, r, boardID, userID)
}

type patchBoardMemberRequest struct {
	Role string `json:"role" enum:"observer,member,admin"`
}

func (s *Server) patchBoardMember(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	targetID, err := pathID(r, "userId")
	if err != nil {
		return err
	}
	if _, err := s.requireBoardRole(r.Context(), me, boardID, roleAdmin); err != nil {
		return err
	}
	var body patchBoardMemberRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if parseBoardRole(body.Role) == roleNone {
		return badRequest("role must be admin, member or observer")
	}
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		if err := lockBoard(r.Context(), tx, boardID); err != nil {
			return err
		}
		if err := recheckBoardRole(r.Context(), tx, me, boardID, roleAdmin); err != nil {
			return err
		}
		if body.Role != roleAdmin.String() {
			if err := requireAnotherBoardAdmin(r.Context(), tx, boardID, targetID); err != nil {
				return err
			}
		}
		tag, err := tx.Exec(r.Context(), `UPDATE board_members SET role = $3 WHERE board_id = $1 AND user_id = $2`,
			boardID, targetID, body.Role)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errNotFound
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.notify(r, event{BoardID: boardID, Type: "members.changed"})
	s.notifyChannelsChanged(r, targetID)
	return s.writeBoardMember(w, http.StatusOK, r, boardID, targetID)
}

// deleteBoardMember removes a member; members may remove themselves (leave the board).
func (s *Server) deleteBoardMember(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	targetID, err := pathID(r, "userId")
	if err != nil {
		return err
	}
	minRole := roleAdmin
	if targetID == me.ID {
		minRole = roleObserver
	}
	if _, err := s.requireBoardRole(r.Context(), me, boardID, minRole); err != nil {
		return err
	}
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		if err := lockBoard(r.Context(), tx, boardID); err != nil {
			return err
		}
		if err := recheckBoardRole(r.Context(), tx, me, boardID, minRole); err != nil {
			return err
		}
		if err := requireAnotherBoardAdmin(r.Context(), tx, boardID, targetID); err != nil {
			return err
		}
		tag, err := tx.Exec(r.Context(), `DELETE FROM board_members WHERE board_id = $1 AND user_id = $2`, boardID, targetID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errNotFound
		}
		return dropWatchesWithoutMembership(r.Context(), tx, `b.id = $1`, boardID)
	})
	if err != nil {
		return err
	}
	s.notify(r, event{BoardID: boardID, Type: "members.changed"})
	s.notifyChannelsChanged(r, targetID)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// recheckBoardRole repeats the access check under the board lock: the check before the
// transaction may be stale if the actor was demoted in the meantime.
func recheckBoardRole(ctx context.Context, tx pgx.Tx, me *user, boardID string, minRole boardRole) error {
	role, err := boardRoleOf(ctx, tx, me.ID, boardID)
	if err != nil {
		return err
	}
	if role < minRole {
		return errForbidden
	}
	return nil
}

// requireAnotherBoardAdmin stops the last explicit admin from being demoted or removed.
// Call it after lockBoard, so that two changes cannot both see the other admin.
func requireAnotherBoardAdmin(ctx context.Context, tx pgx.Tx, boardID, changingUserID string) error {
	var otherAdmins int
	var changingIsAdmin bool
	err := tx.QueryRow(ctx,
		`SELECT count(*) FILTER (WHERE role = 'admin' AND user_id <> $2),
		        coalesce(bool_or(role = 'admin' AND user_id = $2), false)
		 FROM board_members WHERE board_id = $1`, boardID, changingUserID).Scan(&otherAdmins, &changingIsAdmin)
	if err != nil {
		return err
	}
	if changingIsAdmin && otherAdmins == 0 {
		return newError(http.StatusConflict, "the board needs at least one admin")
	}
	return nil
}

func (s *Server) writeBoardMember(w http.ResponseWriter, status int, r *http.Request, boardID, userID string) error {
	var m boardMember
	err := s.db.QueryRow(r.Context(),
		`SELECT u.id, u.name, u.email, u.avatar_color, bm.role
		 FROM board_members bm JOIN users u ON u.id = bm.user_id
		 WHERE bm.board_id = $1 AND bm.user_id = $2`, boardID, userID).
		Scan(&m.UserID, &m.Name, &m.Email, &m.AvatarColor, &m.Role)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	m.Source = memberSourceBoard
	writeJSON(w, status, m)
	return nil
}
