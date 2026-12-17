package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// countMarshalPasses counts how often marshalWithinCap serializes a whole document while f runs.
func countMarshalPasses(t *testing.T, f func()) int {
	t.Helper()
	passes := 0
	marshalPassed = func() { passes++ }
	t.Cleanup(func() { marshalPassed = func() {} })
	f()
	return passes
}

// A board far over the cap is cut by the sizes of its cards before it is serialized whole, so
// the passes over the whole document stay few however many cards there are.
func TestABigBoardIsBudgetedBeforeItIsSerialized(t *testing.T) {
	board := &boardResource{}
	for l := range 40 {
		list := boardListOut{ID: fmt.Sprint(l), Title: "list", Cards: []boardCardOut{}}
		for c := range 500 {
			list.Cards = append(list.Cards, boardCardOut{ID: fmt.Sprint(c), Title: strings.Repeat("t", 300)})
		}
		list.CardCount = len(list.Cards)
		board.Lists = append(board.Lists, list)
	}

	var data []byte
	passes := countMarshalPasses(t, func() {
		var err error
		if data, err = marshalBoard(context.Background(), board); err != nil {
			t.Fatal(err)
		}
	})
	if passes > 2 || len(data) > maxResourceBytes || !board.Truncated {
		t.Errorf("%d passes, %d bytes, truncated %v", passes, len(data), board.Truncated)
	}
	for _, list := range board.Lists {
		if list.CardCount != 500 || len(list.Cards) == 0 || list.Cards[0].ID != "0" {
			t.Fatalf("list %s: %d cards of %d", list.ID, len(list.Cards), list.CardCount)
		}
	}
}

func TestACutDoesNotMarkAResourceThatWasNotCut(t *testing.T) {
	board := &boardResource{}
	if board.dropCards(1) || board.Truncated || board.Note != "" {
		t.Errorf("a board without cards: %v", board.truncation)
	}
	if err := board.fitBudget(context.Background()); err != nil || board.Truncated {
		t.Errorf("a board that fits: %v, %v", err, board.truncation)
	}
	card := &cardResource{}
	if card.cut(1) || card.Truncated || card.Note != "" {
		t.Errorf("a card with nothing to cut: %v", card.truncation)
	}
}

func TestTheBoardsListIsCutAtTheCapAndSaysThereAreMore(t *testing.T) {
	boards := &boardsResource{}
	for i := range 200 {
		boards.Boards = append(boards.Boards, boardOut{ID: fmt.Sprint(i), Title: strings.Repeat("b", 2000)})
	}
	boards.Total = 200

	data, err := marshalWithinCap(context.Background(), boards, "list_boards", boards.dropBoards)
	if err != nil || len(data) > maxResourceBytes || !boards.Truncated || !boards.More || boards.Total != 200 || boards.Boards[0].ID != "0" {
		t.Errorf("%v, %d bytes, %d boards, truncated %v, more %v", err, len(data), len(boards.Boards), boards.Truncated, boards.More)
	}
}

func TestACutStopsWhenTheRequestIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := marshalWithinCap(ctx, struct{}{}, "get_card", nil); err == nil {
		t.Error("a cancelled request is serialized")
	}
}

func TestABoardIsNotBudgetedForACancelledRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	board := &boardResource{getBoardOut: getBoardOut{Lists: []boardListOut{{Cards: []boardCardOut{{ID: "1"}}}}}}
	passes := countMarshalPasses(t, func() {
		if _, err := marshalBoard(ctx, board); !errors.Is(err, context.Canceled) {
			t.Errorf("error %v, want the cancellation", err)
		}
	})
	if passes != 0 {
		t.Errorf("%d passes over the whole board after the cancellation", passes)
	}
}

func TestACardThatCannotBeCutNamesTheTool(t *testing.T) {
	card := &cardResource{}
	card.Checklists = []checklistOut{{Title: strings.Repeat("c", maxResourceBytes)}}
	_, err := marshalWithinCap(context.Background(), card, "get_card", card.cut)
	if err == nil || !strings.Contains(err.Error(), "get_card") {
		t.Errorf("error %v", err)
	}
}
