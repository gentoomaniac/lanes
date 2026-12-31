package api_test

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/api"
)

// The clean-ups of these tests wait 30 days. A test ages a card by SQL and runs the sweep itself,
// the way the worker's loop does; nothing here waits for time to pass.
const cleanupDays = 30

// ageByDays sets the time the cards entered their list to that many days ago.
func (e *env) ageByDays(days int, cardIDs ...string) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.t.Context(), `UPDATE cards SET list_entered_at = now() - make_interval(days => $2) WHERE id = ANY($1)`, cardIDs, days); err != nil {
		e.t.Fatal(err)
	}
}

// overdueCards inserts n cards that entered the list 31 days ago.
func (e *env) overdueCards(boardID, listID string, n int) {
	e.t.Helper()
	e.exec(`INSERT INTO cards (list_id, board_id, number, title, position, list_entered_at)
	        SELECT $1, $2, g, 'card ' || g, g, now() - interval '31 days' FROM generate_series(1, $3::int) g`, listID, boardID, n)
}

// sweep runs the clean-up of the lists once.
func (e *env) sweep() {
	e.t.Helper()
	if err := api.SweepListCleanups(e.t.Context(), e.pool); err != nil {
		e.t.Fatal(err)
	}
}

// openCards counts the cards of the board that are not archived.
func (e *env) openCards(boardID string) int {
	return e.count(`SELECT count(*) FROM cards WHERE board_id = $1 AND NOT archived`, boardID)
}

// isArchived says whether the card is archived.
func (e *env) isArchived(cardID string) bool {
	return e.count(`SELECT count(*) FROM cards WHERE id = $1 AND archived`, cardID) == 1
}

// activityCount counts the entries of a kind on the board.
func (e *env) activityCount(boardID, kind string) int {
	return e.count(`SELECT count(*) FROM activity WHERE board_id = $1 AND kind = $2`, boardID, kind)
}

// withCleanup saves a clean-up of cleanupDays on the list as the owner.
func (f automationFixture) withCleanup(listID string) {
	f.putCleanup(f.owner, http.StatusOK, listID, cleanupDays)
}

func TestTheSweepArchivesExactlyTheCardsPastTheDays(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	e := f.e
	f.withCleanup(f.todo)
	old, older := f.addCard(f.todo, "Old"), f.addCard(f.todo, "Older")
	tooYoung := f.addCard(f.todo, "Too young")
	template := f.addCard(f.todo, "Template")
	archived := f.addCard(f.todo, "Archived")
	elsewhere := f.addCard(f.done, "In a list without clean-up")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+template, obj{"is_template": true})
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+archived, obj{"archived": true})
	e.ageByDays(cleanupDays+1, old, older, template, archived, elsewhere)
	e.ageByDays(cleanupDays-1, tooYoung)

	// Cards in an archived list, in an archived board and in a template board stay, too.
	inArchivedList := createList(f.owner, f.boardID, "Gone")
	f.withCleanup(inArchivedList)
	inArchivedListCard := f.addCard(inArchivedList, "Hidden")
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+inArchivedList, obj{"archived": true})
	archivedBoard := createBoard(f.owner, obj{"title": "Closed"})
	archivedBoardList := createList(f.owner, archivedBoard, "List")
	f.putCleanup(f.owner, http.StatusOK, archivedBoardList, cleanupDays)
	templateBoard := createBoard(f.owner, obj{"title": "Template board"})
	templateBoardList := createList(f.owner, templateBoard, "List")
	f.putCleanup(f.owner, http.StatusOK, templateBoardList, cleanupDays)
	e.overdueCards(archivedBoard, archivedBoardList, 2)
	e.overdueCards(templateBoard, templateBoardList, 2)
	e.ageByDays(cleanupDays+1, inArchivedListCard)
	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+archivedBoard, obj{"archived": true})
	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+templateBoard, obj{"is_template": true})

	watcher := e.register("watcher")
	f.addBoardMember(watcher, "editor")
	watcher.expectStatus(http.StatusNoContent, "PUT", "/api/lists/"+f.todo+"/watch", nil)
	stream := f.owner.mustOpenStream(f.boardID)
	notifiedBefore := len(e.notificationKindsInDB(watcher.id))

	e.sweep()

	for name, cardID := range map[string]string{"an old card": old, "an older card": older} {
		if !e.isArchived(cardID) {
			t.Errorf("%s is not archived", name)
		}
	}
	for name, cardID := range map[string]string{
		"a card one day too young": tooYoung, "a card in a list without clean-up": elsewhere, "a card in an archived list": inArchivedListCard,
	} {
		if e.isArchived(cardID) {
			t.Errorf("%s is archived", name)
		}
	}
	if !e.isArchived(archived) || e.count(`SELECT count(*) FROM cards WHERE id = $1 AND is_template AND NOT archived`, template) != 1 {
		t.Error("the template card or the card that was archived before changed")
	}
	if got := e.openCards(archivedBoard) + e.openCards(templateBoard); got != 4 {
		t.Errorf("%d of the 4 cards of the archived board and the template board are open", got)
	}

	// The same as a manual archive, as the setter, and one summary of the run.
	entries := e.count(`SELECT count(*) FROM activity WHERE board_id = $1 AND kind = 'card_archived' AND user_id = $2
	                    AND data->>'automation_list_id' = $3 AND (data->>'days')::int = $4 AND card_id = ANY($5)`,
		f.boardID, f.owner.id, f.todo, cleanupDays, []string{old, older})
	if entries != 2 || e.activityCount(f.boardID, "card_archived") != 3 {
		t.Errorf("%d card_archived entries of the sweep, want 2 (and the earlier manual one)", entries)
	}
	var summaries, archivedCount int
	err := e.pool.QueryRow(t.Context(),
		`SELECT count(*), coalesce(max((data->>'archived')::int), 0) FROM activity
		 WHERE board_id = $1 AND kind = 'automation_ran' AND card_id IS NULL AND user_id = $2
		   AND data->>'list_id' = $3 AND (data->'cleanup'->>'days')::int = $4`,
		f.boardID, f.owner.id, f.todo, cleanupDays).Scan(&summaries, &archivedCount)
	if err != nil || summaries != 1 || archivedCount != 2 {
		t.Errorf("summaries of the run: %d for %d cards, %v", summaries, archivedCount, err)
	}
	if got := len(e.notificationKindsInDB(watcher.id)); got != notifiedBefore {
		t.Errorf("a sweep notifies the watchers of the list: %d notices, was %d", got, notifiedBefore)
	}

	// Each archived card is announced after the commit, with no client id.
	seen := map[string]bool{}
	for len(seen) < 2 {
		event := stream.next()
		if event["type"] == nil {
			continue // a notification
		}
		if event["type"] != "card.updated" || event["client_id"] != nil {
			t.Fatalf("an event of the sweep: %v", event)
		}
		seen[strOf(t, event, "card_id")] = true
	}
	if !seen[old] || !seen[older] {
		t.Errorf("events for %v", seen)
	}
	stream.expectNoEvent()

	// A manual archive notifies the watcher (the control of the test above).
	control := f.addCard(f.todo, "Control")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+control, obj{"archived": true})
	if got := len(e.notificationKindsInDB(watcher.id)); got != notifiedBefore+2 {
		t.Errorf("the watcher of the list is told of a manual archive (the control): %d notices, was %d", got, notifiedBefore)
	}
}

func TestACardTheSweepArchivedCanBeRestoredAndStaysForNDays(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	e := f.e
	f.withCleanup(f.todo)
	card := f.addCard(f.todo, "Card")
	e.ageByDays(cleanupDays+1, card)
	e.sweep()
	if !e.isArchived(card) {
		t.Fatal("the card is archived")
	}
	if titles, _ := f.archivedTitles("cards", ""); !slices.Equal(titles, []string{"Card"}) {
		t.Fatalf("the archive lane shows the card: %v", titles)
	}

	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"archived": false})
	e.sweep()
	if e.isArchived(card) {
		t.Fatal("a restored card is archived by the next sweep")
	}
	e.ageByDays(cleanupDays+1, card)
	e.sweep()
	if !e.isArchived(card) {
		t.Fatal("a restored card is archived N days later")
	}
}

func TestASecondSweepArchivesNothingAndWritesNothing(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.withCleanup(f.todo)
	f.e.overdueCards(f.boardID, f.todo, 5)
	f.e.sweep()
	entries := f.e.count(`SELECT count(*) FROM activity WHERE board_id = $1`, f.boardID)

	f.e.sweep()
	if got := f.e.count(`SELECT count(*) FROM activity WHERE board_id = $1`, f.boardID); got != entries || f.e.openCards(f.boardID) != 0 {
		t.Fatalf("a second sweep wrote %d entries", got-entries)
	}
}

func TestTheSweepArchivesAtMostFiftyCardsPerBoardAndRound(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	e := f.e
	f.withCleanup(f.todo)
	small := createBoard(f.owner, obj{"title": "Small"})
	smallList := createList(f.owner, small, "List")
	f.putCleanup(f.owner, http.StatusOK, smallList, cleanupDays)
	e.overdueCards(f.boardID, f.todo, 120)
	e.overdueCards(small, smallList, 3)

	boards, finished, err := api.ListCleanupRound(t.Context(), e.pool, nil)
	if err != nil || len(boards) != 2 {
		t.Fatalf("the first round works on both boards: %v, %v", boards, err)
	}
	if e.openCards(f.boardID) != 70 || e.openCards(small) != 0 {
		t.Fatalf("the first round leaves %d and %d open cards, want 70 and 0", e.openCards(f.boardID), e.openCards(small))
	}
	if !slices.Equal(finished, []string{small}) {
		t.Fatalf("only the board that had less than the cap is finished: %v", finished)
	}

	// A run that ends after a round leaves the rest to the next run, which finishes it.
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := api.SweepListCleanups(cancelled, e.pool); err != nil || e.openCards(f.boardID) != 70 {
		t.Fatalf("a run that is over does nothing: %v, %d open cards", err, e.openCards(f.boardID))
	}
	boards, finished, err = api.ListCleanupRound(t.Context(), e.pool, finished)
	if err != nil || !slices.Equal(boards, []string{f.boardID}) || len(finished) != 0 || e.openCards(f.boardID) != 20 {
		t.Fatalf("the second round: %v, finished %v, %d open, %v", boards, finished, e.openCards(f.boardID), err)
	}
	e.sweep()
	if e.openCards(f.boardID) != 0 {
		t.Fatalf("the next run finishes the rest: %d open", e.openCards(f.boardID))
	}

	// One summary per list and round: 50, 50 and 20 on the big board.
	var counts []int
	rows, err := e.pool.Query(t.Context(),
		`SELECT (data->>'archived')::int FROM activity WHERE board_id = $1 AND kind = 'automation_ran' ORDER BY id`, f.boardID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var count int
		if err := rows.Scan(&count); err != nil {
			t.Fatal(err)
		}
		counts = append(counts, count)
	}
	if !slices.Equal(counts, []int{50, 50, 20}) {
		t.Fatalf("the summaries of the rounds: %v", counts)
	}
	if e.activityCount(f.boardID, "card_archived") != 120 {
		t.Fatal("every card has its own entry")
	}
}

func TestTheSweepNeverNotifiesTheWatchersOfACleanup(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.withCleanup(f.todo)
	watcher := f.e.register("watcher")
	f.addBoardMember(watcher, "editor")
	watcher.expectStatus(http.StatusNoContent, "PUT", "/api/lists/"+f.todo+"/watch", nil)
	watcher.expectStatus(http.StatusNoContent, "PUT", "/api/boards/"+f.boardID+"/watch", nil)
	f.e.overdueCards(f.boardID, f.todo, 120)
	noticesBefore := len(f.e.notificationKindsInDB(watcher.id))

	f.e.sweep()
	if f.e.openCards(f.boardID) != 0 {
		t.Fatalf("the cards are archived: %d open", f.e.openCards(f.boardID))
	}
	if got := f.e.notificationKindsInDB(watcher.id); len(got) != noticesBefore {
		t.Fatalf("a watcher of the list and the board got %d notices of the sweep", len(got)-noticesBefore)
	}
}

func TestTheSweepAsksABoardThatCannotRunOnlyOnce(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	e := f.e
	paused := createBoard(f.owner, obj{"title": "Paused"})
	pausedList := createList(f.owner, paused, "List")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+paused+"/members", obj{"user_id": f.editor.id, "role": "editor"})
	f.putCleanup(f.editor, http.StatusOK, pausedList, cleanupDays)
	f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+paused+"/members/"+f.editor.id, obj{"role": "viewer"})
	broken := createBoard(f.owner, obj{"title": "Broken"})
	brokenList := createList(f.owner, broken, "List")
	f.putCleanup(f.owner, http.StatusOK, brokenList, cleanupDays)
	fine := createBoard(f.owner, obj{"title": "Fine"})
	fineList := createList(f.owner, fine, "List")
	f.putCleanup(f.owner, http.StatusOK, fineList, cleanupDays)
	for _, b := range [][2]string{{paused, pausedList}, {broken, brokenList}, {fine, fineList}} {
		e.overdueCards(b[0], b[1], 2)
	}
	// Archiving on this board fails, whatever the reason: its entry cannot be written.
	e.exec(`CREATE FUNCTION fail_on_broken_board() RETURNS trigger LANGUAGE plpgsql AS $$
	        BEGIN RAISE EXCEPTION 'a board that fails'; END $$`)
	e.exec(`CREATE TRIGGER fail_on_broken_board BEFORE INSERT ON activity FOR EACH ROW WHEN (NEW.board_id = '` + broken + `')
	        EXECUTE FUNCTION fail_on_broken_board()`)

	boards, finished, err := api.ListCleanupRound(t.Context(), e.pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(boards, paused) {
		t.Errorf("a paused clean-up is not even asked: %v", boards)
	}
	if len(boards) != 2 || !slices.Contains(finished, broken) || !slices.Contains(finished, fine) {
		t.Fatalf("both boards that work or fail are asked once and are finished: %v, %v", boards, finished)
	}
	if e.openCards(fine) != 0 || e.openCards(broken) != 2 || e.openCards(paused) != 2 {
		t.Fatalf("open cards: fine %d, broken %d, paused %d", e.openCards(fine), e.openCards(broken), e.openCards(paused))
	}

	// The run ends at once for them: nothing is left to ask about.
	e.sweep()
	if rest, _, err := api.ListCleanupRound(t.Context(), e.pool, []string{broken}); err != nil || len(rest) != 0 {
		t.Fatalf("what is left in a round that leaves the broken board out: %v, %v", rest, err)
	}

	// An editor saving the paused clean-up again revives it.
	e.exec(`DROP TRIGGER fail_on_broken_board ON activity`)
	f.owner.expect(http.StatusOK, "PUT", listCleanupPath(pausedList), obj{"days": cleanupDays})
	e.sweep()
	if e.openCards(paused) != 0 || e.openCards(broken) != 0 {
		t.Fatalf("after the fix and the new save: paused %d, broken %d open", e.openCards(paused), e.openCards(broken))
	}
}

func TestTheSweepFailsClosedForAnInbox(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	e := f.e
	// The routes refuse an inbox list, so its clean-up is written by hand: the sweep must not trust them.
	inbox := e.insertID(`INSERT INTO boards (kind, title, owner_user_id, created_by, link_previews_enabled) VALUES ('inbox', 'Inbox', $1, $1, false) RETURNING id`, f.owner.id)
	inboxList := e.insertID(`INSERT INTO lists (board_id, title, position) VALUES ($1, 'Inbox', 1) RETURNING id`, inbox)
	e.exec(`INSERT INTO list_cleanups (list_id, created_by, updated_by, condition, days, action) VALUES ($1, $2, $2, 'in_list', 30, 'archive')`, inboxList, f.owner.id)
	e.overdueCards(inbox, inboxList, 3)

	boards, _, err := api.ListCleanupRound(t.Context(), e.pool, nil)
	if err != nil || len(boards) != 0 {
		t.Fatalf("an inbox is not a candidate: %v, %v", boards, err)
	}
	if archived, err := api.CleanUpListBoard(t.Context(), e.pool, inbox); err != nil || archived != 0 || e.openCards(inbox) != 3 {
		t.Fatalf("an inbox is not cleaned up even when asked: %d archived, %v", archived, err)
	}
}

// changeAfterTheHint is something that happens to a board between the sweep's read without a lock
// and its transaction.
type changeAfterTheHint struct {
	name   string
	change func(t *testing.T, f automationFixture, card string)
}

func TestTheTransactionOfABoardChecksEverythingAgainUnderTheLock(t *testing.T) {
	t.Parallel()
	changes := []changeAfterTheHint{
		{"the card moved away", func(t *testing.T, f automationFixture, card string) {
			f.owner.expect(http.StatusOK, "POST", "/api/cards/"+card+"/move", obj{"list_id": f.done, "index": 0})
		}},
		{"the clean-up got more days", func(t *testing.T, f automationFixture, card string) {
			f.putCleanup(f.owner, http.StatusOK, f.todo, cleanupDays+10)
		}},
		{"the clean-up was removed", func(t *testing.T, f automationFixture, card string) {
			f.owner.expectStatus(http.StatusNoContent, "DELETE", listCleanupPath(f.todo), nil)
		}},
		{"the setter was demoted", func(t *testing.T, f automationFixture, card string) {
			f.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID+"/members/"+f.editor.id, obj{"role": "viewer"})
		}},
		{"the setter was removed from the board", func(t *testing.T, f automationFixture, card string) {
			f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+f.boardID+"/members/"+f.editor.id, nil)
		}},
		{"the setter was deactivated", func(t *testing.T, f automationFixture, card string) {
			f.owner.expect(http.StatusOK, "PATCH", "/api/admin/users/"+f.editor.id, obj{"deactivated": true})
		}},
		{"the list was archived", func(t *testing.T, f automationFixture, card string) {
			f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.todo, obj{"archived": true})
		}},
		{"the board was archived", func(t *testing.T, f automationFixture, card string) {
			f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"archived": true})
		}},
		{"the board became a template", func(t *testing.T, f automationFixture, card string) {
			f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"is_template": true})
		}},
		{"the card was archived", func(t *testing.T, f automationFixture, card string) {
			f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"archived": true})
		}},
		{"the card became a template card", func(t *testing.T, f automationFixture, card string) {
			f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"is_template": true})
		}},
		{"the card left and came back", func(t *testing.T, f automationFixture, card string) {
			f.owner.expect(http.StatusOK, "POST", "/api/cards/"+card+"/move", obj{"list_id": f.done, "index": 0})
			f.owner.expect(http.StatusOK, "POST", "/api/cards/"+card+"/move", obj{"list_id": f.todo, "index": 0})
		}},
		{"nothing (the control of this test)", func(t *testing.T, f automationFixture, card string) {}},
	}
	for _, c := range changes {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newAutomationFixture(t)
			f.putCleanup(f.editor, http.StatusOK, f.todo, cleanupDays)
			card := f.addCard(f.todo, "Card")
			f.e.ageByDays(cleanupDays+1, card)
			c.change(t, f, card)

			archived, err := api.CleanUpListBoard(t.Context(), f.e.pool, f.boardID)
			wantArchived := 0
			if c.name == "nothing (the control of this test)" {
				wantArchived = 1
			}
			if err != nil || archived != wantArchived {
				t.Fatalf("archived %d cards, want %d: %v", archived, wantArchived, err)
			}
			if got := f.e.count(`SELECT count(*) FROM activity WHERE kind = 'card_archived' AND user_id IS NOT NULL AND data ? 'days'`); got != wantArchived {
				t.Fatalf("%d entries of the clean-up", got)
			}
		})
	}
}

func TestACleanupRunsAsItsSetterWhoMayHaveBeenAnotherPersonEach(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	e := f.e
	f.putCleanup(f.editor, http.StatusOK, f.todo, cleanupDays)
	other := createList(f.owner, f.boardID, "Other")
	f.putCleanup(f.owner, http.StatusOK, other, cleanupDays)
	e.overdueCards(f.boardID, f.todo, 2)
	e.exec(`INSERT INTO cards (list_id, board_id, number, title, position, list_entered_at) VALUES ($1, $2, 10, 'x', 1, now() - interval '31 days')`, other, f.boardID)

	e.sweep()
	for listID, setter := range map[string]string{f.todo: f.editor.id, other: f.owner.id} {
		got := e.count(`SELECT count(*) FROM activity WHERE kind = 'card_archived' AND user_id = $1 AND data->>'automation_list_id' = $2`, setter, listID)
		if got == 0 {
			t.Errorf("the cards of list %s were not archived as %s", listID, setter)
		}
	}
	if got := e.count(`SELECT count(*) FROM activity WHERE kind = 'automation_ran' AND card_id IS NULL`); got != 2 {
		t.Errorf("one summary per list: %d", got)
	}
}

func TestTheSweepRunsNoArrivalRuleAndCountsFromTheMoveOfARule(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	e := f.e
	// A rule of the list that has the clean-up (it must not run for an archive), and a rule of
	// "To do" that moves what arrives into "Done".
	f.putRuleAsOwner(f.done, f.markerAction("📦"))
	f.putRuleAsOwner(f.todo, obj{"kind": "move", "list_id": f.done})
	f.withCleanup(f.done)

	card := id(f.createIn(f.owner, f.todo, "Card"))
	if got := f.cardsIn(f.done); !slices.Equal(got, []string{"Card"}) {
		t.Fatalf("the rule moved the card: %v", got)
	}
	runsBefore := e.activityCount(f.boardID, "automation_ran")
	e.sweep()
	if e.isArchived(card) {
		t.Fatal("the card counts from the move of the rule, which was just now")
	}
	e.ageByDays(cleanupDays+1, card)
	e.sweep()
	e.sweep()
	if !e.isArchived(card) || e.activityCount(f.boardID, "card_archived") != 1 {
		t.Fatal("the card is archived once, N days after the move")
	}
	if got := e.activityCount(f.boardID, "automation_ran"); got != runsBefore+1 {
		t.Fatalf("the sweep wrote %d runs of arrival rules or summaries, want one summary", got-runsBefore)
	}
	if got := e.count(`SELECT count(*) FROM activity WHERE kind = 'automation_ran' AND board_id = $1 AND card_id IS NOT NULL AND data ? 'cleanup'`, f.boardID); got != 0 {
		t.Fatal("a summary names a card")
	}
	if f.runOf(card)["steps"] == nil {
		t.Fatalf("the run entry of the card is the arrival's: %v", f.runOf(card))
	}
}

func TestTwoSweepsAtOnceArchiveEachCardOnce(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	e := f.e
	f.withCleanup(f.todo)
	e.overdueCards(f.boardID, f.todo, 40)

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- api.SweepListCleanups(t.Context(), e.pool)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if e.openCards(f.boardID) != 0 || e.activityCount(f.boardID, "card_archived") != 40 || e.activityCount(f.boardID, "automation_ran") != 1 {
		t.Fatalf("%d open, %d entries, %d summaries", e.openCards(f.boardID), e.activityCount(f.boardID, "card_archived"), e.activityCount(f.boardID, "automation_ran"))
	}
}

func TestTheSweepAndTheChangesOfItsSetterAndCleanupDoNotBlockEachOther(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	e := f.e
	f.putCleanup(f.editor, http.StatusOK, f.todo, cleanupDays)
	e.overdueCards(f.boardID, f.todo, 20)

	var wg sync.WaitGroup
	wg.Add(3)
	sweepErr := make(chan error, 1)
	go func() {
		defer wg.Done()
		sweepErr <- api.SweepListCleanups(t.Context(), e.pool)
	}()
	go func() {
		defer wg.Done()
		f.owner.expect(http.StatusOK, "PATCH", "/api/admin/users/"+f.editor.id, obj{"deactivated": true})
	}()
	go func() {
		defer wg.Done()
		f.owner.expect(http.StatusOK, "PUT", listCleanupPath(f.todo), obj{"days": cleanupDays})
	}()
	wg.Wait()
	if err := <-sweepErr; err != nil {
		t.Fatal(err)
	}
	// Whatever came first, the owner's save made them the setter, so a sweep afterwards finishes.
	e.sweep()
	if e.openCards(f.boardID) != 0 {
		t.Fatalf("%d cards are left", e.openCards(f.boardID))
	}
}

func TestATemplateBoardsCleanupArchivesNothingUntilTheBoardIsCopied(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.withCleanup(f.todo)
	f.addCard(f.todo, "In the template")
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"is_template": true})
	f.e.exec(`UPDATE cards SET list_entered_at = now() - interval '40 days'`)

	f.e.sweep()
	if f.e.openCards(f.boardID) != 1 {
		t.Fatal("a template board's card is archived")
	}
}

// The blocked board uses up its whole budget, so it stays short; unblocked boards get a budget no
// slow machine can use up.
const (
	blockedBoardTimeout   = 2 * time.Second
	unblockedBoardTimeout = 30 * time.Second
)

// onlyBlocked gives the board that somebody holds locked a short budget and every other board a long one.
func onlyBlocked(blockedBoardID string) func(boardID string) time.Duration {
	return func(boardID string) time.Duration {
		if boardID == blockedBoardID {
			return blockedBoardTimeout
		}
		return unblockedBoardTimeout
	}
}

func TestABoardThatIsAlwaysBlockedDoesNotKeepOthersFromTheSweep(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	e := f.e
	f.withCleanup(f.todo)
	e.overdueCards(f.boardID, f.todo, 2)
	e.exec(`UPDATE cards SET list_entered_at = now() - interval '90 days' WHERE board_id = $1`, f.boardID) // the most overdue: asked first
	other := createBoard(f.owner, obj{"title": "Other"})
	otherList := createList(f.owner, other, "List")
	f.putCleanup(f.owner, http.StatusOK, otherList, cleanupDays)
	e.overdueCards(other, otherList, 2)

	// Somebody holds the first board locked for the whole run.
	holder, err := e.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback(t.Context()) //nolint:errcheck // the test is over
	if _, err := holder.Exec(t.Context(), `SELECT 1 FROM boards WHERE id = $1 FOR UPDATE`, f.boardID); err != nil {
		t.Fatal(err)
	}

	if err := api.SweepListCleanupsWithin(t.Context(), e.pool, onlyBlocked(f.boardID)); err != nil {
		t.Fatal(err)
	}
	if e.openCards(other) != 0 || e.openCards(f.boardID) != 2 {
		t.Fatalf("open cards: the other board %d, the blocked board %d", e.openCards(other), e.openCards(f.boardID))
	}
	if got := e.count(`SELECT count(*) FROM list_cleanups WHERE last_attempt_at IS NULL`); got != 0 {
		t.Fatalf("%d clean-ups were not tried, or the attempt was not kept", got)
	}

	// The board that was blocked is asked after the ones that were not asked yet.
	third := createBoard(f.owner, obj{"title": "Third"})
	thirdList := createList(f.owner, third, "List")
	f.putCleanup(f.owner, http.StatusOK, thirdList, cleanupDays)
	e.overdueCards(third, thirdList, 2)
	if err := api.SweepListCleanupsWithin(t.Context(), e.pool, onlyBlocked(f.boardID)); err != nil {
		t.Fatal(err)
	}
	if e.openCards(third) != 0 {
		t.Fatalf("a board that was never asked waits for the blocked one: %d open", e.openCards(third))
	}
}

func TestARestoredListIsNotSweptInTheHourOfItsRestore(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.withCleanup(f.todo)
	card := f.addCard(f.todo, "Card")
	f.e.ageByDays(cleanupDays+1, card)
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.todo, obj{"archived": true})
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.todo, obj{"archived": false})

	f.e.sweep()
	if f.e.isArchived(card) {
		t.Fatal("the card was archived for the time its list was hidden")
	}
}

func TestACleanupRowThatIsHeldDoesNotKeepOthersFromTheSweep(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	e := f.e
	f.withCleanup(f.todo)
	e.overdueCards(f.boardID, f.todo, 2)
	e.exec(`UPDATE cards SET list_entered_at = now() - interval '90 days' WHERE board_id = $1`, f.boardID)
	other := createBoard(f.owner, obj{"title": "Other"})
	otherList := createList(f.owner, other, "List")
	f.putCleanup(f.owner, http.StatusOK, otherList, cleanupDays)
	e.overdueCards(other, otherList, 2)

	// A save of the first clean-up is open: its row is locked, the board is not.
	holder, err := e.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback(t.Context()) //nolint:errcheck // the test is over
	if _, err := holder.Exec(t.Context(), `UPDATE list_cleanups SET days = days WHERE list_id = $1`, f.todo); err != nil {
		t.Fatal(err)
	}

	if err := api.SweepListCleanupsWithin(t.Context(), e.pool, onlyBlocked("")); err != nil {
		t.Fatal(err)
	}
	if e.openCards(other) != 0 {
		t.Fatalf("the other board is not swept: %d open", e.openCards(other))
	}
	if e.openCards(f.boardID) != 0 {
		t.Fatalf("the board whose clean-up row was held is swept as well, it needs no lock of that row: %d open", e.openCards(f.boardID))
	}
	if got := e.count(`SELECT count(*) FROM list_cleanups WHERE list_id = $1 AND last_attempt_at IS NOT NULL`, f.todo); got != 0 {
		t.Fatal("a held row is not marked, nobody waits for it")
	}
}
