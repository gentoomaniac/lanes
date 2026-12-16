package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"

	"github.com/jackc/pgx/v5"
)

// boardRole is a user's effective role on a board; higher values include the lower ones. The
// numbers are those of board_access_level in the migration, which decides the role in SQL.
type boardRole int

const (
	roleNone boardRole = iota
	// roleReader reads an instance or world board without being a member of it.
	roleReader
	// roleViewer is a member who only reads.
	roleViewer
	roleEditor
	// roleOwner is an editor who also deletes the board, changes its visibility and transfers it.
	roleOwner
)

var boardRoleNames = map[boardRole]string{
	roleReader: "reader", roleViewer: "viewer", roleEditor: "editor", roleOwner: "owner",
}

func (r boardRole) String() string { return boardRoleNames[r] }

// parseMemberRole reads the role a member is added with: only editor and viewer can be given.
func parseMemberRole(name string) boardRole {
	switch name {
	case roleEditor.String():
		return roleEditor
	case roleViewer.String():
		return roleViewer
	}
	return roleNone
}

// errOwnerOnly is what an editor gets for what only the board's owner may do.
var errOwnerOnly = newError(http.StatusForbidden, "Only the board owner can change this")

// rowQuerier is satisfied by both the pool and a transaction.
type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// boardRoleOf is the effective role of the user on the board (see "Board ownership and access" in
// docs/design.md). userID is empty for logged-out visitors; an unknown board gives roleNone.
func boardRoleOf(ctx context.Context, db rowQuerier, userID, boardID string) (boardRole, error) {
	var userParam *string
	if userID != "" {
		userParam = &userID
	}
	var level int
	err := db.QueryRow(ctx, `SELECT board_access_level($1, $2)`, boardID, userParam).Scan(&level)
	return boardRole(level), err
}

// boardRoleAtLeastSQL is a condition that holds when the user has at least minRole on the
// board; board and user are SQL expressions (for example "b.id" and "$1::uuid").
func boardRoleAtLeastSQL(board, user string, minRole boardRole) string {
	return fmt.Sprintf("board_access_level(%s, %s) >= %d", board, user, minRole)
}

// boardRoleBelowSQL is the negation of boardRoleAtLeastSQL.
func boardRoleBelowSQL(board, user string, minRole boardRole) string {
	return fmt.Sprintf("board_access_level(%s, %s) < %d", board, user, minRole)
}

// isMemberOfBoard holds for the boards b of which the user $1 is a member: owner, editor or
// viewer, also through a team. Reading an instance or world board does not make a member.
var isMemberOfBoard = boardRoleAtLeastSQL("b.id", "$1::uuid", roleViewer)

// accessLog remembers, for one request, the access that requireBoardRole granted. The grant is made before the request body or an upload is read, so a mutation checks
// it again inside its transaction (see recheckAccess): an editor who was demoted or removed
// meanwhile cannot finish what they started.
type accessLog struct {
	mu     sync.Mutex
	checks []accessCheck
}

type accessCheck struct {
	userID, boardID string
	minRole         boardRole
}

type accessLogKey struct{}

func withAccessLog(ctx context.Context) context.Context {
	return context.WithValue(ctx, accessLogKey{}, &accessLog{})
}

func recordAccess(ctx context.Context, check accessCheck) {
	if log, ok := ctx.Value(accessLogKey{}).(*accessLog); ok {
		log.mu.Lock()
		defer log.mu.Unlock()
		log.checks = append(log.checks, check)
	}
}

// recheckAuthentication repeats in the transaction what authenticate checked before the body was
// read: the account is still active and an API token still valid. runTx holds the account's row
// FOR SHARE and the token row is locked here, so a disabled bot, a deactivated person or a revoked
// token cannot slip through a request that was already on its way: the change that ends the
// credential either waits for us or comes first.
func recheckAuthentication(ctx context.Context, tx pgx.Tx) error {
	auth := authOf(ctx)
	if auth.user == nil {
		return nil
	}
	var isActive bool
	err := tx.QueryRow(ctx, `SELECT NOT deactivated FROM users WHERE id = $1`, auth.user.ID).Scan(&isActive)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !isActive) {
		return errUnauthorized
	}
	if err != nil || !auth.usesToken() {
		return err
	}
	var tokenID string
	err = tx.QueryRow(ctx,
		`SELECT id FROM api_tokens WHERE id = $1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now()) FOR SHARE`,
		auth.tokenID).Scan(&tokenID)
	if errors.Is(err, pgx.ErrNoRows) {
		return errUnauthorized
	}
	return err
}

// recheckAccess repeats the write access the request was granted on the board (every board when
// boardID is empty) in the transaction: 403 or 404 when it is gone.
func recheckAccess(ctx context.Context, tx pgx.Tx, boardID string) error {
	log, ok := ctx.Value(accessLogKey{}).(*accessLog)
	if !ok {
		return nil
	}
	log.mu.Lock()
	checks := slices.Clone(log.checks)
	log.mu.Unlock()
	for _, check := range checks {
		if boardID != "" && check.boardID != boardID {
			continue
		}
		role, err := boardRoleOf(ctx, tx, check.userID, check.boardID)
		switch {
		case err != nil:
			return err
		case role == roleNone:
			return errNotFound
		case role < check.minRole && check.minRole == roleOwner:
			return errOwnerOnly
		case role < check.minRole:
			return errForbidden
		}
	}
	return nil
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
		recordAccess(ctx, accessCheck{userID: userID, boardID: boardID, minRole: minRole})
		return role, nil
	case me == nil:
		return roleNone, errUnauthorized
	case role == roleNone:
		return roleNone, errNotFound
	case minRole == roleOwner:
		return roleNone, errOwnerOnly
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
