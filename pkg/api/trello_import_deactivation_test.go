package api_test

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// waitForImportEnd polls the database, because a deactivated user cannot ask the API.
func waitForImportEnd(t *testing.T, e *env, userID string) (status string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		err := e.pool.QueryRow(context.Background(), `SELECT status FROM trello_imports WHERE user_id = $1`, userID).Scan(&status)
		if err != nil {
			t.Fatal(err)
		}
		if status != "running" && status != "queued" {
			return status
		}
		if time.Now().After(deadline) {
			t.Fatalf("the import is still %s", status)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func countRows(t *testing.T, e *env, query string, args ...any) (count int) {
	t.Helper()
	if err := e.pool.QueryRow(context.Background(), query, args...).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestDeactivatingAUserStopsTheirRunningTrelloImport(t *testing.T) {
	t.Parallel()
	e, fake, admin := connectedFixture(t)
	bob := e.register("bob")
	bob.connectTrello()
	waitForBoardRequested, release := blockingBoard(t, fake, fakeBoard(fakeBoardOne, "Slow board"))
	bob.expect(http.StatusAccepted, "POST", "/api/import/trello/imports", obj{"boards": []obj{{"trello_id": fakeBoardOne}}})
	waitForBoardRequested()

	admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+bob.id, obj{"deactivated": true})
	release()

	if status := waitForImportEnd(t, e, bob.id); status == "done" || status == "done_with_errors" {
		t.Fatalf("the import of a deactivated user ended as %s", status)
	}
	if boards := countRows(t, e, `SELECT count(*) FROM boards WHERE created_by = $1`, bob.id); boards != 0 {
		t.Fatalf("a deactivated user's import wrote %d boards", boards)
	}
	if connections := countRows(t, e, `SELECT count(*) FROM trello_connections WHERE user_id = $1`, bob.id); connections != 0 {
		t.Fatal("the stored Trello connection should be gone")
	}
}

func TestDeactivatingAUserCancelsTheirQueuedTrelloImport(t *testing.T) {
	t.Parallel()
	e, _, admin := connectedFixture(t)
	bob := e.register("bob")
	bob.connectTrello()
	// A queued import that no worker has picked up yet.
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO trello_imports (user_id, status, boards) VALUES ($1, 'queued', '[]')`, bob.id); err != nil {
		t.Fatal(err)
	}

	admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+bob.id, obj{"deactivated": true})

	if status := waitForImportEnd(t, e, bob.id); status != "cancelled" {
		t.Fatalf("status %s", status)
	}
	if connections := countRows(t, e, `SELECT count(*) FROM trello_connections WHERE user_id = $1`, bob.id); connections != 0 {
		t.Fatal("the stored Trello connection should be gone")
	}
}

// The check in the writing transaction is what holds when the deactivation did not reach the
// import first: here the flag is set behind the application's back.
func TestImportTransactionRefusesADeactivatedImporter(t *testing.T) {
	t.Parallel()
	e, fake, _ := connectedFixture(t)
	bob := e.register("bob")
	bob.connectTrello()
	waitForBoardRequested, release := blockingBoard(t, fake, fakeBoard(fakeBoardOne, "Slow board"))
	bob.expect(http.StatusAccepted, "POST", "/api/import/trello/imports", obj{"boards": []obj{{"trello_id": fakeBoardOne}}})
	waitForBoardRequested()

	if _, err := e.pool.Exec(context.Background(), `UPDATE users SET deactivated = true WHERE id = $1`, bob.id); err != nil {
		t.Fatal(err)
	}
	release()

	if status := waitForImportEnd(t, e, bob.id); status != "failed" {
		t.Fatalf("status %s", status)
	}
	if boards := countRows(t, e, `SELECT count(*) FROM boards WHERE created_by = $1`, bob.id); boards != 0 {
		t.Fatalf("a deactivated user's import wrote %d boards", boards)
	}
}
