package api

import (
	"cmp"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

// linkMoveFixture is a card a on board "from" with the cards b and c next to it, and a board
// "to" with a list.
type linkMoveFixture struct {
	pool                  *pgxpool.Pool
	owner, from, to       string
	fromList, toList      string
	a, b, c               string
	globalParent, globalR string
}

func newLinkMoveFixture(t *testing.T) linkMoveFixture {
	t.Helper()
	pool := dbtest.New(t)
	f := linkMoveFixture{pool: pool}
	f.owner = insertReturningID(t, pool, `INSERT INTO users (email, name, password_hash) VALUES ('ada@example.com', 'ada', 'x') RETURNING id`)
	f.from = insertReturningID(t, pool, `INSERT INTO boards (title, owner_user_id, created_by) VALUES ('from', $1, $1) RETURNING id`, f.owner)
	f.to = insertReturningID(t, pool, `INSERT INTO boards (title, owner_user_id, created_by) VALUES ('to', $1, $1) RETURNING id`, f.owner)
	f.fromList = insertReturningID(t, pool, `INSERT INTO lists (board_id, title, position) VALUES ($1, 'l', 1) RETURNING id`, f.from)
	f.toList = insertReturningID(t, pool, `INSERT INTO lists (board_id, title, position) VALUES ($1, 'l', 1) RETURNING id`, f.to)
	for i, card := range []*string{&f.a, &f.b, &f.c} {
		*card = insertReturningID(t, pool, `INSERT INTO cards (list_id, board_id, number, title, position) VALUES ($1, $2, $3, 'card', 1) RETURNING id`, f.fromList, f.from, i+1)
	}
	mustScan(t, pool, `SELECT id FROM link_types WHERE board_id IS NULL AND outward_name = 'is parent of'`, &f.globalParent)
	mustScan(t, pool, `SELECT id FROM link_types WHERE board_id IS NULL AND outward_name = 'relates to'`, &f.globalR)
	return f
}

func (f linkMoveFixture) localType(t *testing.T, outward, inward string, symmetric, blocks bool) string {
	t.Helper()
	return insertReturningID(t, f.pool,
		`INSERT INTO link_types (board_id, outward_name, inward_name, is_symmetric, blocks_target) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		f.from, outward, inward, symmetric, blocks)
}

func (f linkMoveFixture) link(t *testing.T, from, to, typeID string) string {
	t.Helper()
	return insertReturningID(t, f.pool, `INSERT INTO card_links (from_card_id, to_card_id, link_type_id, created_by) VALUES ($1, $2, $3, $4) RETURNING id`, from, to, typeID, f.owner)
}

// convert runs convertBoardLocalLinks for a in a transaction that commits.
func (f linkMoveFixture) convert(t *testing.T) []droppedLink {
	t.Helper()
	tx, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context()) //nolint:errcheck // no-op after commit
	dropped, err := convertBoardLocalLinks(t.Context(), tx, f.a, f.from)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	return dropped
}

func (f linkMoveFixture) typeOf(t *testing.T, linkID string) (typeID string, exists bool) {
	t.Helper()
	err := f.pool.QueryRow(t.Context(), `SELECT link_type_id FROM card_links WHERE id = $1`, linkID).Scan(&typeID)
	if err == pgx.ErrNoRows {
		return "", false
	}
	if err != nil {
		t.Fatal(err)
	}
	return typeID, true
}

// TestMovingACardConvertsOrDropsItsBoardLocalLinks covers the lifecycle of decision 6: global
// links stay, a local type with a global twin is converted (nothing else of the link changes),
// the rest is dropped and named, and the card can leave afterwards.
func TestMovingACardConvertsOrDropsItsBoardLocalLinks(t *testing.T) {
	t.Parallel()
	f := newLinkMoveFixture(t)
	twin := f.localType(t, "is parent of", "is sub-task of", false, false)
	lonely := f.localType(t, "fixes", "is fixed by", false, false)
	otherFlags := f.localType(t, "is parent of", "is sub-task of", false, true)
	global := f.link(t, f.a, f.b, f.globalR)
	converted := f.link(t, f.a, f.b, twin)
	dropped := f.link(t, f.c, f.a, lonely)
	blocking := f.link(t, f.a, f.c, otherFlags)
	mustExec(t, f.pool, `UPDATE card_links SET created_at = now() - interval '1 day' WHERE id = $1`, converted)
	var createdAt time.Time
	if err := f.pool.QueryRow(t.Context(), `SELECT created_at FROM card_links WHERE id = $1`, converted).Scan(&createdAt); err != nil {
		t.Fatal(err)
	}

	gone := f.convert(t)

	wantGone := []droppedLink{
		{Name: "is fixed by", Direction: "inward", OtherCardID: f.c},
		{Name: "is parent of", Direction: "outward", OtherCardID: f.c},
	}
	slices.SortFunc(gone, func(x, y droppedLink) int { return cmp.Compare(x.Name, y.Name) })
	if !slices.Equal(gone, wantGone) {
		t.Errorf("dropped links %+v, want %+v", gone, wantGone)
	}
	if typeID, ok := f.typeOf(t, global); !ok || typeID != f.globalR {
		t.Errorf("the link of a global type: %q %v, want it untouched", typeID, ok)
	}
	if typeID, ok := f.typeOf(t, converted); !ok || typeID != f.globalParent {
		t.Errorf("the link with a twin: type %q %v, want the global one %q", typeID, ok, f.globalParent)
	}
	var kept time.Time
	var keptBy *string
	if err := f.pool.QueryRow(t.Context(), `SELECT created_at, created_by FROM card_links WHERE id = $1`, converted).Scan(&kept, &keptBy); err != nil {
		t.Fatal(err)
	}
	if !kept.Equal(createdAt) || keptBy == nil || *keptBy != f.owner {
		t.Errorf("the converted link kept created_at %v and created_by %v, want %v and %s", kept, keptBy, createdAt, f.owner)
	}
	for name, linkID := range map[string]string{"no twin": dropped, "a twin with other flags": blocking} {
		if _, ok := f.typeOf(t, linkID); ok {
			t.Errorf("the link with %s is still there", name)
		}
	}

	// The invariant of the migration now lets the card leave.
	mustExec(t, f.pool, `UPDATE cards SET board_id = $2, list_id = $3, number = 1 WHERE id = $1`, f.a, f.to, f.toList)

	// No link of a type local to the old board is left, so the board can be deleted.
	mustExec(t, f.pool, `DELETE FROM boards WHERE id = $1`, f.from)
}

// TestAConvertedLinkThatIsADuplicateIsDropped: the card has the link with the global type
// already, so converting the local one would break the unique key.
func TestAConvertedLinkThatIsADuplicateIsDropped(t *testing.T) {
	t.Parallel()
	f := newLinkMoveFixture(t)
	twin := f.localType(t, "relates to", "relates to", true, false)
	from, to := f.a, f.b
	if from > to {
		from, to = to, from
	}
	f.link(t, from, to, f.globalR)
	local := f.link(t, from, to, twin)

	gone := f.convert(t)
	if len(gone) != 1 || gone[0].Name != "relates to" || gone[0].OtherCardID == f.a {
		t.Errorf("dropped %+v, want the one duplicate named after the other card", gone)
	}
	if _, ok := f.typeOf(t, local); ok {
		t.Error("the duplicate is still there")
	}
}

// TestConvertingLinksWaitsForTheLinkLockAndThenReadsTheTypes: patchLinkType changes the flags of
// an unused global type under the advisory lock of card links, which the board locks do not
// serialise. The conversion takes that lock before it matches, so it sees the new flags.
func TestConvertingLinksWaitsForTheLinkLockAndThenReadsTheTypes(t *testing.T) {
	t.Parallel()
	f := newLinkMoveFixture(t)
	local := f.localType(t, "is parent of", "is sub-task of", false, false)
	link := f.link(t, f.a, f.b, local)
	ctx := t.Context()

	holder, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback(ctx) //nolint:errcheck // no-op after commit
	if err := lockCardLinks(ctx, holder); err != nil {
		t.Fatal(err)
	}
	// The global type is unused, so its flags may change; the twin of the local type stops being one.
	if _, err := holder.Exec(ctx, `UPDATE link_types SET blocks_target = true WHERE id = $1`, f.globalParent); err != nil {
		t.Fatal(err)
	}

	converterPID := make(chan int, 1)
	done := make(chan []droppedLink, 1)
	go func() {
		tx, err := f.pool.Begin(ctx)
		if err != nil {
			t.Error(err)
			done <- nil
			return
		}
		defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
		var pid int
		if err := tx.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
			t.Error(err)
		}
		converterPID <- pid
		gone, err := convertBoardLocalLinks(ctx, tx, f.a, f.from)
		if err != nil {
			t.Error(err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Error(err)
		}
		done <- gone
	}()
	pid := <-converterPID
	waitForLockWait(t, f.pool, pid, done)
	if err := holder.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	gone := <-done
	if len(gone) != 1 || gone[0].Name != "is parent of" {
		t.Errorf("dropped %+v, want the link whose twin changed its flags meanwhile", gone)
	}
	if _, ok := f.typeOf(t, link); ok {
		t.Error("the link was converted to a type that no longer matches it")
	}
}

// waitForLockWait returns once the backend waits for a lock; it fails if the work finished first.
func waitForLockWait(t *testing.T, pool *pgxpool.Pool, pid int, done <-chan []droppedLink) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var isWaiting bool
		err := pool.QueryRow(t.Context(), `SELECT coalesce(bool_or(wait_event_type = 'Lock'), false) FROM pg_stat_activity WHERE pid = $1`, pid).Scan(&isWaiting)
		if err != nil {
			t.Fatal(err)
		}
		if isWaiting {
			return
		}
		select {
		case <-done:
			t.Fatal("the conversion did not wait for the lock of card links")
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the conversion never waited for a lock")
		}
		time.Sleep(time.Millisecond)
	}
}
