package api_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/config"
	"github.com/gentoomaniac/lanes/pkg/storage"
)

const (
	cardOneID   = "65a0000000000000000000c1"
	smallFileID = "65a0000000000000000000f1"
	bigFileID   = "65a0000000000000000000f2"
	liarFileID  = "65a0000000000000000000f3"
	hostileID   = "65a0000000000000000000f4"
)

// fakeBoard is a board as Trello's API answers for it: a list with one card carrying the
// attachments the tests care about.
func fakeBoard(boardID, name string, memberIDs ...string) obj {
	members := []obj{}
	for _, memberID := range memberIDs {
		members = append(members, obj{"id": memberID, "fullName": "Member " + memberID[len(memberID)-2:], "username": "member" + memberID[len(memberID)-2:]})
	}
	return obj{
		"id": boardID, "name": name, "prefs": obj{"backgroundColor": "#0079BF"},
		"labels": []obj{{"id": "65a0000000000000000000b1", "name": "Urgent", "color": "red"}},
		"lists":  []obj{{"id": "65a0000000000000000000a1", "name": "Todo", "pos": 1}},
		"cards": []obj{{
			"id": cardOneID, "name": "Write docs", "idList": "65a0000000000000000000a1", "pos": 1,
			"idLabels": []string{"65a0000000000000000000b1"}, "idMembers": memberIDs,
			"attachments": []obj{
				{"id": smallFileID, "name": "notes.txt", "isUpload": true, "bytes": 5, "url": "https://trello.com/1/cards/x"},
				{"id": bigFileID, "name": "huge.bin", "isUpload": true, "bytes": 5 << 20, "url": "https://trello.com/1/cards/y"},
				{"id": liarFileID, "name": "liar.bin", "isUpload": true, "bytes": 10, "url": "https://trello.com/1/cards/z"},
				{"id": hostileID, "name": "redirect.bin", "isUpload": true, "bytes": 10, "url": "https://trello.com/1/cards/w"},
				{"id": "65a0000000000000000000f5", "name": "Website", "isUpload": false, "url": "https://example.com/site"},
			},
		}},
		"checklists": []obj{{
			"id": "65a0000000000000000000d9", "idCard": cardOneID, "name": "Steps", "pos": 1,
			"checkItems": []obj{{"name": "one", "pos": 1, "state": "complete"}},
		}},
		"members": members,
		"actions": []obj{{
			"id": "65a0000000000000000000e9", "type": "commentCard", "date": "2026-01-01T10:00:00.000Z",
			"memberCreator": obj{"id": trelloAda, "fullName": "Ada"}, "data": obj{"text": "Looks good", "card": obj{"id": cardOneID}},
		}},
	}
}

// serveBoard makes the fake answer for the board, and for the downloads of its files.
// smallFileContent is what the fake Trello serves as the small attachment.
const smallFileContent = "hello"

func serveBoard(t *testing.T, fake *fakeTrello, board obj, elsewhere string) {
	t.Helper()
	fake.handle("/1/boards/"+board["id"].(string), func(w http.ResponseWriter, r *http.Request) { writeFakeJSON(w, board) })
	download := "/1/cards/" + cardOneID + "/attachments/"
	fake.handle(download+smallFileID+"/download/notes.txt", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, smallFileContent) })
	fake.handle(download+liarFileID+"/download/liar.bin", func(w http.ResponseWriter, r *http.Request) {
		w.Write(make([]byte, 2<<20)) // announced as 10 bytes, really 2 MB
	})
	fake.handle(download+hostileID+"/download/redirect.bin", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere+"/file", http.StatusFound)
	})
}

// waitForImport polls the latest import until it is not running any more.
func waitForImport(t *testing.T, c *client) obj {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		view := c.expect(http.StatusOK, "GET", "/api/import/trello/imports/latest", nil)
		if view["status"] != "running" && view["status"] != "queued" {
			return view
		}
		if time.Now().After(deadline) {
			t.Fatalf("the import did not finish: %v", view)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestAccountImportOfSeveralBoardsWithMappingAndFiles(t *testing.T) {
	t.Parallel()
	e, fake, ada := connectedFixture(t)
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("a download left Trello: %s", r.URL)
	}))
	defer elsewhere.Close()
	bob, dan := e.register("bob"), e.register("dan")
	teamID := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+teamID+"/members", obj{"user_id": bob.id, "role": "member"})

	serveBoard(t, fake, fakeBoard(fakeBoardOne, "Personal board", trelloBob, trelloCarol), elsewhere.URL)
	teamBoard := fakeBoard(fakeBoardTwo, "Team board", trelloBob, trelloCarol)
	fake.handle("/1/boards/"+fakeBoardTwo, func(w http.ResponseWriter, r *http.Request) { writeFakeJSON(w, teamBoard) })

	started := ada.expect(http.StatusAccepted, "POST", "/api/import/trello/imports", obj{
		"boards":  []obj{{"trello_id": fakeBoardOne, "team_id": nil}, {"trello_id": fakeBoardTwo, "team_id": teamID}},
		"mapping": obj{trelloBob: bob.id, trelloCarol: dan.id, trelloAda: nil},
	})
	if started["boards_total"] != 2.0 {
		t.Fatalf("started: %v", started)
	}
	view := waitForImport(t, ada)
	if view["status"] != "done" || view["boards_done"] != 2.0 || view["cards_done"] != 2.0 {
		t.Fatalf("finished import: %v", view)
	}
	boards := view["boards"].([]any)
	personal, team := boards[0].(obj), boards[1].(obj)
	if personal["state"] != "done" || personal["board_id"] == nil || personal["name"] != "Personal board" || personal["files"] != 1.0 {
		t.Fatalf("personal board: %v", personal)
	}

	// The small file arrived as an attachment of the card and can be downloaded.
	var attachmentID, filename, contentType string
	err := e.pool.QueryRow(context.Background(), `SELECT id, filename, content_type FROM attachments WHERE board_id = $1`, personal["board_id"]).
		Scan(&attachmentID, &filename, &contentType)
	if err != nil || filename != "notes.txt" {
		t.Fatalf("stored attachment: %q %v", filename, err)
	}
	resp, err := ada.http.Get(ada.url + "/api/attachments/" + attachmentID)
	if err != nil {
		t.Fatal(err)
	}
	content, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(content) != "hello" {
		t.Errorf("downloaded content %q", content)
	}

	// Everything else stays a link: over the limit, announced wrongly, redirected away, a plain link.
	card := ada.expect(http.StatusOK, "GET", "/api/boards/"+personal["board_id"].(string), nil)["cards"].([]any)[0].(obj)
	description := ada.expect(http.StatusOK, "GET", "/api/cards/"+id(card), nil)["description"].(string)
	for _, listed := range []string{"huge.bin", "liar.bin", "redirect.bin", "Website"} {
		if !strings.Contains(description, listed) {
			t.Errorf("%s should stay a link in the description: %s", listed, description)
		}
	}
	if strings.Contains(description, "notes.txt") {
		t.Errorf("the downloaded file is listed as a link too: %s", description)
	}
	warnings := strings.Join(toStrings(personal["warnings"]), "\n")
	if !strings.Contains(warnings, "2 files are larger") || !strings.Contains(warnings, "1 files could not be downloaded") {
		t.Errorf("warnings: %s", warnings)
	}

	// The importer owns the board and has no member row; the team's people edit through the team and get none either. One mapping, per board restricted: Dan is not in the team and is left out of the team board.
	membersOf := func(boardID any) int {
		var count int
		e.pool.QueryRow(context.Background(), `SELECT count(*) FROM board_members WHERE board_id = $1`, boardID).Scan(&count)
		return count
	}
	if membersOf(personal["board_id"]) != 2 || membersOf(team["board_id"]) != 0 {
		t.Errorf("board members: personal %d, team %d", membersOf(personal["board_id"]), membersOf(team["board_id"]))
	}
	if !strings.Contains(strings.Join(toStrings(team["warnings"]), "\n"), "not members of its team") {
		t.Errorf("the team board should say who was left out: %v", team["warnings"])
	}
	var visibility string
	e.pool.QueryRow(context.Background(), `SELECT visibility FROM boards WHERE id = $1`, team["board_id"]).Scan(&visibility)
	if visibility != "members" {
		t.Errorf("team board visibility %q", visibility)
	}

	// Done: the token is gone, and the boards count as imported.
	var connections int
	e.pool.QueryRow(context.Background(), `SELECT count(*) FROM trello_connections`).Scan(&connections)
	if connections != 0 {
		t.Error("the token must be deleted when the import finishes")
	}
	ada.expectStatus(http.StatusConflict, "GET", "/api/import/trello/boards", nil)
}

func toStrings(value any) []string {
	var texts []string
	for _, item := range value.([]any) {
		texts = append(texts, item.(string))
	}
	return texts
}

func TestAccountImportOneFailingBoardDoesNotStopTheOthers(t *testing.T) {
	t.Parallel()
	_, fake, ada := connectedFixture(t)
	serveBoard(t, fake, fakeBoard(fakeBoardTwo, "Second"), "http://127.0.0.1:1")
	// The first board is not served at all: Trello answers 404 for it.

	ada.expect(http.StatusAccepted, "POST", "/api/import/trello/imports", obj{
		"boards": []obj{{"trello_id": fakeBoardOne}, {"trello_id": fakeBoardTwo}},
	})
	view := waitForImport(t, ada)
	boards := view["boards"].([]any)
	if view["status"] != "done_with_errors" || boards[0].(obj)["state"] != "failed" || boards[0].(obj)["error"] == "" || boards[1].(obj)["state"] != "done" {
		t.Fatalf("import: %v", view)
	}
	if view["boards_done"] != 2.0 {
		t.Errorf("a failed board counts as handled: %v", view)
	}
}

func TestAccountImportAllowsOneRunningImportPerUser(t *testing.T) {
	t.Parallel()
	e, fake, ada := connectedFixture(t)
	release := make(chan struct{})
	board := fakeBoard(fakeBoardOne, "Slow board")
	fake.handle("/1/boards/"+fakeBoardOne, func(w http.ResponseWriter, r *http.Request) {
		<-release
		writeFakeJSON(w, board)
	})
	request := obj{"boards": []obj{{"trello_id": fakeBoardOne}}}

	ada.expect(http.StatusAccepted, "POST", "/api/import/trello/imports", request)
	ada.expect(http.StatusConflict, "POST", "/api/import/trello/imports", request)

	// Another user is not held back.
	bob := e.register("bob")
	bob.connectTrello()
	bob.expect(http.StatusAccepted, "POST", "/api/import/trello/imports", request)

	close(release)
	if view := waitForImport(t, ada); view["status"] != "done" {
		t.Fatalf("import: %v", view)
	}
	waitForImport(t, bob)
	// The user can import again once the first one is over.
	ada.connectTrello()
	ada.expect(http.StatusAccepted, "POST", "/api/import/trello/imports", request)
	waitForImport(t, ada)
}

func TestAccountImportNeedsAValidRequestAndAConnection(t *testing.T) {
	t.Parallel()
	e, _, ada := connectedFixture(t)
	other := obj{"boards": []obj{{"trello_id": fakeBoardOne}}}

	e.register("bob").expect(http.StatusConflict, "POST", "/api/import/trello/imports", other)
	ada.expect(http.StatusBadRequest, "POST", "/api/import/trello/imports", obj{"boards": []obj{}})
	ada.expect(http.StatusBadRequest, "POST", "/api/import/trello/imports", obj{"boards": []obj{{"trello_id": "../x"}}})
	ada.expect(http.StatusBadRequest, "POST", "/api/import/trello/imports", obj{"boards": []obj{{"trello_id": fakeBoardOne}, {"trello_id": fakeBoardOne}}})
	tooMany := make([]obj, 51)
	for i := range tooMany {
		tooMany[i] = obj{"trello_id": "65a0000000000000000001" + string(rune('a'+i/10)) + string(rune('0'+i%10))}
	}
	ada.expect(http.StatusBadRequest, "POST", "/api/import/trello/imports", obj{"boards": tooMany})

	if _, err := e.pool.Exec(context.Background(), `UPDATE trello_connections SET expires_at = now() - interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	ada.expect(http.StatusConflict, "POST", "/api/import/trello/imports", other)
}

func TestAccountImportOfAnotherUserIsInvisible(t *testing.T) {
	t.Parallel()
	e, fake, ada := connectedFixture(t)
	serveBoard(t, fake, fakeBoard(fakeBoardOne, "Mine"), "http://127.0.0.1:1")
	started := ada.expect(http.StatusAccepted, "POST", "/api/import/trello/imports", obj{"boards": []obj{{"trello_id": fakeBoardOne}}})
	waitForImport(t, ada)

	bob := e.register("bob")
	bob.expect(http.StatusNotFound, "GET", "/api/import/trello/imports/"+id(started), nil)
	var latest *obj
	if status := bob.do("GET", "/api/import/trello/imports/latest", nil, &latest); status != http.StatusOK || latest != nil {
		t.Errorf("bob never imported, his latest import is null: %d %v", status, latest)
	}
}

func TestImportsLeftByARestartAreFailedWithAMessage(t *testing.T) {
	t.Parallel()
	e, _, ada := connectedFixture(t)
	bob := e.register("bob")
	cleo := e.register("cleo")
	// A staged file that nobody took over: failing the import has to delete it.
	staleKey := "0123456789abcdef0123456789abcdef"
	if err := os.MkdirAll(filepath.Join(e.filesDir, staleKey[:2]), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.filesDir, staleKey[:2], staleKey), []byte("orphan"), 0o644); err != nil {
		t.Fatal(err)
	}
	insert := `INSERT INTO trello_imports (user_id, status, boards, staged_keys) VALUES ($1, $2, '[]', $3)`
	for _, row := range []struct {
		user   *client
		status string
		staged []string
	}{{ada, "running", []string{staleKey}}, {bob, "queued", []string{}}, {cleo, "done", []string{}}} {
		if _, err := e.pool.Exec(t.Context(), insert, row.user.id, row.status, row.staged); err != nil {
			t.Fatal(err)
		}
	}

	store, err := storage.NewFilesystem(e.filesDir, 0)
	if err != nil {
		t.Fatal(err)
	}
	api.New(t.Context(), e.pool, config.Config{RegistrationMode: config.RegistrationOpen, MaxUploadMB: 1}, store) // the server restarts

	for _, user := range []*client{ada, bob} {
		view := user.expect(http.StatusOK, "GET", "/api/import/trello/imports/latest", nil)
		if view["status"] != "failed" || !strings.Contains(view["error"].(string), "interrupted by a server restart") {
			t.Errorf("%s: interrupted import: %v", user.id, view)
		}
	}
	if ada.expect(http.StatusOK, "GET", "/api/import/trello/account", nil)["connected"] != false {
		t.Error("the token of an interrupted import must be deleted")
	}
	if storedFiles(e) != 0 {
		t.Error("the staged file of an interrupted import must be deleted")
	}
	if status := cleo.expect(http.StatusOK, "GET", "/api/import/trello/imports/latest", nil)["status"]; status != "done" {
		t.Errorf("a finished import must stay as it was: %v", status)
	}
}
