package api_test

import (
	"net/http"
	"slices"
	"sync"
	"testing"
)

// numberOf is the number of a card, as the card or the board view shows it.
func numberOf(t testing.TB, card obj) int { return int(numOf(t, card, "number")) }

func TestCardNumbersCountUpPerBoardAndAreNeverReused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	other := createBoard(f.owner, obj{"title": "Other"})
	otherList := createList(f.owner, other, "Todo")

	first, second, third := f.addCard(f.todo, "one"), f.addCard(f.todo, "two"), f.addCard(f.done, "three")
	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+second+"/move", obj{"list_id": f.done, "index": 0})
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+third, obj{"archived": true})
	card := f.owner.expect(http.StatusOK, "GET", "/api/cards/"+second, nil)
	slug := strOf(t, objOf(t, f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil), "board"), "slug")
	if numberOf(t, card) != 2 || card["ref"] != slug+"-2" {
		t.Fatalf("a moved card keeps its number: %v", card)
	}
	if got := f.owner.expect(http.StatusOK, "GET", "/api/cards/"+third, nil); numberOf(t, got) != 3 {
		t.Fatalf("an archived card keeps its number: %v", got)
	}

	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/cards/"+third, nil)
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+first, obj{"archived": true})
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/cards/"+first, nil)
	next := f.owner.expect(http.StatusCreated, "POST", "/api/lists/"+f.todo+"/cards", obj{"title": "four"})
	if numberOf(t, next) != 4 {
		t.Fatalf("a hard-deleted card's number is not handed out again: %v", next)
	}

	if got := f.owner.expect(http.StatusCreated, "POST", "/api/lists/"+otherList+"/cards", obj{"title": "elsewhere"}); numberOf(t, got) != 1 {
		t.Fatalf("every board counts from 1: %v", got)
	}
}

func TestConcurrentCreatesGetDistinctNumbers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)

	const creators = 12
	var wg sync.WaitGroup
	results := make(chan int, creators)
	for range creators {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var card obj
			if status := f.owner.do("POST", "/api/lists/"+f.todo+"/cards", obj{"title": "parallel"}, &card); status == http.StatusCreated {
				results <- numberOf(t, card)
			}
		}()
	}
	wg.Wait()
	close(results)
	var got []int
	for number := range results {
		got = append(got, number)
	}
	slices.Sort(got)
	if len(got) != creators || got[0] != 1 || got[creators-1] != creators || len(slices.Compact(got)) != creators {
		t.Fatalf("numbers handed out: %v", got)
	}
}

func TestTrelloImportKeepsTheNumbersOfTrelloAndContinuesAfterThem(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")

	status, board, _ := ada.importTrelloFile(trelloFixture(t, "board.json"), nil)
	if status != http.StatusCreated || board["slug"] != "WR" {
		t.Fatalf("status %d, board %v", status, board)
	}
	view := ada.expect(http.StatusOK, "GET", "/api/boards/"+id(board), nil)
	numbers := map[string]int{}
	for _, card := range objsOf(t, view, "cards") {
		numbers[strOf(t, card, "title")] = numberOf(t, card)
	}
	// "Pick a CMS" (13) is archived and so is not on the board view.
	if len(numbers) != 3 || numbers["Write launch plan"] != 12 || numbers["Set up CI"] != 3 || numbers["Collect brand assets"] != 14 {
		t.Fatalf("numbers of the imported cards: %v", numbers)
	}
	list := id(objsOf(t, view, "lists")[0])
	if added := ada.expect(http.StatusCreated, "POST", "/api/lists/"+list+"/cards", obj{"title": "new"}); numberOf(t, added) != 15 {
		t.Fatalf("the counter continues behind the largest number: %v", added)
	}
}

func TestBoardFromATemplatePointsCopiedReferencesToTheCopies(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	tpl := newTemplateBoard(e)
	elsewhere := "11111111-2222-4333-8444-555555555555"
	tpl.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+tpl.template,
		obj{"description": "after #card:" + tpl.dated + " and #card:" + elsewhere + " and #card:" + tpl.dated})

	copied := tpl.owner.expect(http.StatusCreated, "POST", "/api/boards", obj{"template_id": tpl.boardID})
	view := tpl.owner.expect(http.StatusOK, "GET", "/api/boards/"+id(copied), nil)
	cards := cardsOf(t, view)
	newDated := id(cards["Ship it"])
	got := tpl.owner.expect(http.StatusOK, "GET", "/api/cards/"+id(cards["Bug report"]), nil)["description"]
	want := "after #card:" + newDated + " and #card:" + elsewhere + " and #card:" + newDated
	if got != want {
		t.Fatalf("description of the copy: %v, want %v", got, want)
	}
}

func TestCardFromATemplateCardAndBoardFromATemplateAreNumbered(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	tpl := newTemplateBoard(e)

	copied := tpl.owner.expect(http.StatusCreated, "POST", "/api/boards", obj{"template_id": tpl.boardID})
	view := tpl.owner.expect(http.StatusOK, "GET", "/api/boards/"+id(copied), nil)
	numbers := map[string]int{}
	for _, card := range objsOf(t, view, "cards") {
		numbers[strOf(t, card, "title")] = numberOf(t, card)
	}
	// Numbered list by list: the card of "To do" comes before the one of "Done".
	if len(numbers) != 2 || numbers["Bug report"] != 1 || numbers["Ship it"] != 2 {
		t.Fatalf("the copy is numbered in list order: %v", numbers)
	}
	firstList := id(objsOf(t, view, "lists")[0])
	added := tpl.owner.expect(http.StatusCreated, "POST", "/api/lists/"+firstList+"/cards", obj{"title": "after the copy"})
	if numberOf(t, added) != 3 {
		t.Fatalf("the counter of the copy continues after the copied cards: %v", added)
	}

	// The fixture made four cards, two of them gone from the view: the next is the fifth.
	made := tpl.owner.expect(http.StatusCreated, "POST", "/api/lists/"+tpl.todo+"/cards", obj{"template_id": tpl.template})
	if numberOf(t, made) != 5 {
		t.Fatalf("a card from a template card takes the next number: %v", made)
	}
}
