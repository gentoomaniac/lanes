package api_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/api"
)

// doInHook sends a request from inside a hook, which runs on a server goroutine: a wrong status
// is reported without ending the test from there.
func doInHook(t *testing.T, c *client, status int, method, path string, body any) {
	t.Helper()
	if got := c.do(method, path, body, nil); got != status {
		t.Errorf("%s %s in the hook: status %d, want %d", method, path, got, status)
	}
}

// requireNeutralConflict checks the refusal of a move whose card is not where the check found it:
// the same 409 for every reason, naming no board.
func requireNeutralConflict(t *testing.T, c *client, cardID, listID string, secrets ...string) {
	t.Helper()
	var body obj
	if status := c.do("POST", "/api/cards/"+cardID+"/move-board", obj{"list_id": listID}, &body); status != http.StatusConflict {
		t.Fatalf("status %d, want 409 (%v)", status, body)
	}
	if body["error"] != "this card is no longer on this board" {
		t.Errorf("the words of the refusal: %v", body)
	}
	for _, secret := range secrets {
		if strings.Contains(asText(t, body), secret) {
			t.Errorf("the refusal names %q: %v", secret, body)
		}
	}
}

func TestASecondMoveOfTheSameCardIsRefusedWithoutSayingWhereItWent(t *testing.T) {
	t.Parallel()
	f := newCrossFixture(t)
	elsewhere := createBoard(f.owner, obj{"title": "Hidden destination"})
	elsewhereList := createList(f.owner, elsewhere, "To do")
	// Between the check of the caller (an editor of the old board and of the target) and the locks,
	// somebody else moves the card to a board the caller cannot read.
	api.SetAfterAccessCheck(t, f.e.app, func(context.Context) {
		doInHook(t, f.owner, http.StatusOK, "POST", "/api/cards/"+f.card+"/move-board", obj{"list_id": elsewhereList})
	})
	requireNeutralConflict(t, f.editor, f.card, f.todo, elsewhere, "Hidden destination")
	if n := f.e.count(`SELECT count(*) FROM cards WHERE id = $1 AND board_id = $2`, f.card, elsewhere); n != 1 {
		t.Error("the card is not where the first move put it")
	}
}

func TestAMoveWhoseCallerLostTheTargetMeanwhileIsRefused(t *testing.T) {
	t.Parallel()
	f := newCrossFixture(t)
	api.SetAfterAccessCheck(t, f.e.app, func(context.Context) {
		doInHook(t, f.owner, http.StatusNoContent, "DELETE", "/api/boards/"+f.boardID+"/members/"+f.editor.id, nil)
	})
	var body obj
	if status := f.editor.do("POST", "/api/cards/"+f.card+"/move-board", obj{"list_id": f.todo}, &body); status != http.StatusNotFound {
		t.Fatalf("status %d, want 404 (%v)", status, body)
	}
	if n := f.e.count(`SELECT count(*) FROM cards WHERE id = $1 AND board_id = $2`, f.card, f.sourceID); n != 1 {
		t.Error("the card moved although the caller lost the target board")
	}
}

func TestAMoveOfACardThatWasArchivedMeanwhileIsRefused(t *testing.T) {
	t.Parallel()
	f := newCrossFixture(t)
	api.SetAfterAccessCheck(t, f.e.app, func(context.Context) {
		doInHook(t, f.owner, http.StatusOK, "PATCH", "/api/cards/"+f.card, obj{"archived": true})
	})
	f.move(f.editor, http.StatusConflict, f.card, f.todo, nil)
	if n := f.e.count(`SELECT count(*) FROM card_number_aliases`); n != 0 {
		t.Error("the refused move wrote an alias")
	}
}

func TestAMoveToABoardThatWasDeletedMeanwhileIsNotFound(t *testing.T) {
	t.Parallel()
	f := newCrossFixture(t)
	target := createBoard(f.owner, obj{"title": "Short lived"})
	list := createList(f.owner, target, "To do")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+target+"/members", obj{"user_id": f.editor.id, "role": "editor"})
	api.SetAfterAccessCheck(t, f.e.app, func(context.Context) {
		doInHook(t, f.owner, http.StatusNoContent, "DELETE", "/api/boards/"+target, nil)
	})
	f.move(f.editor, http.StatusNotFound, f.card, list, nil)
	if n := f.e.count(`SELECT count(*) FROM cards WHERE id = $1 AND board_id = $2`, f.card, f.sourceID); n != 1 {
		t.Error("the card left its board")
	}
}

// requireNumbersAndAliasesApart is the invariant of migration 00075, asked of the data after a
// run of moves: no card has an alias on its own board, no alias is a live number.
func requireNumbersAndAliasesApart(t *testing.T, e *env) {
	t.Helper()
	if n := e.count(`SELECT count(*) FROM card_number_aliases a JOIN cards c ON (c.id = a.card_id AND c.board_id = a.board_id) OR (c.board_id = a.board_id AND c.number = a.number)`); n != 0 {
		t.Errorf("%d aliases are a live number or on the board of their card", n)
	}
}

// TestOppositeMovesTakeTurnsWithoutDeadlocks: A to B and B to A at once, round after round. Each
// round moves two different cards, so both are expected to succeed; the plan locks the two
// boards in one order whichever way the cards go.
func TestOppositeMovesTakeTurnsWithoutDeadlocks(t *testing.T) {
	t.Parallel()
	f := newCrossFixture(t)
	const rounds = 15
	toTarget := make([]string, rounds)
	toSource := make([]string, rounds)
	for i := range rounds {
		toTarget[i] = f.addSourceCard(fmt.Sprintf("out %d", i))
		toSource[i] = f.addCard(f.todo, fmt.Sprintf("in %d", i))
	}
	for i := range rounds {
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			if status := f.editor.do("POST", "/api/cards/"+toTarget[i]+"/move-board", obj{"list_id": f.todo}, nil); status != http.StatusOK {
				t.Errorf("round %d, A to B: status %d", i, status)
			}
		}()
		go func() {
			defer wg.Done()
			if status := f.editor.do("POST", "/api/cards/"+toSource[i]+"/move-board", obj{"list_id": f.sourceList}, nil); status != http.StatusOK {
				t.Errorf("round %d, B to A: status %d", i, status)
			}
		}()
		wg.Wait()
	}
	requireNumbersAndAliasesApart(t, f.e)
}

// TestMovesAndCreatesOnTheSameBoardsNeverShareANumber: the numbers of a board come from its
// counter under its lock, whoever takes one.
func TestMovesAndCreatesOnTheSameBoardsNeverShareANumber(t *testing.T) {
	t.Parallel()
	f := newCrossFixture(t)
	const moves = 12
	cards := make([]string, moves)
	for i := range moves {
		cards[i] = f.addSourceCard(fmt.Sprintf("move %d", i))
	}
	var wg sync.WaitGroup
	for i := range moves {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if status := f.editor.do("POST", "/api/cards/"+cards[i]+"/move-board", obj{"list_id": f.todo}, nil); status != http.StatusOK {
				t.Errorf("move %d: status %d", i, status)
			}
		}()
		go func() {
			defer wg.Done()
			if status := f.editor.do("POST", "/api/lists/"+f.todo+"/cards", obj{"title": fmt.Sprintf("new %d", i)}, nil); status != http.StatusCreated {
				t.Errorf("create %d: status %d", i, status)
			}
		}()
	}
	wg.Wait()
	for _, board := range []string{f.sourceID, f.boardID} {
		var cardsOnBoard, numbers, highest int
		if err := f.e.pool.QueryRow(t.Context(), `SELECT count(*), count(DISTINCT number), max(number) FROM cards WHERE board_id = $1`, board).Scan(&cardsOnBoard, &numbers, &highest); err != nil {
			t.Fatal(err)
		}
		if cardsOnBoard != numbers || f.counter(board) <= highest {
			t.Errorf("board %s: %d cards with %d numbers, counter %d, highest %d", board, cardsOnBoard, numbers, f.counter(board), highest)
		}
	}
	requireNumbersAndAliasesApart(t, f.e)
}

// TestTheSecondOfTwoMovesOfOneCardIsRefusedAndTheFirstHolds: both requests were let in for the
// first board. The one that is held after its check finds the card on another board when it goes
// on, and gets the neutral 409; the card stays where the other put it, with consistent numbers.
func TestTheSecondOfTwoMovesOfOneCardIsRefusedAndTheFirstHolds(t *testing.T) {
	t.Parallel()
	f := newCrossFixture(t)
	third := createBoard(f.owner, obj{"title": "Gamma"})
	thirdList := createList(f.owner, third, "To do")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+third+"/members", obj{"user_id": f.editor.id, "role": "editor"})
	api.SetAfterAccessCheck(t, f.e.app, func(context.Context) {
		doInHook(t, f.editor, http.StatusOK, "POST", "/api/cards/"+f.card+"/move-board", obj{"list_id": thirdList})
	})

	requireNeutralConflict(t, f.editor, f.card, f.todo, third, "Gamma")

	if n := f.e.count(`SELECT count(*) FROM cards WHERE id = $1 AND board_id = $2`, f.card, third); n != 1 {
		t.Error("the card is not where the move that ran put it")
	}
	if n := f.e.count(`SELECT count(*) FROM card_number_aliases WHERE card_id = $1`, f.card); n != 1 {
		t.Errorf("%d aliases, want the one of the board the card left", n)
	}
	requireNumbersAndAliasesApart(t, f.e)
}
