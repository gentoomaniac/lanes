package api_test

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// exportResponse is what POST /api/me/export answered.
type exportResponse struct {
	status int
	header http.Header
	body   []byte
	// err is the error of reading the body: an export that was cut ends the connection.
	err error
}

// export asks for the personal data export with the CSRF header.
func (c *client) export() exportResponse {
	c.t.Helper()
	req, err := http.NewRequest("POST", c.url+"/api/me/export", nil)
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("X-Requested-With", "lanes")
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return exportResponse{status: resp.StatusCode, header: resp.Header, body: body, err: err}
}

// exportFile asks for the export and decodes the complete file.
func (c *client) exportFile() obj {
	c.t.Helper()
	got := c.export()
	if got.status != http.StatusOK || got.err != nil {
		c.t.Fatalf("export: status %d, %v, %s", got.status, got.err, got.body)
	}
	var file obj
	if err := json.Unmarshal(got.body, &file); err != nil {
		c.t.Fatalf("the export is not JSON: %v\n%s", err, got.body)
	}
	return file
}

// exportFixture is a person with data of every section, and others whose data must stay out of
// their file: zebulon (a team mate, a board owner) and quillfeather (an account an admin made).
type exportFixture struct {
	e                          *env
	ada, zebulon, quillfeather *client
	adaToken                   string
	teamID, teamBoard          string
	leftBoard, leftCard        string
	personalBoard              string
	pushEndpoint               string
}

// Ada is the first account, so an instance admin. The names are words that appear nowhere else in
// a file, so that a string scan finds a leak.
func newExportFixture(t *testing.T, options ...envOption) exportFixture {
	t.Helper()
	e := newPushEnvWith(t, options...)
	f := exportFixture{e: e, ada: e.register("ada"), zebulon: e.register("zebulon")}

	f.teamID = id(f.ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	f.ada.expect(http.StatusCreated, "POST", "/api/teams/"+f.teamID+"/members", obj{"user_id": f.zebulon.id, "role": "member"})
	f.teamBoard = createBoard(f.ada, obj{"title": "Sprint", "owner_team_id": f.teamID})
	card := createCard(f.ada, createList(f.ada, f.teamBoard, "Todo"), "Plan")
	f.ada.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "ada-comment-one"})
	f.zebulon.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "zebulon-secret-comment @user:" + f.ada.id})
	f.ada.say(f.ada.channelNamed("Crew"), "ada-chat-line")
	f.zebulon.say(f.ada.channelNamed("Crew"), "zebulon-chat-line")
	f.personalBoard = createBoard(f.ada, obj{"title": "Ada private"})

	// Ada edits a board of zebulon and writes there; zebulon then removes her from it.
	f.leftBoard = createBoard(f.zebulon, obj{"title": "Left behind"})
	f.zebulon.expect(http.StatusCreated, "POST", "/api/boards/"+f.leftBoard+"/members", obj{"user_id": f.ada.id, "role": "editor"})
	f.leftCard = createCard(f.zebulon, createList(f.zebulon, f.leftBoard, "Left list"), "Left card")
	f.ada.expect(http.StatusCreated, "POST", "/api/cards/"+f.leftCard+"/comments", obj{"body": "ada-left-comment"})
	f.ada.say(f.ada.channelNamed("Left behind"), "ada-left-chat")
	f.zebulon.expect(http.StatusCreated, "POST", "/api/cards/"+f.leftCard+"/comments", obj{"body": "zebulon-left-comment @user:" + f.ada.id})
	f.zebulon.expect(http.StatusNoContent, "DELETE", "/api/boards/"+f.leftBoard+"/members/"+f.ada.id, nil)

	// An admin made a second person and put them on the team and on a board.
	created := f.ada.expect(http.StatusCreated, "POST", "/api/admin/users",
		obj{"email": "quillfeather@example.com", "name": "Quillfeather", "password": "temporary-pass"})
	f.quillfeather = e.newClient()
	f.quillfeather.id = id(created)
	f.ada.expect(http.StatusCreated, "POST", "/api/teams/"+f.teamID+"/members", obj{"user_id": f.quillfeather.id, "role": "member"})
	f.ada.expect(http.StatusCreated, "POST", "/api/boards/"+f.personalBoard+"/members", obj{"user_id": f.quillfeather.id, "role": "viewer"})

	f.adaToken = strOf(t, f.ada.expect(http.StatusCreated, "POST", "/api/me/tokens", obj{"name": "ci"}), "token")
	f.pushEndpoint = fcmEndpoint("ada-device")
	f.ada.addDevice(t, f.pushEndpoint, obj{"label": "ignored"})
	f.ada.expect(http.StatusOK, "PATCH", "/api/me", obj{"theme": "dark"})
	return f
}

// scrub replaces what differs between runs: ids and times.
var (
	uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	timePattern = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?Z$`)
)

func TestPersonalExportHasThePlannedShape(t *testing.T) {
	t.Parallel()
	f := newExportFixture(t)
	got := f.ada.export()
	if got.status != http.StatusOK || got.err != nil {
		t.Fatalf("export: %d %v %s", got.status, got.err, got.body)
	}
	if disposition := got.header.Get("Content-Disposition"); !regexp.MustCompile(`^attachment; filename="lanes-export-\d{4}-\d\d-\d\d\.json"$`).MatchString(disposition) {
		t.Errorf("Content-Disposition: %q", disposition)
	}
	if got.header.Get("Content-Type") != "application/json" || got.header.Get("Cache-Control") != "no-store" || got.header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("headers: %v", got.header)
	}

	// The members are in the planned order: format and version first, meta with complete last.
	keys := topLevelKeys(t, got.body)
	wantStart := []string{"format", "version", "exported_at", "instance", "account", "settings"}
	if strings.Join(keys[:len(wantStart)], ",") != strings.Join(wantStart, ",") || keys[len(keys)-1] != "meta" {
		t.Errorf("keys: %v", keys)
	}
	var file obj
	if err := json.Unmarshal(got.body, &file); err != nil {
		t.Fatal(err)
	}
	if file["format"] != "lanes-personal-export" || numOf(t, file, "version") != 1 {
		t.Errorf("format and version: %v %v", file["format"], file["version"])
	}
	meta := objOf(t, file, "meta")
	if meta["complete"] != true || len(listOf(t, meta, "truncated")) != 0 {
		t.Errorf("meta: %v", meta)
	}
	if !strings.HasSuffix(strings.TrimSpace(string(got.body)), `"complete":true}}`) {
		t.Errorf("complete is not the last key: ...%s", got.body[len(got.body)-80:])
	}

	scrubbed := scrubExport(file)
	var prettyFile strings.Builder
	encoder := json.NewEncoder(&prettyFile)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(scrubbed); err != nil {
		t.Fatal(err)
	}
	pretty := []byte(prettyFile.String())
	const golden = "testdata/personal_export.json"
	if os.Getenv("UPDATE_SNAPSHOTS") != "" {
		if err := os.WriteFile(golden, pretty, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if string(pretty) != string(want) {
		t.Fatalf("the personal export changed; compare with %s (UPDATE_SNAPSHOTS=1 rewrites it):\n%s", golden, pretty)
	}
}

// topLevelKeys returns the keys of the file's top-level object in the order they were written.
func topLevelKeys(t *testing.T, body []byte) []string {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	if _, err := decoder.Token(); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, key.(string))
		var skipped json.RawMessage
		if err := decoder.Decode(&skipped); err != nil {
			t.Fatal(err)
		}
	}
	return keys
}

// scrubExport replaces every id by its number of first appearance and every time by a mark, so
// that the golden file pins the keys and values and not the clock.
func scrubExport(file obj) any {
	ids := map[string]string{}
	var walk func(value any) any
	walk = func(value any) any {
		switch v := value.(type) {
		case map[string]any:
			for _, key := range slices.Sorted(maps.Keys(v)) {
				v[key] = walk(v[key])
			}
		case []any:
			for i, inner := range v {
				v[i] = walk(inner)
			}
		case string:
			switch {
			case uuidPattern.MatchString(v):
				if _, seen := ids[v]; !seen {
					ids[v] = fmt.Sprintf("<id %d>", len(ids)+1)
				}
				return ids[v]
			case timePattern.MatchString(v):
				return "<time>"
			}
		}
		return value
	}
	return walk(file)
}
