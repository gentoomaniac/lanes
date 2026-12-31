package api_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/budgets"
)

// crossFixture is two boards of "owner" (the fixture's own board B, with the lists To do, Done
// and Later, and a source board A with one list), with "editor" an editor of both. The card sits
// on A, which has two cards before it, so it is number 3 there; B has two cards.
type crossFixture struct {
	automationFixture
	sourceID, sourceList, card string
	slugA, slugB               string
}

func newCrossFixture(t *testing.T, options ...envOption) crossFixture {
	t.Helper()
	f := crossFixture{automationFixture: newAutomationFixture(t, options...)}
	f.sourceID = createBoard(f.owner, obj{"title": "Alpha"})
	f.sourceList = createList(f.owner, f.sourceID, "Inbox")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.sourceID+"/members", obj{"user_id": f.editor.id, "role": "editor"})
	f.addSourceCard("first")
	f.addSourceCard("second")
	f.card = f.addSourceCard("Fix the roof")
	f.addCard(f.todo, "one")
	f.addCard(f.todo, "two")
	f.slugA = strOf(t, objOf(t, f.owner.expect(http.StatusOK, "GET", "/api/boards/"+f.sourceID, nil), "board"), "slug")
	f.slugB = strOf(t, objOf(t, f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil), "board"), "slug")
	return f
}

func (f crossFixture) addSourceCard(title string) string {
	return createCard(f.owner, f.sourceList, title)
}

// move sends the move of the card (or of another one) as c.
func (f crossFixture) move(c *client, status int, cardID, listID string, fields obj) obj {
	f.e.t.Helper()
	body := obj{"list_id": listID}
	for key, value := range fields {
		body[key] = value
	}
	return c.expect(status, "POST", "/api/cards/"+cardID+"/move-board", body)
}

// counter is the next number of the board's cards.
func (f crossFixture) counter(boardID string) int {
	return f.e.count(`SELECT next_card_number FROM boards WHERE id = $1`, boardID)
}

// titlesOn is the titles of the cards on the board in the list, in the order of the board view.
func titlesOn(c *client, boardID, listID string) []string {
	titles := []string{}
	for _, card := range objsOf(c.t, c.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil), "cards") {
		if card["list_id"] == listID {
			titles = append(titles, strOf(c.t, card, "title"))
		}
	}
	return titles
}

func TestACardMovesToAnotherBoardWithEverythingOnIt(t *testing.T) {
	t.Parallel()
	f := newCrossFixture(t)
	cardPath := "/api/cards/" + f.card
	checklist := id(f.editor.expect(http.StatusCreated, "POST", cardPath+"/checklists", obj{"title": "Steps"}))
	f.editor.expect(http.StatusCreated, "POST", "/api/checklists/"+checklist+"/items", obj{"text": "first"})
	f.editor.expect(http.StatusCreated, "POST", cardPath+"/comments", obj{"body": "a thought"})
	file := id(f.editor.uploadOK(cardPath+"/attachments", "note.txt", []byte("note")))
	f.editor.expect(http.StatusOK, "PATCH", cardPath, obj{"description": "the details", "due_at": "2027-01-02T10:00:00Z", "cover_color": "red"})
	counterA, counterB := f.counter(f.sourceID), f.counter(f.boardID)

	moved := f.move(f.editor, http.StatusOK, f.card, f.todo, nil)

	if moved["id"] != f.card || moved["board_id"] != f.boardID || moved["list_id"] != f.todo || moved["number"] != float64(3) || moved["ref"] != f.slugB+"-3" {
		t.Errorf("the card after the move: board %v list %v number %v ref %v", moved["board_id"], moved["list_id"], moved["number"], moved["ref"])
	}
	due, _ := time.Parse(time.RFC3339, strOf(t, moved, "due_at"))
	if moved["description"] != "the details" || !due.Equal(time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)) || moved["cover_color"] != "red" ||
		len(listOf(t, moved, "checklists")) != 1 || len(listOf(t, moved, "comments")) != 1 || len(listOf(t, moved, "attachments")) != 1 {
		t.Errorf("the card lost something: %v", moved)
	}
	if got := titlesOn(f.owner, f.boardID, f.todo); !slices.Equal(got, []string{"one", "two", "Fix the roof"}) {
		t.Errorf("the target list shows %v, want the card at the bottom", got)
	}
	if got := titlesOn(f.owner, f.sourceID, f.sourceList); !slices.Equal(got, []string{"first", "second"}) {
		t.Errorf("the source list shows %v", got)
	}
	if f.counter(f.boardID) != counterB+1 || f.counter(f.sourceID) != counterA {
		t.Errorf("the counters are %d and %d, want the target's one up and the source's as before", f.counter(f.boardID), f.counter(f.sourceID))
	}
	if n := f.e.count(`SELECT count(*) FROM card_number_aliases WHERE board_id = $1 AND number = 3 AND card_id = $2`, f.sourceID, f.card); n != 1 {
		t.Errorf("%d aliases of the old number, want 1", n)
	}
	if n := f.e.count(`SELECT count(*) FROM attachments WHERE id = $1 AND board_id = $2`, file, f.boardID); n != 1 {
		t.Error("the file does not belong to the new board")
	}
	if n := f.e.count(`SELECT count(*) FROM attachments a JOIN comments c ON c.id = a.comment_id WHERE c.card_id = $1 AND a.board_id <> $2`, f.card, f.boardID); n != 0 {
		t.Errorf("%d files of comments are on another board", n)
	}
	card := f.editor.expect(http.StatusOK, "GET", cardPath, nil)
	if card["board_id"] != f.boardID || card["ref"] != f.slugB+"-3" {
		t.Errorf("a read after the move: %v", card)
	}
	// The old reference works for a reader of the card on its new board.
	old := f.editor.expect(http.StatusOK, "GET", "/api/refs/"+f.slugA+"-3", nil)
	if objOf(t, old, "card")["id"] != f.card || old["board_id"] != f.boardID {
		t.Errorf("the old reference: %v", old)
	}
}

func TestACardMovesToTheTopOfAListOfAnotherBoard(t *testing.T) {
	t.Parallel()
	f := newCrossFixture(t)
	f.move(f.editor, http.StatusOK, f.card, f.todo, obj{"placement": "top"})
	if got := titlesOn(f.owner, f.boardID, f.todo); !slices.Equal(got, []string{"Fix the roof", "one", "two"}) {
		t.Errorf("the list shows %v", got)
	}
}

func TestMovesToAnotherBoardThatAreRefused(t *testing.T) {
	t.Parallel()
	f := newCrossFixture(t, withOptions(func(o *api.Options) {
		o.Budgets = budgets.Default()
		o.Budgets.OpenCardsPerBoard = 3
	}))
	viewerBoard := createBoard(f.owner, obj{"title": "Read only"})
	viewerList := createList(f.owner, viewerBoard, "Only")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+viewerBoard+"/members", obj{"user_id": f.editor.id, "role": "viewer"})
	foreignBoard := createBoard(f.owner, obj{"title": "Not yours"})
	foreignList := createList(f.owner, foreignBoard, "Foreign")
	archivedList := createList(f.owner, f.boardID, "Old")
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+archivedList, obj{"archived": true})
	addToInbox(f.editor, obj{"title": "private"})
	inboxList := strOf(t, f.editor.expect(http.StatusOK, "GET", "/api/inbox", nil), "list_id")
	archivedBoard := createBoard(f.owner, obj{"title": "Closed"})
	archivedBoardList := createList(f.owner, archivedBoard, "Closed list")
	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+archivedBoard, obj{"archived": true})
	templateBoard := createBoard(f.owner, obj{"title": "Template"})
	templateBoardList := createList(f.owner, templateBoard, "Template list")
	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+templateBoard, obj{"is_template": true})
	for _, board := range []string{archivedBoard, templateBoard} {
		f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/members", obj{"user_id": f.editor.id, "role": "editor"})
	}
	f.addCard(f.todo, "three")

	for name, c := range map[string]struct {
		status int
		fields obj
	}{
		"viewer of the other board":        {http.StatusForbidden, obj{"list_id": viewerList}},
		"no role on the other board":       {http.StatusNotFound, obj{"list_id": foreignList}},
		"archived list":                    {http.StatusBadRequest, obj{"list_id": archivedList}},
		"full board":                       {http.StatusBadRequest, obj{"list_id": f.todo}},
		"list of an inbox":                 {http.StatusNotFound, obj{"list_id": inboxList}},
		"list of the same board":           {http.StatusBadRequest, obj{"list_id": f.sourceList}},
		"list that is no id":               {http.StatusBadRequest, obj{"list_id": "not-an-id"}},
		"archived board":                   {http.StatusConflict, obj{"list_id": archivedBoardList}},
		"template board":                   {http.StatusConflict, obj{"list_id": templateBoardList}},
		"unknown placement":                {http.StatusBadRequest, obj{"list_id": f.done, "placement": "middle"}},
		"list that no board of the caller": {http.StatusNotFound, obj{"list_id": "00000000-0000-4000-8000-000000000000"}},
	} {
		if got := f.editor.do("POST", "/api/cards/"+f.card+"/move-board", c.fields, nil); got != c.status {
			t.Errorf("%s: status %d, want %d", name, got, c.status)
		}
	}
	// Nothing moved.
	if f.e.count(`SELECT count(*) FROM cards WHERE id = $1 AND board_id = $2`, f.card, f.sourceID) != 1 || f.e.count(`SELECT count(*) FROM card_number_aliases`) != 0 {
		t.Error("a refused move changed the card")
	}
}

func TestMovesOfCardsThatCannotMoveAreRefused(t *testing.T) {
	t.Parallel()
	f := newCrossFixture(t)
	viewer := f.e.register("viewer")
	stranger := f.e.register("stranger")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.sourceID+"/members", obj{"user_id": viewer.id, "role": "viewer"})
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/members", obj{"user_id": viewer.id, "role": "editor"})
	archived := f.addSourceCard("archived")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+archived, obj{"archived": true})
	template := f.addSourceCard("template")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+template, obj{"is_template": true})
	inboxCard := addToInbox(f.editor, obj{"title": "private"})

	f.move(viewer, http.StatusForbidden, f.card, f.todo, nil)
	f.move(stranger, http.StatusNotFound, f.card, f.todo, nil)
	f.move(f.owner, http.StatusConflict, archived, f.todo, nil)
	f.move(f.owner, http.StatusConflict, template, f.todo, nil)
	f.move(f.editor, http.StatusNotFound, inboxCard, f.todo, nil)
	f.move(f.editor, http.StatusNotFound, "00000000-0000-4000-8000-000000000000", f.todo, nil)

	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.sourceID, obj{"archived": true})
	f.move(f.owner, http.StatusConflict, f.card, f.todo, nil)
	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.sourceID, obj{"archived": false})
	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.sourceID, obj{"is_template": true})
	f.move(f.owner, http.StatusConflict, f.card, f.todo, nil)
	if f.e.count(`SELECT count(*) FROM card_number_aliases`) != 0 {
		t.Error("a refused move left an alias")
	}
}

func TestTheSameBoardOfTheCardIsAnOrdinaryMove(t *testing.T) {
	t.Parallel()
	f := newCrossFixture(t)
	other := createList(f.owner, f.sourceID, "Other list")
	body := f.move(f.editor, http.StatusBadRequest, f.card, other, nil)
	if !strings.Contains(strOf(t, body, "error"), "move") {
		t.Errorf("the refusal does not point to the ordinary move: %v", body)
	}
}

func TestACardThatComesBackTakesItsOldNumberAndEveryOldReferenceKeepsWorking(t *testing.T) {
	t.Parallel()
	f := newCrossFixture(t)
	third := createBoard(f.owner, obj{"title": "Gamma"})
	thirdList := createList(f.owner, third, "To do")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+third+"/members", obj{"user_id": f.editor.id, "role": "editor"})
	slugC := strOf(t, objOf(t, f.owner.expect(http.StatusOK, "GET", "/api/boards/"+third, nil), "board"), "slug")

	f.move(f.editor, http.StatusOK, f.card, f.todo, nil)
	moved := f.move(f.editor, http.StatusOK, f.card, thirdList, nil)
	if moved["ref"] != slugC+"-1" {
		t.Fatalf("on the third board: %v", moved["ref"])
	}
	for _, ref := range []string{f.slugA + "-3", f.slugB + "-3", slugC + "-1"} {
		got := f.editor.expect(http.StatusOK, "GET", "/api/refs/"+ref, nil)
		if objOf(t, got, "card")["id"] != f.card || got["slug"] != slugC {
			t.Errorf("%s resolves to %v", ref, got)
		}
	}

	// Back to A: the old number, and the alias of A is gone; B and C keep theirs.
	back := f.move(f.editor, http.StatusOK, f.card, f.sourceList, nil)
	if back["number"] != float64(3) || back["ref"] != f.slugA+"-3" {
		t.Errorf("back on the first board: %v %v", back["number"], back["ref"])
	}
	if f.e.count(`SELECT count(*) FROM card_number_aliases WHERE card_id = $1 AND board_id = $2`, f.card, f.sourceID) != 0 {
		t.Error("the card has an alias on the board it is on")
	}
	counters := []int{f.counter(f.sourceID), f.counter(f.boardID), f.counter(third)}

	// A -> B -> A -> B -> A: one number per board, and no counter moves.
	for range 2 {
		f.move(f.editor, http.StatusOK, f.card, f.todo, nil)
		f.move(f.editor, http.StatusOK, f.card, f.sourceList, nil)
	}
	if got := []int{f.counter(f.sourceID), f.counter(f.boardID), f.counter(third)}; !slices.Equal(got, counters) {
		t.Errorf("the counters moved from %v to %v on moves between boards the card was on", counters, got)
	}
	if n := f.e.count(`SELECT count(*) FROM card_number_aliases WHERE card_id = $1`, f.card); n != 2 {
		t.Errorf("%d aliases, want one for each of the other two boards", n)
	}
}

// TestDeletingTheOldBoardLeavesTheHistoryOfTheCardWhole: the card's rows moved with it, so the
// board it left takes none of them along when it goes, however its deletion runs.
func TestDeletingTheOldBoardLeavesTheHistoryOfTheCardWhole(t *testing.T) {
	t.Parallel()
	f := newCrossFixture(t)
	f.editor.expect(http.StatusCreated, "POST", "/api/cards/"+f.card+"/comments", obj{"body": "before"})
	f.move(f.editor, http.StatusOK, f.card, f.todo, nil)
	rows := f.e.count(`SELECT count(*) FROM activity WHERE card_id = $1 AND kind <> 'card_left_board'`, f.card)

	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+f.sourceID, nil)

	if got := f.e.count(`SELECT count(*) FROM activity WHERE card_id = $1 AND kind <> 'card_left_board'`, f.card); got != rows || rows < 2 {
		t.Errorf("%d rows of the card are left, were %d", got, rows)
	}
	if n := f.e.count(`SELECT count(*) FROM activity WHERE card_id = $1 AND kind = 'card_moved_board'`, f.card); n != 1 {
		t.Errorf("%d entries of the move are left, want 1", n)
	}
	card := f.editor.expect(http.StatusOK, "GET", "/api/cards/"+f.card, nil)
	if len(listOf(t, card, "comments")) != 1 {
		t.Errorf("the card lost its comments: %v", card)
	}
}

// TestDeletingATeamWithBothBoardsOfAMove: a team's boards go in one statement, the old one, the
// new one and the card with its aliases, rows and history, without an error.
func TestDeletingATeamWithBothBoardsOfAMove(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	owner := e.register("owner")
	teamID := id(owner.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	from := createBoard(owner, obj{"title": "Alpha", "owner_team_id": teamID})
	to := createBoard(owner, obj{"title": "Beta", "owner_team_id": teamID})
	fromList, toList := createList(owner, from, "To do"), createList(owner, to, "To do")
	card := createCard(owner, fromList, "Travels")
	owner.expect(http.StatusOK, "POST", "/api/cards/"+card+"/move-board", obj{"list_id": toList})
	owner.expect(http.StatusOK, "POST", "/api/cards/"+card+"/move-board", obj{"list_id": fromList})
	owner.expect(http.StatusOK, "POST", "/api/cards/"+card+"/move-board", obj{"list_id": toList})

	owner.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+teamID, nil)

	for table, query := range map[string]string{
		"aliases":  `SELECT count(*) FROM card_number_aliases`,
		"cards":    `SELECT count(*) FROM cards`,
		"activity": `SELECT count(*) FROM activity WHERE card_id IS NOT NULL`,
	} {
		if n := e.count(query); n != 0 {
			t.Errorf("%d %s are left after the team was deleted", n, table)
		}
	}
}

func TestAliasesGoWithTheBoardsAndCardsTheyNameAndNumbersAreNeverReused(t *testing.T) {
	t.Parallel()
	f := newCrossFixture(t)
	f.move(f.editor, http.StatusOK, f.card, f.todo, nil)
	aliases := func() int { return f.e.count(`SELECT count(*) FROM card_number_aliases`) }
	if aliases() != 1 {
		t.Fatalf("%d aliases after the move", aliases())
	}

	// The old number is burnt: the next card of the old board gets a new one.
	next := f.addSourceCard("after")
	if number := numOf(t, f.owner.expect(http.StatusOK, "GET", "/api/cards/"+next, nil), "number"); number != 4 {
		t.Errorf("the next card on the old board is number %v, want 4", number)
	}

	// The old board goes: so does its alias, and its slug stays reserved with no board.
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+f.sourceID, nil)
	if aliases() != 0 {
		t.Errorf("%d aliases after the old board was deleted", aliases())
	}
	f.editor.expectStatus(http.StatusNotFound, "GET", "/api/refs/"+f.slugA+"-3", nil)

	// The card goes: so does the alias that names it.
	other := createBoard(f.owner, obj{"title": "Delta"})
	otherList := createList(f.owner, other, "To do")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+other+"/members", obj{"user_id": f.editor.id, "role": "editor"})
	f.move(f.editor, http.StatusOK, f.card, otherList, nil)
	if aliases() != 1 {
		t.Fatalf("%d aliases after the second move", aliases())
	}
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+f.card, obj{"archived": true})
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/cards/"+f.card, nil)
	if aliases() != 0 {
		t.Errorf("%d aliases after the card was deleted", aliases())
	}
}
