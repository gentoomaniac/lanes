package api_test

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/budgets"
)

// moveFixture is a board (owner "owner", with the lists To do and Done) and an editor of it
// whose inbox holds a card with a checklist, a comment, a file and a description.
type moveFixture struct {
	automationFixture
	cardID, checklistID, attachmentID, inboxBoardID string
}

func newMoveFixture(t *testing.T, options ...envOption) moveFixture {
	t.Helper()
	f := moveFixture{automationFixture: newAutomationFixture(t, options...)}
	c := f.editor
	f.cardID = addToInbox(c, obj{"title": "Read this", "description": "a description"})
	f.checklistID = id(c.expect(http.StatusCreated, "POST", "/api/cards/"+f.cardID+"/checklists", obj{"title": "Steps"}))
	c.expect(http.StatusCreated, "POST", "/api/checklists/"+f.checklistID+"/items", obj{"text": "first"})
	c.expect(http.StatusCreated, "POST", "/api/cards/"+f.cardID+"/comments", obj{"body": "a thought"})
	f.attachmentID = id(c.uploadOK("/api/cards/"+f.cardID+"/attachments", "note.txt", []byte("note")))
	f.inboxBoardID = strOf(t, c.expect(http.StatusOK, "GET", "/api/inbox", nil), "board_id")
	return f
}

// move moves the card of the fixture into the list as the editor.
func (f moveFixture) move(status int, listID string, fields obj) obj {
	f.e.t.Helper()
	body := obj{"list_id": listID}
	for key, value := range fields {
		body[key] = value
	}
	return f.editor.expect(status, "POST", "/api/inbox/cards/"+f.cardID+"/move", body)
}

// expectCardStillInTheInbox fails unless a refused move left the card where it was.
func (f moveFixture) expectCardStillInTheInbox() {
	f.e.t.Helper()
	if got := inboxTitles(f.editor); !slices.Equal(got, []string{"Read this"}) {
		f.e.t.Errorf("the inbox shows %v after a refused move", got)
	}
}

func TestACardMovesFromTheInboxToABoardWithEverythingOnIt(t *testing.T) {
	t.Parallel()
	f := newMoveFixture(t)
	f.addCard(f.todo, "one")
	f.addCard(f.todo, "two")
	f.putRule(f.owner, http.StatusOK, f.todo, f.markerAction("📥"))
	f.owner.expectStatus(http.StatusNoContent, "PUT", "/api/boards/"+f.boardID+"/watch", nil)
	usedBefore, _ := storageOf(f.editor)
	var attachmentBefore []any
	attachmentBefore = append(attachmentBefore, f.rowOf(`SELECT filename, storage_key, uploaded_by, size_bytes FROM attachments WHERE id = $1`, f.attachmentID)...)

	inboxStream := f.editor.mustOpenStream(f.inboxBoardID)
	boardStream := f.owner.mustOpenStream(f.boardID)
	moved := f.move(http.StatusOK, f.todo, nil)

	// Where it is and what it kept.
	if moved["board_id"] != f.boardID || moved["list_id"] != f.todo || moved["number"] != float64(3) || moved["ref"] == "" {
		t.Errorf("the card after the move: board %v list %v number %v ref %v", moved["board_id"], moved["list_id"], moved["number"], moved["ref"])
	}
	if moved["description"] != "a description" || len(listOf(t, moved, "checklists")) != 1 || len(listOf(t, moved, "comments")) != 1 ||
		len(listOf(t, moved, "attachments")) != 1 || len(listOf(t, moved, "labels")) != 0 || len(listOf(t, moved, "members")) != 0 {
		t.Errorf("the card lost or gained something: %v", moved)
	}
	if moved["marker"] != "📥" {
		t.Errorf("the automation of the list did not run: marker %v", moved["marker"])
	}
	if got := f.cardTitles(f.todo); !slices.Equal(got, []string{"one", "two", "Read this"}) {
		t.Errorf("the list shows %v, want the card at the bottom", got)
	}
	if got := inboxTitles(f.editor); len(got) != 0 {
		t.Errorf("the inbox still shows %v", got)
	}

	// The files are the same rows with the new board; the storage of nobody changes.
	attachmentAfter := f.rowOf(`SELECT filename, storage_key, uploaded_by, size_bytes FROM attachments WHERE id = $1`, f.attachmentID)
	if !slices.Equal(attachmentBefore, attachmentAfter) {
		t.Errorf("the file row changed: %v, then %v", attachmentBefore, attachmentAfter)
	}
	if n := f.e.count(`SELECT count(*) FROM attachments WHERE card_id = $1 AND board_id = $2`, f.cardID, f.boardID); n != 1 {
		t.Errorf("%d files on the new board, want 1", n)
	}
	if usedAfter, _ := storageOf(f.editor); usedAfter != usedBefore {
		t.Errorf("storage %v after the move, %v before", usedAfter, usedBefore)
	}
	if got := storedFiles(f.e); got != 1 {
		t.Errorf("%d files stored, want the one", got)
	}
	if files := objsOf(t, f.editor.expect(http.StatusOK, "GET", "/api/me/files", nil), "items"); len(files) != 1 || files[0]["in_inbox"] != false || files[0]["is_readable"] != true || files[0]["board_id"] != f.boardID {
		t.Errorf("the files page after the move: %v", files)
	}
	if resp, body := f.owner.fetch("/api/attachments/" + f.attachmentID); resp.StatusCode != http.StatusOK || string(body) != "note" {
		t.Errorf("the owner of the board downloads the file: %d %q", resp.StatusCode, body)
	}

	// The history is whole on the board, with one entry that says where the card came from.
	if n := f.e.count(`SELECT count(*) FROM activity WHERE card_id = $1 AND board_id <> $2`, f.cardID, f.boardID); n != 0 {
		t.Errorf("%d activity rows of the card are not on the board", n)
	}
	if n := f.e.count(`SELECT count(*) FROM activity WHERE card_id = $1 AND kind = 'card_added_from_inbox'`, f.cardID); n != 1 {
		t.Errorf("%d card_added_from_inbox rows, want 1", n)
	}
	if kinds := notificationKindsShownTo(f.owner); countKind(kinds, "card_added_from_inbox") != 1 {
		t.Errorf("the watcher of the board hears %v", kinds)
	}

	// The events: the inbox drops the card, the board gets it, nothing crosses.
	if e := inboxStream.next(); e["type"] != "card.deleted" || e["board_id"] != f.inboxBoardID {
		t.Errorf("inbox event %v, want card.deleted", e)
	}
	// The board's stream also carries the notification of the move and the marker of the rule.
	var boardEvents []string
	for range 3 {
		e := boardStream.next()
		if e["type"] == "card.created" && e["board_id"] == f.boardID {
			boardEvents = nil
			break
		}
		boardEvents = append(boardEvents, fmt.Sprint(e["type"]))
	}
	if boardEvents != nil {
		t.Errorf("no card.created on the board, only %v", boardEvents)
	}
	inboxStream.expectNoEvent()

	// The old number is not reused: the next card of the inbox gets the next one.
	if number := numOf(t, f.editor.expect(http.StatusCreated, "POST", "/api/inbox/cards", obj{"title": "next"}), "number"); number != 2 {
		t.Errorf("the next inbox card has number %v, want 2", number)
	}
}

// rowOf reads one row of columns as values to compare.
func (f moveFixture) rowOf(query string, args ...any) []any {
	f.e.t.Helper()
	var filename, key, size any
	var uploader any
	if err := f.e.pool.QueryRow(f.e.t.Context(), query, args...).Scan(&filename, &key, &uploader, &size); err != nil {
		f.e.t.Fatal(err)
	}
	return []any{filename, key, uploader, size}
}

func TestACardMovesToTheTopOfAList(t *testing.T) {
	t.Parallel()
	f := newMoveFixture(t)
	f.addCard(f.todo, "one")
	f.move(http.StatusOK, f.todo, obj{"placement": "top"})
	if got := f.cardTitles(f.todo); !slices.Equal(got, []string{"Read this", "one"}) {
		t.Errorf("the list shows %v", got)
	}
}

func TestMovesThatAreRefusedLeaveTheInboxAsItWas(t *testing.T) {
	t.Parallel()
	f := newMoveFixture(t, withOptions(func(o *api.Options) {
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
	goneList := createList(f.owner, f.boardID, "Gone")
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+goneList, obj{"archived": true})
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/lists/"+goneList, nil)
	inboxList := strOf(t, f.editor.expect(http.StatusOK, "GET", "/api/inbox", nil), "list_id")
	f.addCard(f.todo, "one")
	f.addCard(f.todo, "two")
	f.addCard(f.todo, "three")
	elsewhere := createBoard(f.owner, obj{"title": "Elsewhere"})
	elsewhereList := createList(f.owner, elsewhere, "List")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+elsewhere+"/members", obj{"user_id": f.editor.id, "role": "editor"})

	for name, c := range map[string]struct {
		status int
		fields obj
	}{
		"viewer of the board":      {http.StatusForbidden, obj{"list_id": viewerList}},
		"no role on the board":     {http.StatusNotFound, obj{"list_id": foreignList}},
		"archived list":            {http.StatusBadRequest, obj{"list_id": archivedList}},
		"full board":               {http.StatusBadRequest, obj{"list_id": f.todo}},
		"list of the inbox":        {http.StatusNotFound, obj{"list_id": inboxList}},
		"list that is gone":        {http.StatusNotFound, obj{"list_id": goneList}},
		"list that does not exist": {http.StatusBadRequest, obj{"list_id": "not-an-id"}},
		"bad placement":            {http.StatusBadRequest, obj{"list_id": f.done, "placement": "middle"}},
	} {
		if got := f.editor.do("POST", "/api/inbox/cards/"+f.cardID+"/move", c.fields, nil); got != c.status {
			t.Errorf("%s: status %d, want %d", name, got, c.status)
		}
	}
	f.expectCardStillInTheInbox()

	// An archived card stays until it is unarchived.
	f.editor.expect(http.StatusOK, "PATCH", "/api/cards/"+f.cardID, obj{"archived": true})
	f.move(http.StatusConflict, f.done, nil)
	f.editor.expect(http.StatusOK, "PATCH", "/api/cards/"+f.cardID, obj{"archived": false})

	// Others cannot move it, and the route moves no card of a board into another board.
	f.owner.expectStatus(http.StatusNotFound, "POST", "/api/inbox/cards/"+f.cardID+"/move", obj{"list_id": f.done})
	f.editor.expectStatus(http.StatusNotFound, "POST", "/api/inbox/cards/"+createCard(f.owner, elsewhereList, "on a board")+"/move", obj{"list_id": f.done})
	f.expectCardStillInTheInbox()

	// The first move works and a second one finds the card gone.
	f.move(http.StatusOK, elsewhereList, nil)
	f.move(http.StatusNotFound, elsewhereList, nil)
	if n := f.e.count(`SELECT count(*) FROM cards WHERE board_id = $1`, f.inboxBoardID); n != 0 {
		t.Errorf("%d cards left in the inbox", n)
	}
}

func TestBotsDoNotMoveInboxCards(t *testing.T) {
	t.Parallel()
	f := newMoveFixture(t)
	_, botToken := newBot(t, f.e, f.editor, "Helper", "")
	if status, _ := f.e.withToken(botToken, "POST", "/api/inbox/cards/"+f.cardID+"/move", obj{"list_id": f.todo}); status != http.StatusForbidden {
		t.Errorf("a bot token moves: %d, want 403", status)
	}
	f.expectCardStillInTheInbox()
}

// TestConcurrentMovesIntoOneBoardTakeOneNumberEach: the counter of the board advances once per
// card, whichever way the moves interleave.
func TestConcurrentMovesIntoOneBoardTakeOneNumberEach(t *testing.T) {
	t.Parallel()
	f := newMoveFixture(t)
	cards := []string{f.cardID}
	for i := range 5 {
		cards = append(cards, addToInbox(f.editor, obj{"title": strings.Repeat("c", i+1)}))
	}
	var requests []func() int
	for _, card := range cards {
		requests = append(requests, func() int {
			return f.editor.do("POST", "/api/inbox/cards/"+card+"/move", obj{"list_id": f.todo}, nil)
		})
	}
	for i, status := range raceStatuses(requests...) {
		if status != http.StatusOK {
			t.Errorf("move %d: status %d", i, status)
		}
	}
	var numbers []int
	rows, err := f.e.pool.Query(t.Context(), `SELECT number FROM cards WHERE board_id = $1 ORDER BY number`, f.boardID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var number int
		if err := rows.Scan(&number); err != nil {
			t.Fatal(err)
		}
		numbers = append(numbers, number)
	}
	if !slices.Equal(numbers, []int{1, 2, 3, 4, 5, 6}) {
		t.Errorf("card numbers %v, want 1 to 6", numbers)
	}
}

// TestMovingIntoABoardRacingItsDeletionOrTransferNeverFails: the owner of the board deletes it
// or hands it over while the editor moves a card in; the move wins or loses cleanly. A lock
// order that differed between the two would show as a deadlock (a 500).
func TestMovingIntoABoardRacingItsDeletionOrTransferNeverFails(t *testing.T) {
	t.Parallel()
	f := newMoveFixture(t)
	third := f.e.register("third")
	for round := range 10 {
		board := createBoard(f.owner, obj{"title": "Racing"})
		list := createList(f.owner, board, "List")
		f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/members", obj{"user_id": f.editor.id, "role": "editor"})
		card := addToInbox(f.editor, obj{"title": "racer"})
		raceOwner := func() int { return f.owner.do("DELETE", "/api/boards/"+board, nil, nil) }
		if round%2 == 1 {
			raceOwner = func() int {
				return f.owner.do("POST", "/api/boards/"+board+"/transfer", obj{"user_id": third.id}, nil)
			}
		}
		statuses := raceStatuses(raceOwner, func() int {
			return f.editor.do("POST", "/api/inbox/cards/"+card+"/move", obj{"list_id": list}, nil)
		})
		for _, status := range statuses {
			if status >= http.StatusInternalServerError {
				t.Fatalf("round %d: statuses %v", round, statuses)
			}
		}
	}
}
