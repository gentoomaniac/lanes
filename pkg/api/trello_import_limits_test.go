package api_test

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/api"
)

// blockingBoard makes the fake hold back the answer for the board until release is called; the
// cleanup releases it too, so a failing test cannot hang the fake's Close. waitForBoardRequested
// returns once the fake has been asked for the board.
func blockingBoard(t *testing.T, fake *fakeTrello, board obj) (waitForBoardRequested func(), release func()) {
	t.Helper()
	gate := make(chan struct{})
	boardRequested := make(chan struct{}, 1)
	fake.handle("/1/boards/"+board["id"].(string), func(w http.ResponseWriter, r *http.Request) {
		select {
		case boardRequested <- struct{}{}:
		default:
		}
		<-gate
		writeFakeJSON(w, board)
	})
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	t.Cleanup(release)
	waitForBoardRequested = func() {
		t.Helper()
		select {
		case <-boardRequested:
		case <-time.After(15 * time.Second):
			t.Fatal("the import never asked Trello for the first board")
		}
	}
	return waitForBoardRequested, release
}

// waitForStatus polls the latest import of the client until it has the status.
func waitForStatus(t *testing.T, c *client, status string) obj {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		view := c.expect(http.StatusOK, "GET", "/api/import/trello/imports/latest", nil)
		if view["status"] == status {
			return view
		}
		if time.Now().After(deadline) {
			t.Fatalf("the import never became %s: %v", status, view)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestImportsBeyondTheWorkerLimitWaitInOrderAndCanBeCancelled(t *testing.T) {
	t.Parallel()
	e, fake, ada := connectedFixture(t)
	_, release := blockingBoard(t, fake, fakeBoard(fakeBoardOne, "Slow board"))
	request := obj{"boards": []obj{{"trello_id": fakeBoardOne}}}
	users := []*client{ada, e.register("bob"), e.register("cy"), e.register("dan")}
	for _, user := range users[1:] {
		user.connectTrello()
	}

	// Two workers: the first two imports run, the others queue up.
	users[0].expect(http.StatusAccepted, "POST", "/api/import/trello/imports", request)
	users[1].expect(http.StatusAccepted, "POST", "/api/import/trello/imports", request)
	waitForStatus(t, users[0], "running")
	waitForStatus(t, users[1], "running")
	cy := users[2].expect(http.StatusAccepted, "POST", "/api/import/trello/imports", request)
	dan := users[3].expect(http.StatusAccepted, "POST", "/api/import/trello/imports", request)
	if cy["status"] != "queued" || cy["queue_position"] != 1.0 || dan["queue_position"] != 2.0 {
		t.Fatalf("queued imports: %v %v", cy, dan)
	}

	// A waiting import can be cancelled at once; its token goes with it.
	cancelled := users[3].expect(http.StatusOK, "POST", "/api/import/trello/imports/"+id(dan)+"/cancel", nil)
	if cancelled["status"] != "cancelled" {
		t.Fatalf("cancelled while waiting: %v", cancelled)
	}
	if users[3].expect(http.StatusOK, "GET", "/api/import/trello/account", nil)["connected"] != false {
		t.Error("the token of a cancelled import must be deleted")
	}
	users[3].expect(http.StatusConflict, "POST", "/api/import/trello/imports/"+id(dan)+"/cancel", nil)
	users[0].expect(http.StatusNotFound, "POST", "/api/import/trello/imports/"+id(dan)+"/cancel", nil)

	release()
	for _, user := range users[:3] {
		if view := waitForImport(t, user); view["status"] != "done" {
			t.Errorf("import: %v", view)
		}
	}
}

func TestStartingImportsIsRateLimitedPerUser(t *testing.T) {
	t.Parallel()
	_, fake, ada := connectedFixture(t)
	serveBoard(t, fake, fakeBoard(fakeBoardOne, "Board"), "http://127.0.0.1:1")
	request := obj{"boards": []obj{{"trello_id": fakeBoardOne}}}

	for i := range 5 {
		if i > 0 {
			ada.connectTrello()
		}
		ada.expect(http.StatusAccepted, "POST", "/api/import/trello/imports", request)
		waitForImport(t, ada)
	}
	ada.connectTrello()
	ada.expect(http.StatusTooManyRequests, "POST", "/api/import/trello/imports", request)
}

func TestRunningImportStopsAfterTheBoardWhenCancelled(t *testing.T) {
	t.Parallel()
	_, fake, ada := connectedFixture(t)
	waitForBoardRequested, release := blockingBoard(t, fake, fakeBoard(fakeBoardOne, "First"))
	serveBoard(t, fake, fakeBoard(fakeBoardTwo, "Second"), "http://127.0.0.1:1")

	started := ada.expect(http.StatusAccepted, "POST", "/api/import/trello/imports", obj{
		"boards": []obj{{"trello_id": fakeBoardOne}, {"trello_id": fakeBoardTwo}},
	})
	waitForBoardRequested() // the first board is under way, so the stop comes after it
	waitForStatus(t, ada, "running")
	ada.expect(http.StatusOK, "POST", "/api/import/trello/imports/"+id(started)+"/cancel", nil)
	release()

	view := waitForImport(t, ada)
	boards := view["boards"].([]any)
	if view["status"] != "cancelled" || boards[0].(obj)["state"] != "done" || boards[1].(obj)["state"] != "pending" {
		t.Fatalf("cancelled import: %v", view)
	}
	if ada.expect(http.StatusOK, "GET", "/api/import/trello/account", nil)["connected"] != false {
		t.Error("the token must be gone after a cancelled import")
	}
}

func TestImportStopsWhenTheConnectionEnds(t *testing.T) {
	t.Parallel()
	_, fake, ada := connectedFixture(t)
	waitForBoardRequested, release := blockingBoard(t, fake, fakeBoard(fakeBoardOne, "First"))
	serveBoard(t, fake, fakeBoard(fakeBoardTwo, "Second"), "http://127.0.0.1:1")

	ada.expect(http.StatusAccepted, "POST", "/api/import/trello/imports", obj{
		"boards": []obj{{"trello_id": fakeBoardOne}, {"trello_id": fakeBoardTwo}},
	})
	waitForBoardRequested() // the first board is under way, so the stop comes after it
	waitForStatus(t, ada, "running")
	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/import/trello/connection", nil)
	release()

	view := waitForImport(t, ada)
	boards := view["boards"].([]any)
	if view["status"] != "failed" || !strings.Contains(view["error"].(string), "connection ended") || boards[1].(obj)["state"] != "pending" {
		t.Fatalf("import after a disconnect: %v", view)
	}
	if fake.served("/1/boards/"+fakeBoardTwo) != 0 {
		t.Error("Trello was asked for another board after the disconnect")
	}
}

func TestDownloadsStopAtTheImportBudget(t *testing.T) {
	t.Parallel()
	e, fake, ada := connectedFixture(t, trelloDownloadLimits(12, 1<<30))
	serveBoard(t, fake, fakeBoard(fakeBoardOne, "Board"), "http://127.0.0.1:1")

	ada.expect(http.StatusAccepted, "POST", "/api/import/trello/imports", obj{"boards": []obj{{"trello_id": fakeBoardOne}}})
	view := waitForImport(t, ada)
	if view["files_done"] != 1.0 || storedFiles(e) != 1 {
		t.Fatalf("only the 5 byte file fits the budget of 12 bytes: %v, %d stored", view, storedFiles(e))
	}
	var bytesRead int64
	if err := e.pool.QueryRow(context.Background(), `SELECT bytes_downloaded FROM trello_imports`).Scan(&bytesRead); err != nil {
		t.Fatal(err)
	}
	if bytesRead != 5 || dayUsed(t, e) != 5 {
		t.Errorf("bytes counted %d, taken from the day %d", bytesRead, dayUsed(t, e))
	}
}

func TestAFileThatLiesAboutItsSizeIsCutAndCounted(t *testing.T) {
	t.Parallel()
	e, fake, ada := connectedFixture(t)
	serveBoard(t, fake, fakeBoard(fakeBoardOne, "Board"), "http://127.0.0.1:1")

	ada.expect(http.StatusAccepted, "POST", "/api/import/trello/imports", obj{"boards": []obj{{"trello_id": fakeBoardOne}}})
	waitForImport(t, ada)
	// The small file (5 bytes) and the 2 MB file that announced 10 bytes: read up to one byte
	// beyond the announcement, which shows that it is too large.
	var bytesRead int64
	if err := e.pool.QueryRow(context.Background(), `SELECT bytes_downloaded FROM trello_imports`).Scan(&bytesRead); err != nil {
		t.Fatal(err)
	}
	// The budget settles exactly: what was read is what the day was charged, the probe byte
	// included, and the download that failed without reading anything was refunded in full.
	if bytesRead != 5+11 || dayUsed(t, e) != bytesRead {
		t.Errorf("bytes counted %d, taken from the day %d", bytesRead, dayUsed(t, e))
	}
}

func dayUsed(t *testing.T, e *env) int64 {
	t.Helper()
	var used int64
	if err := e.pool.QueryRow(context.Background(), `SELECT COALESCE(sum(used), 0) FROM trello_download_budget`).Scan(&used); err != nil {
		t.Fatal(err)
	}
	return used
}

func TestConcurrentReservationsNeverExceedTheDailyBudget(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	const dailyBudget = 100
	const attempts, size = 60, 7

	var wg sync.WaitGroup
	var succeeded atomic.Int32
	for range attempts {
		wg.Go(func() {
			isReserved, err := api.ReserveTrelloDailyBytes(context.Background(), e.pool, dailyBudget, size)
			if err != nil {
				t.Error(err)
			}
			if isReserved {
				succeeded.Add(1)
			}
		})
	}
	wg.Wait()
	if succeeded.Load() != 100/size || dayUsed(t, e) != int64(succeeded.Load())*size || dayUsed(t, e) > 100 {
		t.Errorf("%d reservations of %d bytes succeeded against 100, day used %d", succeeded.Load(), size, dayUsed(t, e))
	}
}

func TestTheDailyBudgetIsSharedByTheBoardsOfAnImport(t *testing.T) {
	t.Parallel()
	e, fake, ada := connectedFixture(t, trelloDownloadLimits(1<<30, 8))
	serveBoard(t, fake, fakeBoard(fakeBoardOne, "One"), "http://127.0.0.1:1")
	serveBoard(t, fake, fakeBoard(fakeBoardTwo, "Two"), "http://127.0.0.1:1")

	ada.expect(http.StatusAccepted, "POST", "/api/import/trello/imports", obj{"boards": []obj{{"trello_id": fakeBoardOne}, {"trello_id": fakeBoardTwo}}})
	view := waitForImport(t, ada)
	if view["files_done"] != 1.0 || storedFiles(e) != 1 {
		t.Fatalf("5 + 5 bytes do not fit a day's budget of 8: %v, %d stored", view, storedFiles(e))
	}
}

func TestQueuedImportFailsWhenItsConnectionExpiredWhileWaiting(t *testing.T) {
	t.Parallel()
	e, fake, ada := connectedFixture(t)
	_, release := blockingBoard(t, fake, fakeBoard(fakeBoardOne, "Slow board"))
	request := obj{"boards": []obj{{"trello_id": fakeBoardOne}}}
	bob, cy := e.register("bob"), e.register("cy")
	bob.connectTrello()
	cy.connectTrello()

	ada.expect(http.StatusAccepted, "POST", "/api/import/trello/imports", request)
	bob.expect(http.StatusAccepted, "POST", "/api/import/trello/imports", request)
	waitForStatus(t, ada, "running")
	waitForStatus(t, bob, "running")
	cy.expect(http.StatusAccepted, "POST", "/api/import/trello/imports", request)
	cy.expect(http.StatusConflict, "POST", "/api/import/trello/imports", request) // one waiting import per user

	if _, err := e.pool.Exec(context.Background(), `UPDATE trello_connections SET expires_at = now() - interval '1 second' WHERE user_id = $1`, cy.id); err != nil {
		t.Fatal(err)
	}
	release()
	view := waitForImport(t, cy)
	if view["status"] != "failed" || !strings.Contains(view["error"].(string), "while the import was waiting") {
		t.Fatalf("queued import with an expired connection: %v", view)
	}
}

func TestDownloadsStopAtTheDailyBudgetOfTheInstance(t *testing.T) {
	t.Parallel()
	const dailyBudget = 1
	if len(smallFileContent) <= dailyBudget {
		t.Fatal("the fake attachment must not fit the budget, or the test passes without it")
	}
	e, fake, ada := connectedFixture(t, trelloDownloadLimits(1<<30, dailyBudget))
	serveBoard(t, fake, fakeBoard(fakeBoardOne, "Board"), "http://127.0.0.1:1")

	ada.expect(http.StatusAccepted, "POST", "/api/import/trello/imports", obj{"boards": []obj{{"trello_id": fakeBoardOne}}})
	view := waitForImport(t, ada)
	if view["status"] != "done" || view["files_done"] != 0.0 || storedFiles(e) != 0 {
		t.Fatalf("nothing may be downloaded once the day's budget is spent: %v", view)
	}
}

func TestFilesOfABoardThatFailsAreDeleted(t *testing.T) {
	t.Parallel()
	e, fake, ada := connectedFixture(t)
	serveBoard(t, fake, fakeBoard(fakeBoardOne, "Board"), "http://127.0.0.1:1")
	bob := e.register("bob")
	bobsTeam := id(bob.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Bobs"}))

	// Ada is not in the team, so the board fails after its files were downloaded.
	ada.expect(http.StatusAccepted, "POST", "/api/import/trello/imports", obj{"boards": []obj{{"trello_id": fakeBoardOne, "team_id": bobsTeam}}})
	view := waitForImport(t, ada)
	if view["status"] != "failed" || view["boards"].([]any)[0].(obj)["state"] != "failed" {
		t.Fatalf("import: %v", view)
	}
	if storedFiles(e) != 0 {
		t.Error("files of a board that was not written stay in the store")
	}
	var staged int
	if err := e.pool.QueryRow(context.Background(), `SELECT cardinality(staged_keys) FROM trello_imports`).Scan(&staged); err != nil || staged != 0 {
		t.Errorf("staged keys left: %d, %v", staged, err)
	}
}

func TestFilesOfAWrittenBoardAreNotStagedAnyMore(t *testing.T) {
	t.Parallel()
	e, fake, ada := connectedFixture(t)
	serveBoard(t, fake, fakeBoard(fakeBoardOne, "Board"), "http://127.0.0.1:1")
	ada.expect(http.StatusAccepted, "POST", "/api/import/trello/imports", obj{"boards": []obj{{"trello_id": fakeBoardOne}}})
	waitForImport(t, ada)

	var staged int
	if err := e.pool.QueryRow(context.Background(), `SELECT cardinality(staged_keys) FROM trello_imports`).Scan(&staged); err != nil || staged != 0 || storedFiles(e) != 1 {
		t.Errorf("staged keys %d, stored files %d, %v", staged, storedFiles(e), err)
	}
}
