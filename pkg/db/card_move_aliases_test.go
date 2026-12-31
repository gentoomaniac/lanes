package db_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gentoomaniac/lanes/pkg/db"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

var cardNumberAliasesMigration = migrationVersion("card_number_aliases")

const (
	uniqueViolation = "23505"
	checkViolation  = "23514"
)

// moveFixture is two boards with a list each, and a card (number 1) on the first one.
type moveFixture struct {
	user, boardA, boardB, listA, listB, card string
}

func newMoveFixture(t *testing.T, pool *pgxpool.Pool) moveFixture {
	t.Helper()
	f := moveFixture{user: insertUser(t, pool, "ada")}
	f.boardA, f.listA = insertBoardWithList(t, pool, "A", f.user)
	f.boardB, f.listB = insertBoardWithList(t, pool, "B", f.user)
	f.card = insertNumberedCard(t, pool, f.boardA, f.listA, 1)
	return f
}

func insertBoardWithList(t *testing.T, pool *pgxpool.Pool, title, owner string) (board, list string) {
	t.Helper()
	board = insertID(t, pool, `INSERT INTO boards (title, owner_user_id, created_by) VALUES ($1, $2, $2) RETURNING id`, title, owner)
	list = insertID(t, pool, `INSERT INTO lists (board_id, title, position) VALUES ($1, 'Todo', 1) RETURNING id`, board)
	return board, list
}

func insertNumberedCard(t *testing.T, pool *pgxpool.Pool, board, list string, number int) string {
	t.Helper()
	return insertID(t, pool, `INSERT INTO cards (list_id, board_id, title, position, number) VALUES ($1, $2, 'c', 1, $3) RETURNING id`, list, board, number)
}

func execError(pool *pgxpool.Pool, sql string, args ...any) error {
	_, err := pool.Exec(context.Background(), sql, args...)
	return err
}

func wantViolation(t *testing.T, what string, err error, code string) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != code {
		t.Errorf("%s: error %v, want SQLSTATE %s", what, err, code)
	}
}

// TestAliasTriggersKeepLiveNumbersAndAliasesApart covers invariant 1 (an alias is never a live
// number) and 2 (a card has no alias on its own board), on insert and update of both tables.
func TestAliasTriggersKeepLiveNumbersAndAliasesApart(t *testing.T) {
	pool := dbtest.New(t)
	f := newMoveFixture(t, pool)
	other := insertNumberedCard(t, pool, f.boardA, f.listA, 2)

	// The card of board A has moved to B: its old number on A is an alias.
	mustExec(t, pool, `UPDATE cards SET board_id = $2, list_id = $3, number = 1 WHERE id = $1`, f.card, f.boardB, f.listB)
	mustExec(t, pool, `INSERT INTO card_number_aliases (board_id, number, card_id) VALUES ($1, 1, $2)`, f.boardA, f.card)

	wantViolation(t, "a card takes the aliased number", execError(pool, `UPDATE cards SET number = 1 WHERE id = $1`, other), uniqueViolation)
	wantViolation(t, "a card is inserted with the aliased number", execError(pool,
		`INSERT INTO cards (list_id, board_id, title, position, number) VALUES ($1, $2, 'c', 1, 1)`, f.listA, f.boardA), uniqueViolation)
	wantViolation(t, "a card with an alias on a board moves back with another number", execError(pool,
		`UPDATE cards SET board_id = $2, list_id = $3, number = 9 WHERE id = $1`, f.card, f.boardA, f.listA), uniqueViolation)

	wantViolation(t, "an alias of a live number", execError(pool,
		`INSERT INTO card_number_aliases (board_id, number, card_id) VALUES ($1, 2, $2)`, f.boardA, f.card), uniqueViolation)
	wantViolation(t, "an alias on the board the card is on", execError(pool,
		`INSERT INTO card_number_aliases (board_id, number, card_id) VALUES ($1, 5, $2)`, f.boardB, f.card), uniqueViolation)
	wantViolation(t, "an alias updated to a live number", execError(pool,
		`UPDATE card_number_aliases SET number = 2 WHERE board_id = $1 AND number = 1`, f.boardA), uniqueViolation)
	wantViolation(t, "an alias updated to the board of its card", execError(pool,
		`UPDATE card_number_aliases SET board_id = $1 WHERE card_id = $2`, f.boardB, f.card), uniqueViolation)
	wantViolation(t, "a second alias of one card on one board", execError(pool,
		`INSERT INTO card_number_aliases (board_id, number, card_id) VALUES ($1, 7, $2)`, f.boardA, f.card), uniqueViolation)
	wantViolation(t, "a number below 1", execError(pool,
		`INSERT INTO card_number_aliases (board_id, number, card_id) VALUES ($1, 0, $2)`, f.boardA, f.card), checkViolation)

	// The order of a move: delete the alias of the target, update the card, insert the alias of
	// the source. Moving the card back follows it.
	mustExec(t, pool, `DELETE FROM card_number_aliases WHERE board_id = $1 AND card_id = $2`, f.boardA, f.card)
	mustExec(t, pool, `UPDATE cards SET board_id = $2, list_id = $3, number = 1 WHERE id = $1`, f.card, f.boardA, f.listA)
	mustExec(t, pool, `INSERT INTO card_number_aliases (board_id, number, card_id) VALUES ($1, 1, $2)`, f.boardB, f.card)
}

// TestAliasesGoWithTheirBoardAndCard says every deletion path is one foreign key: the board the
// alias names, the card it points at (board, team and account deletion delete boards).
func TestAliasesGoWithTheirBoardAndCard(t *testing.T) {
	pool := dbtest.New(t)
	f := newMoveFixture(t, pool)
	mustExec(t, pool, `UPDATE cards SET board_id = $2, list_id = $3, number = 1 WHERE id = $1`, f.card, f.boardB, f.listB)
	mustExec(t, pool, `INSERT INTO card_number_aliases (board_id, number, card_id) VALUES ($1, 1, $2)`, f.boardA, f.card)
	count := func() int {
		var n int
		if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM card_number_aliases`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	mustExec(t, pool, `DELETE FROM boards WHERE id = $1`, f.boardA)
	if count() != 0 {
		t.Errorf("deleting the old board left %d aliases", count())
	}

	mustExec(t, pool, `INSERT INTO boards (id, title, owner_user_id, created_by) VALUES ($1, 'A2', $2, $2)`, f.boardA, f.user)
	mustExec(t, pool, `INSERT INTO card_number_aliases (board_id, number, card_id) VALUES ($1, 1, $2)`, f.boardA, f.card)
	mustExec(t, pool, `DELETE FROM cards WHERE id = $1`, f.card)
	if count() != 0 {
		t.Errorf("deleting the card left %d aliases", count())
	}
}

// TestLocalLinkTypesJoinCardsOfTheirBoardOnly covers the link-type invariant in both triggers.
func TestLocalLinkTypesJoinCardsOfTheirBoardOnly(t *testing.T) {
	pool := dbtest.New(t)
	f := newMoveFixture(t, pool)
	sameBoard := insertNumberedCard(t, pool, f.boardA, f.listA, 2)
	otherBoard := insertNumberedCard(t, pool, f.boardB, f.listB, 1)
	local := insertID(t, pool, `INSERT INTO link_types (board_id, outward_name, inward_name) VALUES ($1, 'x', 'y') RETURNING id`, f.boardA)

	wantViolation(t, "a link of a local type to a card of another board", execError(pool,
		`INSERT INTO card_links (from_card_id, to_card_id, link_type_id) VALUES ($1, $2, $3)`, f.card, otherBoard, local), checkViolation)
	mustExec(t, pool, `INSERT INTO card_links (from_card_id, to_card_id, link_type_id) VALUES ($1, $2, $3)`, f.card, sameBoard, local)
	wantViolation(t, "a link updated to a card of another board", execError(pool,
		`UPDATE card_links SET to_card_id = $1 WHERE link_type_id = $2`, otherBoard, local), checkViolation)
	wantViolation(t, "a card that leaves with a link of a local type", execError(pool,
		`UPDATE cards SET board_id = $2, list_id = $3, number = 5 WHERE id = $1`, f.card, f.boardB, f.listB), checkViolation)

	var global string
	if err := pool.QueryRow(context.Background(), `SELECT id FROM link_types WHERE board_id IS NULL LIMIT 1`).Scan(&global); err != nil {
		t.Fatal(err)
	}
	mustExec(t, pool, `INSERT INTO card_links (from_card_id, to_card_id, link_type_id) VALUES ($1, $2, $3)`, f.card, otherBoard, global)
	mustExec(t, pool, `DELETE FROM card_links WHERE link_type_id = $1`, local)
	mustExec(t, pool, `UPDATE cards SET board_id = $2, list_id = $3, number = 5 WHERE id = $1`, f.card, f.boardB, f.listB)
}

// TestMigrationRemovesLinksThatBreakTheLinkTypeInvariant seeds what the create route never lets
// in (a link of a local type to a card of another board) and a valid link, and migrates.
func TestMigrationRemovesLinksThatBreakTheLinkTypeInvariant(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewUnmigrated(t)
	if err := db.MigrateTo(ctx, pool, cardNumberAliasesMigration-1); err != nil {
		t.Fatal(err)
	}
	user := insertUser(t, pool, "ada")
	boardA, listA := insertBoardWithList(t, pool, "A", user)
	boardB, listB := insertBoardWithList(t, pool, "B", user)
	a1 := insertNumberedCard(t, pool, boardA, listA, 1)
	a2 := insertNumberedCard(t, pool, boardA, listA, 2)
	b1 := insertNumberedCard(t, pool, boardB, listB, 1)
	local := insertID(t, pool, `INSERT INTO link_types (board_id, outward_name, inward_name) VALUES ($1, 'x', 'y') RETURNING id`, boardA)
	mustExec(t, pool, `INSERT INTO card_links (from_card_id, to_card_id, link_type_id) VALUES ($1, $2, $3)`, a1, a2, local)
	mustExec(t, pool, `INSERT INTO card_links (from_card_id, to_card_id, link_type_id) VALUES ($1, $2, $3)`, a1, b1, local)

	if err := db.MigrateTo(ctx, pool, cardNumberAliasesMigration); err != nil {
		t.Fatal(err)
	}
	var kept int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM card_links`).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	if kept != 1 {
		t.Errorf("%d links left, want only the one inside board A", kept)
	}
	if err := db.MigrateTo(ctx, pool, cardNumberAliasesMigration-1); err != nil {
		t.Fatalf("rollback: %v", err)
	}
}

// TestAliasTriggerWaitsForTheWriterOfTheBoard is the race the FOR SHARE on the board row is for:
// a move holds the board FOR UPDATE and has written an alias that nobody else sees yet; a card
// insert with that number must wait for it, then fail, instead of passing on the old snapshot.
func TestAliasTriggerWaitsForTheWriterOfTheBoard(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.New(t)
	f := newMoveFixture(t, pool)
	mustExec(t, pool, `UPDATE cards SET board_id = $2, list_id = $3, number = 1 WHERE id = $1`, f.card, f.boardB, f.listB)

	mover, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer mover.Rollback(ctx) //nolint:errcheck // no-op after commit
	if _, err := mover.Exec(ctx, `SELECT 1 FROM boards WHERE id = $1 FOR UPDATE`, f.boardA); err != nil {
		t.Fatal(err)
	}
	if _, err := mover.Exec(ctx, `INSERT INTO card_number_aliases (board_id, number, card_id) VALUES ($1, 1, $2)`, f.boardA, f.card); err != nil {
		t.Fatal(err)
	}

	creator, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer creator.Release()
	var creatorPID int
	if err := creator.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&creatorPID); err != nil {
		t.Fatal(err)
	}
	insertDone := make(chan error, 1)
	go func() {
		_, err := creator.Exec(ctx, `INSERT INTO cards (list_id, board_id, title, position, number) VALUES ($1, $2, 'c', 1, 1)`, f.listA, f.boardA)
		insertDone <- err
	}()

	// Postgres says when the insert waits on a lock: only then does the mover commit.
	deadline := time.Now().Add(10 * time.Second)
	for {
		var waiting bool
		err := pool.QueryRow(ctx, `SELECT coalesce(wait_event_type = 'Lock', false) FROM pg_stat_activity WHERE pid = $1`, creatorPID).Scan(&waiting)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		select {
		case err := <-insertDone:
			t.Fatalf("the insert did not wait for the writer of the board: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the insert never waited")
		}
		time.Sleep(time.Millisecond)
	}
	if err := mover.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var pgErr *pgconn.PgError
	err = <-insertDone
	if !errors.As(err, &pgErr) || pgErr.Code != uniqueViolation || !strings.Contains(pgErr.Message, "alias") {
		t.Errorf("insert after the commit of the move: %v, want the alias violation", err)
	}
}
