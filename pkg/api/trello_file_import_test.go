package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// uploadTrello posts the export (and the options as JSON, if not nil) as a multipart form.
func (c *client) uploadTrello(path string, export []byte, options any) (int, obj) {
	c.t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if options != nil {
		field, _ := form.CreateFormField("options")
		if err := json.NewEncoder(field).Encode(options); err != nil {
			c.t.Fatal(err)
		}
	}
	file, _ := form.CreateFormFile("file", "board.json")
	file.Write(export)
	form.Close()

	req, err := http.NewRequest("POST", c.url+path, &body)
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("X-Requested-With", "lanes")
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out obj
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// importTrelloFile imports the export and returns the status, the board and the warnings of the
// answer. Failed imports have no board.
func (c *client) importTrelloFile(export []byte, options any) (int, obj, []string) {
	c.t.Helper()
	status, result := c.uploadTrello("/api/import/trello", export, options)
	board, _ := result["board"].(obj)
	if status != http.StatusCreated {
		board = result
	}
	return status, board, toStrings(result["warnings"])
}

func trelloFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("../../testdata/trello/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

const (
	trelloAda   = "65a0000000000000000000d1"
	trelloBob   = "65a0000000000000000000d2"
	trelloCarol = "65a0000000000000000000d3"
)

func TestTrelloPreviewSuggestsUsersAndCountsWhatWillBeImported(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	e.register("bobbuilder")
	ada.expect(http.StatusOK, "PATCH", "/api/me", obj{"name": "Ada Example"})

	status, preview := ada.uploadTrello("/api/import/trello/preview", trelloFixture(t, "board.json"), nil)
	if status != http.StatusOK {
		t.Fatalf("status %d: %v", status, preview)
	}
	if preview["board_name"] != "Website Relaunch" || preview["is_public"] != true {
		t.Fatalf("preview %v", preview)
	}
	summary := objOf(t, preview, "summary")
	if summary["cards"] != 5.0 || summary["comments"] != 3.0 || summary["lists"] != 4.0 {
		t.Fatalf("summary %v", summary)
	}
	suggestionsOf := map[string]int{}
	for _, member := range objsOf(t, preview, "members") {
		suggestionsOf[strOf(t, member, "id")] = len(listOf(t, member, "suggestions"))
	}
	if suggestionsOf[trelloAda] != 1 || suggestionsOf[trelloBob] != 1 || suggestionsOf[trelloCarol] != 0 {
		t.Fatalf("suggestions %v: Ada by name, Bob by email, Carol none", suggestionsOf)
	}
	if len(listOf(t, preview, "warnings")) == 0 {
		t.Fatal("the fixture has warnings")
	}
	var boards int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM boards`).Scan(&boards); err != nil || boards != 0 {
		t.Fatalf("a preview creates nothing: %d boards, %v", boards, err)
	}
}

func TestTrelloImportCreatesTheBoardWithEverything(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")

	status, board, _ := ada.importTrelloFile(trelloFixture(t, "board.json"),
		obj{"mapping": obj{trelloBob: bob.id, trelloCarol: nil}})
	if status != http.StatusCreated {
		t.Fatalf("status %d: %v", status, board)
	}
	if board["title"] != "Website Relaunch" || board["visibility"] != "members" || board["background"] != "color:#2b6a99" || board["owner_user_id"] != ada.id || board["created_by"] != ada.id {
		t.Fatalf("board %v", board)
	}

	view := ada.expect(http.StatusOK, "GET", "/api/boards/"+id(board), nil)
	if len(listOf(t, view, "labels")) != 6 || len(listOf(t, view, "lists")) != 3 || len(listOf(t, view, "cards")) != 3 {
		t.Fatalf("labels, visible lists and visible cards: %d %d %d (archived ones are hidden)",
			len(listOf(t, view, "labels")), len(listOf(t, view, "lists")), len(listOf(t, view, "cards")))
	}
	members := map[string]string{}
	for _, member := range objsOf(t, view, "members") {
		members[strOf(t, member, "user_id")] = strOf(t, member, "role")
	}
	if members[ada.id] != "owner" || members[bob.id] != "editor" || len(members) != 2 {
		t.Fatalf("members %v", members)
	}
	bob.expect(http.StatusOK, "GET", "/api/boards/"+id(board), nil)

	var launchID string
	for _, card := range objsOf(t, view, "cards") {
		if card["title"] == "Write launch plan" {
			launchID = id(card)
		}
	}
	card := ada.expect(http.StatusOK, "GET", "/api/cards/"+launchID, nil)
	if len(listOf(t, card, "checklists")) != 2 || len(listOf(t, card, "members")) != 1 || len(listOf(t, card, "labels")) != 2 {
		t.Fatalf("card %v", card)
	}
	comments := listOf(t, card, "comments")
	if len(comments) != 2 {
		t.Fatalf("comments %v", comments)
	}
	first := comments[0].(obj)
	createdAt, _ := time.Parse(time.RFC3339, strOf(t, first, "created_at"))
	if first["user_id"] != ada.id || !createdAt.Equal(time.Date(2026, 1, 3, 9, 15, 0, 0, time.UTC)) ||
		first["body"] != "*Originally by Carol Unmapped*\n\nCan we launch before the 20th?" {
		t.Fatalf("comment of an unmapped author: %v", first)
	}

	var kind string
	err := e.pool.QueryRow(context.Background(), `SELECT kind FROM activity WHERE board_id = $1`, id(board)).Scan(&kind)
	if err != nil || kind != "board_imported" {
		t.Fatalf("activity %q, %v", kind, err)
	}
}

func TestTrelloImportIntoATeam(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	cy := e.register("cy")
	teamID := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+teamID+"/members", obj{"user_id": bob.id, "role": "member"})
	export := trelloFixture(t, "board.json")

	if status, _ := cy.uploadTrello("/api/import/trello", export, obj{"owner_team_id": teamID}); status != http.StatusNotFound {
		t.Fatalf("a non-member of the team gets the same answer as for creating a board: %d", status)
	}
	if status, _ := ada.uploadTrello("/api/import/trello", export, obj{"owner_team_id": teamID, "mapping": obj{trelloBob: cy.id}}); status != http.StatusBadRequest {
		t.Fatalf("mapping to a user outside the team: %d", status)
	}

	status, board, _ := bob.importTrelloFile(export, obj{"owner_team_id": teamID, "mapping": obj{trelloAda: ada.id}})
	if status != http.StatusCreated || board["visibility"] != "members" || board["owner_team_id"] != teamID || board["owner_user_id"] != nil {
		t.Fatalf("team import: %d %v", status, board)
	}
	status, external, _ := ada.importTrelloFile(export, obj{"owner_team_id": teamID, "visibility": "world"})
	if status != http.StatusCreated || external["visibility"] != "world" {
		t.Fatalf("external import: %d %v", status, external)
	}
}

func TestTrelloImportRejectsBadRequests(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	export := trelloFixture(t, "board.json")

	if status, _ := ada.uploadTrello("/api/import/trello", []byte("not json"), nil); status != http.StatusBadRequest {
		t.Fatalf("not JSON: %d", status)
	}
	for name, options := range map[string]obj{
		"unknown user":               {"mapping": obj{trelloAda: "00000000-0000-4000-8000-000000000000"}},
		"malformed user":             {"mapping": obj{trelloAda: "nobody"}},
		"mapping of the wrong shape": {"mapping": "x"},
	} {
		if status, _ := ada.uploadTrello("/api/import/trello", export, options); status != http.StatusBadRequest {
			t.Errorf("%s: status %d", name, status)
		}
	}
	ada.expect(http.StatusBadRequest, "POST", "/api/import/trello", obj{"title": "JSON is not accepted"})
	e.newClient().expect(http.StatusUnauthorized, "POST", "/api/import/trello/preview", nil)

	var boards int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM boards`).Scan(&boards); err != nil || boards != 0 {
		t.Fatalf("failed imports leave no board: %d, %v", boards, err)
	}
}

func TestTrelloImportMapsAnUpperCaseUserID(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")

	status, board, _ := ada.importTrelloFile(trelloFixture(t, "board.json"), obj{"mapping": obj{trelloBob: strings.ToUpper(bob.id)}})
	if status != http.StatusCreated {
		t.Fatalf("status %d: %v", status, board)
	}
	view := ada.expect(http.StatusOK, "GET", "/api/boards/"+id(board), nil)
	members := map[string]string{}
	for _, member := range objsOf(t, view, "members") {
		members[strOf(t, member, "user_id")] = strOf(t, member, "role")
	}
	if members[bob.id] != "editor" {
		t.Fatalf("members %v: Bob should be mapped", members)
	}
}
