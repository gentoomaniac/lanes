package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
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

// querier is satisfied by both the pool and a transaction. A read that takes it runs on either: in
// the transaction of a mutation, to answer from what it committed, or on the pool.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// boardRoleOf is the effective role of the user on the board (see "Board ownership and access" in
// docs/design.md). userID is empty for logged-out visitors; an unknown board gives roleNone.
func boardRoleOf(ctx context.Context, db querier, userID, boardID string) (boardRole, error) {
	var userParam *string
	if userID != "" {
		userParam = &userID
	}
	var level int
	err := db.QueryRow(ctx, `SELECT board_access_level($1, $2)`, boardID, userParam).Scan(&level)
	return boardRole(level), err
}

// inboxRoleOf is the role the door of a personal inbox gives: editor to the owner of an inbox
// board, none to everybody else and for every other board (see "Personal inbox" in
// docs/design.md). boardRoleOf stays closed for an inbox; only the handlers of a card that make
// sense on a private card ask this as well, through boardOrInboxRoleOf.
func inboxRoleOf(ctx context.Context, db querier, userID, boardID string) (boardRole, error) {
	var userParam *string
	if userID != "" {
		userParam = &userID
	}
	var level int
	err := db.QueryRow(ctx, `SELECT inbox_access_level($1, $2)`, boardID, userParam).Scan(&level)
	return boardRole(level), err
}

// boardOrInboxRoleOf is the larger of the two answers: what the user may do on the board, or at
// the door of the inbox it is. A handler that uses the door takes the role from here (or from
// the require functions that return it) and makes no access decision of its own.
func boardOrInboxRoleOf(ctx context.Context, db querier, userID, boardID string) (boardRole, error) {
	role, err := boardRoleOf(ctx, db, userID, boardID)
	if err != nil {
		return roleNone, err
	}
	doorRole, err := inboxRoleOf(ctx, db, userID, boardID)
	return max(role, doorRole), err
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
// viewer, also through a team. Reading an instance or world board does not make a member. It
// starts from the boards of the user (accessible_boards) instead of asking every board, so it is
// the form for a list of boards; for one board, or a few ids, isMemberOfOneBoard does not build
// the whole set.
var isMemberOfBoard = "b.id IN (SELECT board_id FROM accessible_boards($1::uuid, " + strconv.Itoa(int(roleViewer)) + "))"

// isMemberOfOneBoard is isMemberOfBoard asked of the board b alone.
var isMemberOfOneBoard = boardRoleAtLeastSQL("b.id", "$1::uuid", roleViewer)

// accessLog remembers, for one request, the access that requireBoardRole granted. The grant is made before the request body or an upload is read, so a mutation checks
// it again inside its transaction (see recheckAccess): an editor who was demoted or removed
// meanwhile cannot finish what they started.
type accessLog struct {
	mu      sync.Mutex
	checks  []accessCheck
	objects []objectBoard
}

// objectBoard is an object (a card, a comment, ...) and the board the request was admitted on
// because of it. The object may move to another board before the transaction has its locks, and
// the access granted on the first board says nothing about the second.
type objectBoard struct {
	kind              objectKind
	objectID, boardID string
}

type accessCheck struct {
	userID, boardID string
	minRole         boardRole
	// atDoor says the grant counted the door of an inbox, so the recheck asks the same pair.
	atDoor bool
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

func recordObjectBoard(ctx context.Context, object objectBoard) {
	if log, ok := ctx.Value(accessLogKey{}).(*accessLog); ok {
		log.mu.Lock()
		defer log.mu.Unlock()
		log.objects = append(log.objects, object)
	}
}

// errObjectMoved is what a request gets whose object changed boards between the access check
// and the locks of its transaction: the check was made for the other board. The words are the
// same for every caller and name no board: whoever lost the card may not learn where it went.
var errObjectMoved = newError(http.StatusConflict, "this card is no longer on this board")

// pause runs the hook of a test (nil in production) at the point a handler passed its access
// check and has not yet read or locked anything, which is where a card can move under it. It runs
// before the handler takes any board lock, so what it does cannot deadlock with the request.
func (s *Server) pause(ctx context.Context) {
	if s.afterAccessCheck != nil {
		s.afterAccessCheck(ctx)
	}
}

// readCardOnBoard runs a card read for a caller whose access was checked for the board: it is
// one snapshot (a read-only REPEATABLE READ transaction), and a card that is not on the board in
// it is a 404, the answer for a card the reader may not read, also for a reader of both boards,
// whose next request finds it at its new address. The check and the load are separate statements,
// and a card that moves to a board the reader cannot read, even one that moves there and back
// while the load runs, must not show that board's title, reference or id to a reader of the old
// one: in a snapshot the whole read is of the card as it was on the board.
func (s *Server) readCardOnBoard(ctx context.Context, cardID, boardID string, read func(db querier) error) error {
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // read only
	var isOnBoard bool
	err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM cards WHERE id = $1 AND board_id = $2)`, cardID, boardID).Scan(&isOnBoard)
	if err != nil {
		return err
	}
	if !isOnBoard {
		return errNotFound
	}
	return read(tx)
}

// withoutAuthentication runs a transaction of a route that establishes who someone is (login, a
// password reset, the provider callback) with no actor, whatever cookie the browser carries: the
// recheck would lock a session that is about to end or be replaced, against the lock order (user,
// then session), and refuse the request because an old cookie expired.
func withoutAuthentication(ctx context.Context) context.Context {
	return context.WithValue(ctx, authContextKey{}, authResult{})
}

type sessionWriteKey struct{}

// withSessionWrite marks the transaction of a request that changes its own session row (sudo, a
// password change): recheckAuthentication then locks the session FOR UPDATE at once. Two such
// requests of one session would otherwise both hold FOR SHARE and deadlock upgrading it.
func withSessionWrite(ctx context.Context) context.Context {
	return context.WithValue(ctx, sessionWriteKey{}, true)
}

// recheckAuthentication repeats in the transaction what authenticate checked before the body was
// read: the account is still active and not newly forced to change its password, and the session
// or API token that proved the request is still valid. runTx holds the account's row FOR SHARE
// and the session or token row is locked here, so a disabled bot, a deactivated person, a logout,
// a password reset or a revoked token cannot slip through a request that was already on its way:
// the change that ends the credential either waits for us or comes first.
func recheckAuthentication(ctx context.Context, tx pgx.Tx) error {
	auth := authOf(ctx)
	if auth.user == nil {
		return nil
	}
	var isActive, mustChangePassword bool
	err := tx.QueryRow(ctx, `SELECT NOT deactivated, must_change_password FROM users WHERE id = $1`, auth.user.ID).
		Scan(&isActive, &mustChangePassword)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !isActive) {
		return errUnauthorized
	}
	if err != nil {
		return err
	}
	// authenticate let a user who was due to change the password call only the routes allowed
	// meanwhile; one who became due since has no such route to be on, so every write is refused.
	if mustChangePassword && !auth.user.MustChangePassword {
		return newError(http.StatusForbidden, errPasswordChangeRequired)
	}
	if auth.usesToken() {
		err = tx.QueryRow(ctx,
			`SELECT id FROM api_tokens WHERE id = $1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now()) FOR SHARE`,
			auth.tokenID).Scan(new(string))
	} else {
		lock := "FOR SHARE"
		if isSessionWrite, _ := ctx.Value(sessionWriteKey{}).(bool); isSessionWrite {
			lock = "FOR UPDATE"
		}
		err = tx.QueryRow(ctx,
			`SELECT token_hash FROM sessions WHERE `+secretMatchesRow("$1")+` AND user_id = $2 AND expires_at > now() `+lock,
			auth.sessionSecretHash, auth.user.ID).Scan(new([]byte))
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return errUnauthorized
	}
	return err
}

// recheckAccess repeats the write access the request was granted on the board (every board when
// boardID is empty) in the transaction: 403 or 404 when it is gone, and 409 when the object the
// request was admitted for is on another board by now. The caller holds the board's lock, so an
// object that is still on it cannot leave it before the transaction ends.
func recheckAccess(ctx context.Context, tx pgx.Tx, boardID string) error {
	log, ok := ctx.Value(accessLogKey{}).(*accessLog)
	if !ok {
		return nil
	}
	log.mu.Lock()
	checks := slices.Clone(log.checks)
	objects := slices.Clone(log.objects)
	log.mu.Unlock()
	for _, object := range objects {
		if boardID != "" && object.boardID != boardID {
			continue
		}
		var currentBoardID string
		err := tx.QueryRow(ctx, boardIDQueries[object.kind], object.objectID).Scan(&currentBoardID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return errNotFound
		case err != nil:
			return err
		case currentBoardID != object.boardID:
			return errObjectMoved
		}
	}
	for _, check := range checks {
		if boardID != "" && check.boardID != boardID {
			continue
		}
		roleOf := boardRoleOf
		if check.atDoor {
			roleOf = boardOrInboxRoleOf
		}
		role, err := roleOf(ctx, tx, check.userID, check.boardID)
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
	return s.requireRole(ctx, me, boardID, minRole, false)
}

// requireBoardOrInboxRole is requireBoardRole for the routes of a card that work on the cards of
// a personal inbox too: the owner of an inbox passes as an editor. See "The door" in
// docs/design.md.
func (s *Server) requireBoardOrInboxRole(ctx context.Context, me *user, boardID string, minRole boardRole) (boardRole, error) {
	return s.requireRole(ctx, me, boardID, minRole, true)
}

func (s *Server) requireRole(ctx context.Context, me *user, boardID string, minRole boardRole, atDoor bool) (boardRole, error) {
	userID := ""
	if me != nil {
		userID = me.ID
	}
	roleOf := boardRoleOf
	if atDoor {
		roleOf = boardOrInboxRoleOf
	}
	role, err := roleOf(ctx, s.db, userID, boardID)
	if err != nil {
		return roleNone, err
	}
	if err := accessError(me, role, minRole); err != nil {
		return roleNone, err
	}
	recordAccess(ctx, accessCheck{userID: userID, boardID: boardID, minRole: minRole, atDoor: atDoor})
	return role, nil
}

// accessError is nil when the role is enough, else the answer for the caller: logged-out visitors
// are asked to log in, users without any access get a 404.
func accessError(me *user, role, minRole boardRole) error {
	switch {
	case role >= minRole && role != roleNone:
		return nil
	case me == nil:
		return errUnauthorized
	case role == roleNone:
		return errNotFound
	case minRole == roleOwner:
		return errOwnerOnly
	default:
		return errForbidden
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
	kindRule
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
	kindRule:       `SELECT l.board_id FROM list_automations a JOIN lists l ON l.id = a.list_id WHERE a.id = $1`,
}

// boardOf finds the board of the list, card, label, checklist, item, comment, attachment or
// automation rule with the given id.
func (s *Server) boardOf(ctx context.Context, me *user, kind objectKind, objectID string) (string, error) {
	var boardID string
	err := s.db.QueryRow(ctx, boardIDQueries[kind], objectID).Scan(&boardID)
	if errors.Is(err, pgx.ErrNoRows) && me == nil {
		// Same answer as for an object on a board that needs a login, so that ids cannot be probed.
		return "", errUnauthorized
	}
	return boardID, err
}

// requireRoleFor is requireBoardRole for the board that owns the object with the given id. It
// returns that board's id. It is closed for an inbox, like every board check.
func (s *Server) requireRoleFor(ctx context.Context, me *user, kind objectKind, objectID string, minRole boardRole) (string, error) {
	boardID, err := s.boardOf(ctx, me, kind, objectID)
	if err != nil {
		return "", err
	}
	if _, err := s.requireBoardRole(ctx, me, boardID, minRole); err != nil {
		return "", err
	}
	recordObjectBoard(ctx, objectBoard{kind: kind, objectID: objectID, boardID: boardID})
	return boardID, nil
}

// requireCardRoleFor is requireRoleFor with the door of the inbox: the owner of an inbox card
// passes as an editor. Only the handlers that make sense on a private card use it (they are the
// door functions of door_internal_test.go), and they take the role from here instead of
// asking the board again, which would answer 0 for the inbox.
func (s *Server) requireCardRoleFor(ctx context.Context, me *user, kind objectKind, objectID string, minRole boardRole) (string, boardRole, error) {
	boardID, err := s.boardOf(ctx, me, kind, objectID)
	if err != nil {
		return "", roleNone, err
	}
	role, err := s.requireBoardOrInboxRole(ctx, me, boardID, minRole)
	if err != nil {
		return "", roleNone, err
	}
	recordObjectBoard(ctx, objectBoard{kind: kind, objectID: objectID, boardID: boardID})
	return boardID, role, nil
}
