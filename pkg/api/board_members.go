package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
)

const (
	memberSourceOwner = "owner"
	memberSourceBoard = "board"
	memberSourceTeam  = "team"
)

// boardMembersSQL lists the people with a role on the board $1 (all of them, or only user $2):
// the owner, explicit members, and the members of the owning team and of member teams. The role
// is the effective one, the strongest of all sources; explicit_role is the row the board's
// editors can change, if there is one (it may be weaker than what a team gives).
var boardMembersSQL = `
	SELECT u.id, u.name, u.email, u.avatar_color, ` + avatarURLColumn("u.") + `, u.is_bot, ` + botOwnerColumns("u.", "$3::uuid", true) + `, a.level,
	       CASE WHEN b.owner_user_id = u.id THEN '` + memberSourceOwner + `'
	            WHEN bm.role IS NOT NULL THEN '` + memberSourceBoard + `'
	            ELSE '` + memberSourceTeam + `' END, bm.role
	FROM boards b
	JOIN users u ON u.id = b.owner_user_id
	             OR u.id IN (SELECT user_id FROM board_members WHERE board_id = b.id)
	             OR u.id IN (SELECT user_id FROM team_members WHERE team_id = b.owner_team_id)
	             OR u.id IN (SELECT tm.user_id FROM board_member_teams bt JOIN team_members tm ON tm.team_id = bt.team_id
	                         WHERE bt.board_id = b.id)
	CROSS JOIN LATERAL (SELECT board_access_level(b.id, u.id) AS level) a
	LEFT JOIN board_members bm ON bm.board_id = b.id AND bm.user_id = u.id
	WHERE b.id = $1 AND ($2::uuid IS NULL OR u.id = $2)
	ORDER BY lower(u.name), u.id`

// boardMembers lists the people with a role on the board, or only onlyUserID when given.
func (s *Server) boardMembers(ctx context.Context, boardID string, onlyUserID *string) ([]boardMember, error) {
	rows, err := s.db.Query(ctx, boardMembersSQL, boardID, onlyUserID, viewerOf(ctx))
	if err != nil {
		return nil, err
	}
	members, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (boardMember, error) {
		var m boardMember
		var level boardRole
		err := row.Scan(&m.UserID, &m.Name, &m.Email, &m.AvatarColor, &m.AvatarURL, &m.IsBot, &m.BotOwnerKind, &m.BotOwner, &level, &m.Source, &m.ExplicitRole)
		m.Role = level.String()
		return m, err
	})
	if members == nil {
		members = []boardMember{}
	}
	if err != nil {
		return nil, err
	}
	err = attachBotBadges(ctx, s, viewerOf(ctx), members, func(m *boardMember) (string, **botBadge) {
		return m.UserID, &m.Bot
	})
	return members, err
}

// boardTeams lists the teams that own the board or are members of it.
func (s *Server) boardTeams(ctx context.Context, boardID string) ([]boardTeam, error) {
	rows, err := s.db.Query(ctx,
		`SELECT id, name, role, source FROM (
		   SELECT t.id, t.name, 'editor' AS role, '`+memberSourceOwner+`' AS source
		   FROM boards b JOIN teams t ON t.id = b.owner_team_id WHERE b.id = $1
		   UNION ALL
		   SELECT t.id, t.name, bt.role, '`+memberSourceBoard+`'
		   FROM board_member_teams bt JOIN teams t ON t.id = bt.team_id WHERE bt.board_id = $1) teams
		 ORDER BY source DESC, lower(name), id`, boardID)
	if err != nil {
		return nil, err
	}
	teams, err := pgx.CollectRows(rows, pgx.RowToStructByPos[boardTeam])
	if teams == nil {
		teams = []boardTeam{}
	}
	return teams, err
}

// notifyMembersChanged tells the viewers of the board that its members changed, and the chat
// streams of userID (everybody's, when empty) that their channels may have.
func notifyMembersChanged(r *http.Request, tx pgx.Tx, boardID, userID string) error {
	if err := notify(r, tx, event{BoardID: boardID, Type: "members.changed"}); err != nil {
		return err
	}
	return notifyChannelsChanged(r, tx, userID)
}

func (s *Server) addBoardMember(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.requireBoardRole(r.Context(), me, boardID, roleEditor); err != nil {
		return err
	}
	var body memberRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if parseMemberRole(body.Role) == roleNone {
		return badRequest("role must be editor or viewer")
	}
	userID, err := s.resolveUser(r.Context(), body)
	if err != nil {
		return err
	}
	err = s.inBoardTxWithLocks(r.Context(), boardID, userLocks{me.ID: lockKeyShare, userID: lockShare}, func(tx pgx.Tx) error {
		if err := refuseRetiredBot(r.Context(), tx, userID); err != nil {
			return err
		}
		if err := requireNotOwner(r.Context(), tx, boardID, userID); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `INSERT INTO board_members (board_id, user_id, role) VALUES ($1, $2, $3)`,
			boardID, userID, body.Role); err != nil {
			return err
		}
		err := recordActivity(r.Context(), tx, activityEntry{
			BoardID: &boardID, ActorID: me.ID, Kind: "board_member_added",
			Data: map[string]any{"user_id": userID, "role": body.Role}, Direct: []string{userID},
		})
		if err != nil {
			return err
		}
		err = recordAudit(r.Context(), tx, auditEntry{
			Kind: auditBoardMemberAdded, TargetType: auditTargetBoard, TargetID: boardID,
			Details: map[string]any{"user_id": userID, "role": body.Role},
		})
		if err != nil {
			return err
		}
		return notifyMembersChanged(r, tx, boardID, userID)
	})
	if err != nil {
		return err
	}
	return s.writeBoardMember(w, http.StatusCreated, r, boardID, userID)
}

type patchBoardMemberRequest struct {
	Role string `json:"role" enum:"editor,viewer"`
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
	if _, err := s.requireBoardRole(r.Context(), me, boardID, roleEditor); err != nil {
		return err
	}
	var body patchBoardMemberRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if parseMemberRole(body.Role) == roleNone {
		return badRequest("role must be editor or viewer")
	}
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		if err := lockBoard(r.Context(), tx, boardID); err != nil {
			return err
		}
		if err := requireNotOwner(r.Context(), tx, boardID, targetID); err != nil {
			return err
		}
		var wasRole string
		err := tx.QueryRow(r.Context(), `SELECT role FROM board_members WHERE board_id = $1 AND user_id = $2`, boardID, targetID).Scan(&wasRole)
		if err != nil {
			return err // no row is a 404
		}
		if _, err := tx.Exec(r.Context(), `UPDATE board_members SET role = $3 WHERE board_id = $1 AND user_id = $2`,
			boardID, targetID, body.Role); err != nil {
			return err
		}
		err = recordAudit(r.Context(), tx, auditEntry{
			Kind: auditBoardMemberRole, TargetType: auditTargetBoard, TargetID: boardID,
			Details: map[string]any{"user_id": targetID, "role": auditChange(wasRole, body.Role)},
		})
		if err != nil {
			return err
		}
		return notifyMembersChanged(r, tx, boardID, targetID)
	})
	if err != nil {
		return err
	}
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
	minRole := roleEditor
	if targetID == me.ID {
		minRole = roleViewer
	}
	if _, err := s.requireBoardRole(r.Context(), me, boardID, minRole); err != nil {
		return err
	}
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		if err := lockBoard(r.Context(), tx, boardID); err != nil {
			return err
		}
		if err := requireNotOwner(r.Context(), tx, boardID, targetID); err != nil {
			return err
		}
		var wasRole string
		err := tx.QueryRow(r.Context(), `DELETE FROM board_members WHERE board_id = $1 AND user_id = $2 RETURNING role`, boardID, targetID).Scan(&wasRole)
		if err != nil {
			return err // no row is a 404
		}
		err = recordAudit(r.Context(), tx, auditEntry{
			Kind: auditBoardMemberRemoved, TargetType: auditTargetBoard, TargetID: boardID,
			Details: map[string]any{"user_id": targetID, "role": wasRole},
		})
		if err != nil {
			return err
		}
		if err := dropWatchesWithoutMembership(r.Context(), tx, `b.id = $1`, boardID); err != nil {
			return err
		}
		return notifyMembersChanged(r, tx, boardID, targetID)
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// memberTeamRequest names the team to add to a board.
type memberTeamRequest struct {
	TeamID string `json:"team_id" doc:"A team the caller is in."`
	Role   string `json:"role" enum:"editor,viewer"`
}

type patchBoardTeamRequest struct {
	Role string `json:"role" enum:"editor,viewer"`
}

// addBoardTeam makes all people of a team members of the board. The editor needs to be in that
// team themselves, so that nobody can pull a team they know nothing about onto a board.
func (s *Server) addBoardTeam(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.requireBoardRole(r.Context(), me, boardID, roleEditor); err != nil {
		return err
	}
	var body memberTeamRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if parseMemberRole(body.Role) == roleNone {
		return badRequest("role must be editor or viewer")
	}
	teamID, err := parseID(body.TeamID)
	if err != nil {
		return badRequest("team_id is not a team id")
	}
	if _, err := s.requireTeamRole(r.Context(), me, teamID, teamRoleMember); err != nil {
		return err
	}
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		if err := lockTeam(r.Context(), tx, teamID); err != nil {
			return err
		}
		if _, err := requireTeamRoleIn(r.Context(), tx, me, teamID, teamRoleMember); err != nil {
			return err
		}
		if err := lockBoard(r.Context(), tx, boardID); err != nil {
			return err
		}
		var ownsBoard bool
		err := tx.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM boards WHERE id = $1 AND owner_team_id = $2)`, boardID, teamID).Scan(&ownsBoard)
		if err != nil {
			return err
		}
		if ownsBoard {
			return newError(http.StatusConflict, "the team owns the board")
		}
		_, err = tx.Exec(r.Context(), `INSERT INTO board_member_teams (board_id, team_id, role) VALUES ($1, $2, $3)`, boardID, teamID, body.Role)
		if err != nil {
			return err
		}
		err = recordAudit(r.Context(), tx, auditEntry{
			Kind: auditBoardTeamAdded, TargetType: auditTargetBoard, TargetID: boardID,
			Details: map[string]any{"team_id": teamID, "role": body.Role},
		})
		if err != nil {
			return err
		}
		return notifyMembersChanged(r, tx, boardID, "")
	})
	if err != nil {
		return err
	}
	return s.writeBoardTeam(w, http.StatusCreated, r, boardID, teamID)
}

func (s *Server) patchBoardTeam(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	teamID, err := pathID(r, "teamId")
	if err != nil {
		return err
	}
	if _, err := s.requireBoardRole(r.Context(), me, boardID, roleEditor); err != nil {
		return err
	}
	var body patchBoardTeamRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if parseMemberRole(body.Role) == roleNone {
		return badRequest("role must be editor or viewer")
	}
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		if err := lockBoard(r.Context(), tx, boardID); err != nil {
			return err
		}
		var wasRole string
		err := tx.QueryRow(r.Context(), `SELECT role FROM board_member_teams WHERE board_id = $1 AND team_id = $2`, boardID, teamID).Scan(&wasRole)
		if err != nil {
			return err // no row is a 404
		}
		if _, err := tx.Exec(r.Context(), `UPDATE board_member_teams SET role = $3 WHERE board_id = $1 AND team_id = $2`, boardID, teamID, body.Role); err != nil {
			return err
		}
		err = recordAudit(r.Context(), tx, auditEntry{
			Kind: auditBoardTeamRole, TargetType: auditTargetBoard, TargetID: boardID,
			Details: map[string]any{"team_id": teamID, "role": auditChange(wasRole, body.Role)},
		})
		if err != nil {
			return err
		}
		return notifyMembersChanged(r, tx, boardID, "")
	})
	if err != nil {
		return err
	}
	return s.writeBoardTeam(w, http.StatusOK, r, boardID, teamID)
}

// deleteBoardTeam removes a member team. Its people lose their access unless they have it by
// another way, and stop watching.
func (s *Server) deleteBoardTeam(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	teamID, err := pathID(r, "teamId")
	if err != nil {
		return err
	}
	if _, err := s.requireBoardRole(r.Context(), me, boardID, roleEditor); err != nil {
		return err
	}
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		if err := lockBoard(r.Context(), tx, boardID); err != nil {
			return err
		}
		var wasRole string
		err := tx.QueryRow(r.Context(), `DELETE FROM board_member_teams WHERE board_id = $1 AND team_id = $2 RETURNING role`, boardID, teamID).Scan(&wasRole)
		if err != nil {
			return err // no row is a 404
		}
		err = recordAudit(r.Context(), tx, auditEntry{
			Kind: auditBoardTeamRemoved, TargetType: auditTargetBoard, TargetID: boardID,
			Details: map[string]any{"team_id": teamID, "role": wasRole},
		})
		if err != nil {
			return err
		}
		if err := dropWatchesWithoutMembership(r.Context(), tx, `b.id = $1`, boardID); err != nil {
			return err
		}
		return notifyMembersChanged(r, tx, boardID, "")
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) writeBoardTeam(w http.ResponseWriter, status int, r *http.Request, boardID, teamID string) error {
	teams, err := s.boardTeams(r.Context(), boardID)
	if err != nil {
		return err
	}
	for _, t := range teams {
		if strings.EqualFold(t.TeamID, teamID) {
			writeJSON(w, status, t)
			return nil
		}
	}
	return errNotFound
}

// errIsOwner answers a change to the owning account, who is a member that cannot be added to,
// changed in or removed from the member list: only a transfer replaces the owner.
var errIsOwner = newError(http.StatusConflict, "the owner of the board cannot be changed here")

// requireNotOwner fails when userID owns the board as an account. Call it after lockBoard.
func requireNotOwner(ctx context.Context, tx pgx.Tx, boardID, userID string) error {
	var isOwner bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM boards WHERE id = $1 AND owner_user_id = $2)`, boardID, userID).Scan(&isOwner)
	if err != nil {
		return err
	}
	if isOwner {
		return errIsOwner
	}
	return nil
}

func (s *Server) writeBoardMember(w http.ResponseWriter, status int, r *http.Request, boardID, userID string) error {
	members, err := s.boardMembers(r.Context(), boardID, &userID)
	if err != nil {
		return err
	}
	if len(members) == 0 {
		return errNotFound
	}
	writeJSON(w, status, members[0])
	return nil
}
