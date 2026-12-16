package api

import (
	"context"
	"errors"
	"fmt"
	mathrand "math/rand/v2"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The row locks a transaction can take. A foreign key to a user takes KEY SHARE, which is what a
// transaction that merely references users needs to hold early; patchUser takes UPDATE. The
// acting account of a request is held FOR SHARE (see txPlan.withActor), which a handler that
// changes the row itself takes as FOR NO KEY UPDATE from the start: asking for more later is an
// upgrade, and two requests that both hold the weaker lock then wait for each other.
const (
	lockKeyShare    = "FOR KEY SHARE"
	lockShare       = "FOR SHARE"
	lockNoKeyUpdate = "FOR NO KEY UPDATE"
	lockUpdate      = "FOR UPDATE"
)

// lockNone in a plan leaves the row to the transaction's own locking (patchUser locks all
// admins itself and must not hold its own row before that). That transaction also calls
// recheckAuthentication itself once its user rows are locked: the session lock comes after all
// user locks.
const lockNone = ""

// lockRank orders the row locks by strength.
var lockRank = map[string]int{lockNone: 0, lockKeyShare: 1, lockShare: 2, lockNoKeyUpdate: 3, lockUpdate: 4}

// rowLocks says which row lock a transaction takes on which rows of one table, by id.
type rowLocks map[string]string

// txPlan is every user, team and board lock a transaction takes, known before it takes the
// first one. inTxPlanned acquires them in the one global order (see the lock order in
// position.go), each row once, in the mode asked for, so that no lock is ever upgraded and no
// transaction waits for a row of an earlier kind while it holds one of a later kind.
//
// A handler that learns which rows it needs only by reading them (the owner of a board, the
// users of a body) reads them without a lock, plans, and checks under the locks that what it
// read still holds (409 if not): see transferBoardByOwner.
type txPlan struct {
	Users  rowLocks // user id -> row lock
	Teams  rowLocks // team id -> lockShare (the team is used) or lockUpdate (the team or its members change)
	Boards []string // board ids, FOR UPDATE
	// SharedBoards are boards that are only read for a long time (the template of a board copy):
	// FOR SHARE, so that readers of the same board do not wait for each other, while its editors,
	// who lock it FOR UPDATE, wait until the transaction ends and the copy is consistent. A board
	// in both lists is locked FOR UPDATE.
	SharedBoards []string

	// boardsMayVanish says the boards were read without a lock (see readBoards): one that is gone
	// when it is locked is a stale plan, not a 404 for the request.
	boardsMayVanish bool
}

// readBoards puts boards that were read without a lock into the plan.
func (p txPlan) readBoards(boardIDs ...string) txPlan {
	p.Boards = boardIDs
	p.boardsMayVanish = true
	return p
}

// withActor returns the plan with the acting account added. The actor is always locked, at least
// FOR SHARE (recheckAuthentication relies on it), so a handler that updates the actor's own row,
// which would be an upgrade of that lock and deadlock with a second request of the same user,
// names the actor in Users with FOR NO KEY UPDATE.
func (p txPlan) withActor(actor *user) txPlan {
	merged := txPlan{Users: make(rowLocks, len(p.Users)+1), Teams: make(rowLocks, len(p.Teams)), Boards: p.Boards, SharedBoards: p.SharedBoards, boardsMayVanish: p.boardsMayVanish}
	for id, mode := range p.Users {
		merged.Users.raise(id, mode)
	}
	for id, mode := range p.Teams {
		merged.Teams.raise(id, mode)
	}
	if actor != nil {
		if mode, isNamed := merged.Users[actor.ID]; !isNamed || (mode != lockNone && lockRank[mode] < lockRank[lockShare]) {
			merged.Users[actor.ID] = lockShare
		}
	}
	return merged
}

// maxTxAttempts is how often inTxPlanned runs a transaction that Postgres aborted as a deadlock
// or a serialization failure.
const maxTxAttempts = 3

// inTx runs fn in a transaction that locks nothing but the acting account, see inTxPlanned.
func (s *Server) inTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return s.inTxPlanned(ctx, txPlan{}, fn)
}

// inTxLockingUsers is inTx that also locks the given users FOR KEY SHARE: a transaction that
// writes rows referencing two users (an actor and the person it adds, mentions or imports)
// would otherwise take their foreign key locks one at a time, in the order of its inserts, and
// deadlock with patchUser, which locks users in id order.
func (s *Server) inTxLockingUsers(ctx context.Context, userIDs []string, fn func(tx pgx.Tx) error) error {
	return s.inTxPlanned(ctx, txPlan{Users: keyShared(userIDs)}, fn)
}

// keyShared asks for the users FOR KEY SHARE.
func keyShared(userIDs []string) rowLocks {
	users := make(rowLocks, len(userIDs))
	for _, id := range userIDs {
		users.raise(id, lockKeyShare)
	}
	return users
}

// inTxPlanned runs fn in a transaction that is rolled back if fn fails, after it took the locks
// of the plan and checked again, under them, what the request was let in with (the account is
// active, the token valid, the board access held). A transaction that Postgres aborts as a
// deadlock (40P01) or a serialization failure (40001) runs again, up to maxTxAttempts times,
// after a short random pause: the callers only change the database inside fn (files, events and
// mail follow after it), so running it again is safe. fn must set what it reports to the
// caller, not add to it. fn takes no further user, team or board lock: see plannedTx.
func (s *Server) inTxPlanned(ctx context.Context, plan txPlan, fn func(tx pgx.Tx) error) error {
	plan = plan.withActor(authOf(ctx).user)
	var err error
	for attempt := 1; ; attempt++ {
		err = s.runTx(ctx, plan, fn)
		if !isRetryable(err) || attempt == maxTxAttempts {
			return err
		}
		pause := time.Duration(5+mathrand.IntN(20*attempt)) * time.Millisecond
		select {
		case <-time.After(pause):
		case <-ctx.Done():
			return err
		}
	}
}

// isRetryable is true for the errors Postgres reports for a transaction it aborted to resolve
// a conflict: deadlock_detected and serialization_failure.
func isRetryable(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && (pgErr.Code == "40P01" || pgErr.Code == "40001")
}

// recheckIsDeferred is true for a transaction that leaves its actor's row to its own locking
// (lockNone) and so calls recheckAuthentication itself, after its user locks.
func recheckIsDeferred(ctx context.Context, users rowLocks) bool {
	actor := authOf(ctx).user
	if actor == nil {
		return false
	}
	mode, isNamed := users[actor.ID]
	return isNamed && mode == lockNone
}

func (s *Server) runTx(ctx context.Context, plan txPlan, fn func(tx pgx.Tx) error) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if err := acquirePlan(ctx, tx, plan); err != nil {
		return err
	}
	if err := fn(&plannedTx{Tx: tx}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// acquirePlan takes the locks in the global order: users (id order, each with its own mode),
// then teams, then boards (id order). The credential is checked again right after the users,
// because the account lock is what makes that check final; the board access after all locks, so
// that every change that races a revocation either comes first or waits for us. It cannot be
// after fn: a change may take away the actor's own access, like leaving a board.
func acquirePlan(ctx context.Context, tx pgx.Tx, plan txPlan) error {
	if err := lockUsersWithModes(ctx, tx, plan.Users); err != nil {
		return err
	}
	if !recheckIsDeferred(ctx, plan.Users) {
		if err := recheckAuthentication(ctx, tx); err != nil {
			return err
		}
	}
	for _, teamID := range sortedKeys(plan.Teams) {
		if err := lockRow(ctx, tx, `SELECT 1 FROM teams WHERE id = $1 `+plan.Teams[teamID], teamID); err != nil {
			return err
		}
	}
	boardLocks := rowLocks{}
	for _, boardID := range plan.SharedBoards {
		boardLocks.raise(boardID, lockShare)
	}
	for _, boardID := range plan.Boards {
		boardLocks.raise(boardID, lockUpdate)
	}
	for _, boardID := range sortedKeys(boardLocks) {
		err := lockRow(ctx, tx, `SELECT 1 FROM boards WHERE id = $1 `+boardLocks[boardID], boardID)
		if errors.Is(err, errNotFound) && plan.boardsMayVanish {
			return errPlanStale
		}
		if err != nil {
			return err
		}
	}
	return recheckAccess(ctx, tx, "")
}

// lockUsersWithModes locks the users one by one in id order, each with its own mode. Rows that
// do not exist are skipped: whoever needs them finds them missing.
func lockUsersWithModes(ctx context.Context, tx pgx.Tx, locks rowLocks) error {
	for _, id := range sortedKeys(locks) {
		if _, err := parseID(id); err != nil || locks[id] == lockNone {
			continue
		}
		if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 `+locks[id], id); err != nil {
			return err
		}
	}
	return nil
}

// lockRow runs a locking query for one row; a row that is gone (deleted since the caller looked)
// is a 404.
func lockRow(ctx context.Context, tx pgx.Tx, query, id string) error {
	tag, err := tx.Exec(ctx, query, id)
	if err == nil && tag.RowsAffected() == 0 {
		return errNotFound
	}
	return err
}

func sortedKeys(locks rowLocks) []string {
	ids := make([]string, 0, len(locks))
	for id := range locks {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// raise asks for the lock on the row, unless a stronger one is asked for already.
func (l rowLocks) raise(id, mode string) {
	if current, isAsked := l[id]; !isAsked || lockRank[mode] > lockRank[current] {
		l[id] = mode
	}
}

// errPlanStale is what a transaction returns when the rows its plan was made from changed before
// its locks were taken. inTxReplanned plans again; the request gets it as 409 only when the rows
// keep changing.
var errPlanStale = newError(http.StatusConflict, "something changed while the request waited, try again")

// inTxReplanned is inTxPlanned for a handler that reads the rows to lock without a lock: plan
// reads them and makes the plan (marking boards as read, see txPlan.readBoards), fn checks under
// the locks (requireSameIDs) that they are still the same and returns errPlanStale if not, which
// plans and runs the transaction again.
func (s *Server) inTxReplanned(ctx context.Context, plan func() (txPlan, error), fn func(tx pgx.Tx) error) error {
	for attempt := 1; ; attempt++ {
		planned, err := plan()
		if err != nil {
			return err
		}
		err = s.inTxPlanned(ctx, planned, fn)
		if !errors.Is(err, errPlanStale) || attempt == maxTxAttempts {
			return err
		}
	}
}

// idQuerier is a pool or a transaction.
type idQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// queryIDs runs a query that selects ids, in id order.
func queryIDs(ctx context.Context, q idQuerier, query string, args ...any) ([]string, error) {
	rows, err := q.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	slices.Sort(ids)
	return ids, err
}

// requireSameIDs is the check of a plan made from a read without locks (queryIDs): under the
// locks the query still selects the ids that were locked for.
func requireSameIDs(ctx context.Context, tx pgx.Tx, planned []string, query string, args ...any) error {
	now, err := queryIDs(ctx, tx, query, args...)
	if err != nil {
		return err
	}
	if !slices.Equal(planned, now) {
		return errPlanStale
	}
	return nil
}

// plannedTx is the transaction that inTxPlanned gives to fn, after it took the locks of the plan.
// It refuses a statement with an explicit lock clause that may lock a row of a user, a team or a
// board: such a lock belongs in the plan, because from here on it would be taken after rows of a
// later kind (or of the same kind with a bigger id), and the global order is what keeps two
// transactions from waiting for each other. A statement that locks a row the plan holds anyway
// is no lock at all and is left out of the SQL; the few that must lock late (a login finds its
// user only by reading) call allowLateLocks.
//
// It does not see implicit locks (UPDATE, DELETE, the foreign keys of inserts, cascades), nested
// transactions, CopyFrom, locks on other tables, or a plan that lacks a row.
type plannedTx struct {
	pgx.Tx
	lateLocksAllowed bool
}

// allowLateLocks lets the transaction lock users, teams and boards after its plan. Call it first
// in the callback of a transaction that holds no other row lock, and say so in a comment: a late
// lock that waits while the transaction holds another is the deadlock the plan prevents.
func allowLateLocks(tx pgx.Tx) {
	if planned, ok := tx.(*plannedTx); ok {
		planned.lateLocksAllowed = true
	}
}

var (
	stringLiteral = regexp.MustCompile(`'(?:[^']|'')*'`)
	lockClause    = regexp.MustCompile(`\bfor\s+(?:no\s+key\s+update|update|key\s+share|share)\b(?:\s+of\s+(\w+(?:\s*,\s*\w+)*))?`)
	plannedJoined = regexp.MustCompile(`(?:\b(?:from|join)\s+|,\s*)(?:\w+\.)?(users|teams|boards)\b`)
	plannedTable  = regexp.MustCompile(`^(?:users|teams|boards)$`)
	plannedNamed  = regexp.MustCompile(`(?:\b(?:from|join)\s+|,\s*)(?:\w+\.)?(users|teams|boards)\s+(?:as\s+)?(\w+)`)
)

// lockedTable is the user, team or board table whose rows the statement may lock, "" for none.
// It looks for an explicit lock clause (FOR UPDATE, FOR SHARE, FOR NO KEY UPDATE, FOR KEY SHARE,
// in any case and spacing; string literals are ignored) and is conservative about what it
// locks: with FOR ... OF names, those that are such a table or a name given to one in a FROM or
// JOIN; without OF, any such table in a FROM or JOIN of the statement, schema-qualified or
// quoted too.
func lockedTable(query string) string {
	query = strings.ReplaceAll(stringLiteral.ReplaceAllString(strings.ToLower(query), "''"), `"`, "")
	lock := lockClause.FindStringSubmatch(query)
	if lock == nil {
		return ""
	}
	if lock[1] == "" {
		if joined := plannedJoined.FindStringSubmatch(query); joined != nil {
			return joined[1]
		}
		return ""
	}
	names := map[string]string{} // the name given to a planned table in the statement -> the table
	for _, named := range plannedNamed.FindAllStringSubmatch(query, -1) {
		names[named[2]] = named[1]
	}
	for _, name := range strings.Split(lock[1], ",") {
		name = strings.TrimSpace(name)
		if plannedTable.MatchString(name) {
			return name
		}
		if table, isPlanned := names[name]; isPlanned {
			return table
		}
	}
	return ""
}

func (t *plannedTx) checkLock(query string) error {
	if table := lockedTable(query); !t.lateLocksAllowed && table != "" {
		return fmt.Errorf("lock on %s after the plan of the transaction, put it in the txPlan: %s", table, query)
	}
	return nil
}

func (t *plannedTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if err := t.checkLock(sql); err != nil {
		return pgconn.CommandTag{}, err
	}
	return t.Tx.Exec(ctx, sql, args...)
}

func (t *plannedTx) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if err := t.checkLock(sql); err != nil {
		return nil, err
	}
	return t.Tx.Query(ctx, sql, args...)
}

func (t *plannedTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if err := t.checkLock(sql); err != nil {
		return failedRow{err}
	}
	return t.Tx.QueryRow(ctx, sql, args...)
}

// failedRow is the row of a statement that was not sent.
type failedRow struct{ err error }

func (r failedRow) Scan(...any) error { return r.err }
