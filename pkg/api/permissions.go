package api

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// boardRole is a user's effective role on a board; higher values include the lower ones.
type boardRole int

const (
	roleNone boardRole = iota
	roleObserver
	roleMember
	roleAdmin
)

var boardRoleNames = map[boardRole]string{roleObserver: "observer", roleMember: "member", roleAdmin: "admin"}

func (r boardRole) String() string { return boardRoleNames[r] }

func parseBoardRole(name string) boardRole {
	for role, roleName := range boardRoleNames {
		if roleName == name {
			return role
		}
	}
	return roleNone
}

// rowQuerier is satisfied by both the pool and a transaction.
type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// boardRoleOf computes the effective role (see docs/design.md, Permissions). userID is empty
// for logged-out visitors.
func boardRoleOf(ctx context.Context, db rowQuerier, userID, boardID string) (boardRole, error) {
	var userParam *string
	if userID != "" {
		userParam = &userID
	}
	var visibility, boardMemberRole, teamMemberRole string
	err := db.QueryRow(ctx,
		`SELECT b.visibility, coalesce(bm.role, ''), coalesce(tm.role, '')
		 FROM boards b
		 LEFT JOIN board_members bm ON bm.board_id = b.id AND bm.user_id = $2::uuid
		 LEFT JOIN team_members tm ON tm.team_id = b.team_id AND tm.user_id = $2::uuid
		 WHERE b.id = $1`, boardID, userParam).Scan(&visibility, &boardMemberRole, &teamMemberRole)
	if errors.Is(err, pgx.ErrNoRows) {
		return roleNone, nil
	}
	if err != nil {
		return roleNone, err
	}
	return effectiveBoardRole(visibility, boardMemberRole, teamMemberRole), nil
}

// effectiveBoardRole is the highest role the board row, the team and the visibility give.
func effectiveBoardRole(visibility, boardMemberRole, teamMemberRole string) boardRole {
	role := parseBoardRole(boardMemberRole)
	if visibility == "team" && teamMemberRole != "" {
		role = max(role, teamRoleOnBoard(teamMemberRole))
	}
	if visibility == "public" {
		role = max(role, roleObserver)
	}
	return role
}

// teamRoleOnBoard is what a team member may do on the team's boards that are visible to the team.
func teamRoleOnBoard(teamRole string) boardRole {
	if teamRole == teamRoleOwner || teamRole == teamRoleAdmin {
		return roleAdmin
	}
	return roleMember
}

// requireBoardRole fails unless me has at least minRole on the board. Users without any access
// get a 404 so that board ids do not leak; logged-out visitors are asked to log in.
func (s *Server) requireBoardRole(ctx context.Context, me *user, boardID string, minRole boardRole) (boardRole, error) {
	userID := ""
	if me != nil {
		userID = me.ID
	}
	role, err := boardRoleOf(ctx, s.db, userID, boardID)
	if err != nil {
		return roleNone, err
	}
	switch {
	case role >= minRole && role != roleNone:
		return role, nil
	case me == nil:
		return roleNone, errUnauthorized
	case role == roleNone:
		return roleNone, errNotFound
	default:
		return roleNone, errForbidden
	}
}

// objectKind names the kinds of child objects that requireRoleFor can resolve to a board.
// It is not a string, so that a typo cannot compile into a query-less lookup.
type objectKind int

const (
	kindList objectKind = iota
	kindCard
	kindLabel
	kindChecklist
	kindItem
	kindComment
	kindAttachment
)

// boardIDQueries finds the board a child object belongs to, indexed by objectKind.
var boardIDQueries = [...]string{
	kindList:      `SELECT board_id FROM lists WHERE id = $1`,
	kindCard:      `SELECT board_id FROM cards WHERE id = $1`,
	kindLabel:     `SELECT board_id FROM labels WHERE id = $1`,
	kindChecklist: `SELECT c.board_id FROM checklists cl JOIN cards c ON c.id = cl.card_id WHERE cl.id = $1`,
	kindItem: `SELECT c.board_id FROM checklist_items ci
	           JOIN checklists cl ON cl.id = ci.checklist_id JOIN cards c ON c.id = cl.card_id WHERE ci.id = $1`,
	kindComment:    `SELECT c.board_id FROM comments co JOIN cards c ON c.id = co.card_id WHERE co.id = $1`,
	kindAttachment: `SELECT board_id FROM attachments WHERE id = $1`,
}

// requireRoleFor is requireBoardRole for the board that owns the list, card, label, checklist,
// item, comment or attachment with the given id. It returns that board's id.
func (s *Server) requireRoleFor(ctx context.Context, me *user, kind objectKind, objectID string, minRole boardRole) (string, error) {
	var boardID string
	err := s.db.QueryRow(ctx, boardIDQueries[kind], objectID).Scan(&boardID)
	if errors.Is(err, pgx.ErrNoRows) && me == nil {
		// Same answer as for an object on a board that needs a login, so that ids cannot be probed.
		return "", errUnauthorized
	}
	if err != nil {
		return "", err
	}
	if _, err := s.requireBoardRole(ctx, me, boardID, minRole); err != nil {
		return "", err
	}
	return boardID, nil
}
