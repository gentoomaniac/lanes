package api_test

import (
	"context"
	"net/http"
	"testing"
)

const (
	fakeBoardOne = "65a000000000000000000001" // the id of testdata/trello/board.json
	fakeBoardTwo = "65a000000000000000000002"
)

// connectedFixture is a server with a fake Trello and a user who is connected to it.
func connectedFixture(t *testing.T) (*env, *fakeTrello, *client) {
	t.Helper()
	fake := newFakeTrello(t)
	e := newEnvWithConfig(t, fake.config())
	ada := e.register("ada")
	ada.expect(http.StatusOK, "PUT", "/api/import/trello/connection", obj{"token": fakeTrelloToken})
	return e, fake, ada
}

func TestTrelloBoardListingMarksImportedBoards(t *testing.T) {
	e, fake, ada := connectedFixture(t)
	fake.handle("/1/members/me/boards", func(w http.ResponseWriter, r *http.Request) {
		writeFakeJSON(w, []obj{
			{
				"id": fakeBoardOne, "name": "Website Relaunch", "closed": false, "dateLastActivity": "2026-12-01T10:00:00.000Z",
				"organization": obj{"id": "65a0000000000000000000aa", "displayName": "Acme"},
			},
			{"id": fakeBoardTwo, "name": "Old stuff", "closed": true, "organization": nil},
		})
	})

	listing := ada.expectList(http.StatusOK, "GET", "/api/import/trello/boards", nil)
	if len(listing) != 2 || listing[0]["workspace_name"] != "Acme" || listing[1]["workspace_name"] != nil || listing[1]["closed"] != true {
		t.Fatalf("listing %v", listing)
	}
	if listing[0]["imported_board_id"] != nil || listing[0]["last_activity"] == nil {
		t.Fatalf("nothing is imported yet: %v", listing[0])
	}

	// A JSON file import of the same Trello board counts as imported, for its owner only.
	status, board := ada.uploadTrello("/api/import/trello", trelloFixture(t, "board.json"), obj{})
	if status != http.StatusCreated {
		t.Fatalf("import: %d %v", status, board)
	}
	listing = ada.expectList(http.StatusOK, "GET", "/api/import/trello/boards", nil)
	if listing[0]["imported_board_id"] != id(board) || listing[1]["imported_board_id"] != nil {
		t.Fatalf("imported marks: %v", listing)
	}

	bob := e.register("bob")
	bob.expect(http.StatusOK, "PUT", "/api/import/trello/connection", obj{"token": fakeTrelloToken})
	if bobsListing := bob.expectList(http.StatusOK, "GET", "/api/import/trello/boards", nil); bobsListing[0]["imported_board_id"] != nil {
		t.Errorf("bob sees a board he is not a member of as imported: %v", bobsListing[0])
	}
}

func TestImportRecordsTheTrelloIDOfEveryObject(t *testing.T) {
	e := newEnv(t)
	ada := e.register("ada")
	status, board := ada.uploadTrello("/api/import/trello", trelloFixture(t, "board.json"), obj{})
	if status != http.StatusCreated {
		t.Fatalf("import: %d %v", status, board)
	}
	counts := map[string]int{}
	rows, err := e.pool.Query(context.Background(), `SELECT kind, count(*) FROM trello_objects WHERE board_id = $1 GROUP BY kind`, id(board))
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var kind string
		var count int
		if err := rows.Scan(&kind, &count); err != nil {
			t.Fatal(err)
		}
		counts[kind] = count
	}
	if counts["board"] != 1 || counts["list"] != 4 || counts["card"] != 5 || counts["label"] != 6 || counts["checklist"] == 0 {
		t.Fatalf("recorded objects: %v", counts)
	}
}

func TestTrelloBoardsNeedAConnectionAndReportTrelloFailures(t *testing.T) {
	e, fake, ada := connectedFixture(t)
	e.register("bob").expectStatus(http.StatusConflict, "GET", "/api/import/trello/boards", nil)

	fake.handle("/1/members/me/boards", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "boom", http.StatusInternalServerError) })
	ada.expectStatus(http.StatusBadGateway, "GET", "/api/import/trello/boards", nil)

	fake.handle("/1/members/me/boards", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "expired", http.StatusUnauthorized) })
	ada.expectStatus(http.StatusConflict, "GET", "/api/import/trello/boards", nil)
}

func TestTrelloMemberPreviewMergesTheMembersOfAllBoards(t *testing.T) {
	_, fake, ada := connectedFixture(t)
	fake.handle("/1/boards/"+fakeBoardOne+"/members", func(w http.ResponseWriter, r *http.Request) {
		writeFakeJSON(w, []obj{{"id": trelloAda, "fullName": "Ada Example", "username": "ada"}, {"id": trelloBob, "fullName": "Bob", "username": "bob"}})
	})
	fake.handle("/1/boards/"+fakeBoardTwo+"/members", func(w http.ResponseWriter, r *http.Request) {
		writeFakeJSON(w, []obj{{"id": trelloBob, "fullName": "Bob", "username": "bob"}, {"id": trelloCarol, "fullName": "Carol", "username": "carol"}})
	})

	members := ada.expectList(http.StatusOK, "POST", "/api/import/trello/members", obj{"board_ids": []string{fakeBoardOne, fakeBoardTwo}})
	if len(members) != 3 {
		t.Fatalf("Bob is on both boards and listed once: %v", members)
	}
	ada.expectStatus(http.StatusBadRequest, "POST", "/api/import/trello/members", obj{"board_ids": []string{}})
	ada.expectStatus(http.StatusNotFound, "POST", "/api/import/trello/members", obj{"board_ids": []string{"not-a-board"}})
}
