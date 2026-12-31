package api_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
)

// logBoard is a board whose log a test reads: the owner does the changes, and an editor who
// watches the board would be told of any of them that notified.
type logBoard struct {
	boardFixture
	e       *env
	watcher *client
}

func newLogBoard(t *testing.T) logBoard {
	e := newEnv(t)
	f := newBoardFixture(e)
	watcher := e.register("watcher")
	f.addBoardMember(watcher, "editor")
	watcher.expectStatus(http.StatusNoContent, "PUT", "/api/boards/"+f.boardID+"/watch", nil)
	return logBoard{boardFixture: f, e: e, watcher: watcher}
}

// logRow is a row of the board's activity as the database holds it.
type logRow struct {
	ID     int64
	UserID *string
	CardID *string
	Data   obj
}

func (b logBoard) rowsOf(kind string) []logRow {
	b.e.t.Helper()
	rows, err := b.e.pool.Query(b.e.t.Context(),
		`SELECT id, user_id::text, card_id::text, data FROM activity WHERE board_id = $1 AND kind = $2 ORDER BY id`, b.boardID, kind)
	if err != nil {
		b.e.t.Fatal(err)
	}
	defer rows.Close()
	var found []logRow
	for rows.Next() {
		var row logRow
		var data []byte
		if err := rows.Scan(&row.ID, &row.UserID, &row.CardID, &data); err != nil {
			b.e.t.Fatal(err)
		}
		if err := json.Unmarshal(data, &row.Data); err != nil {
			b.e.t.Fatal(err)
		}
		found = append(found, row)
	}
	return found
}

// expectLogRow runs the change and expects it to have written exactly one row of the kind, by the
// actor, with exactly the data (no names of people, nothing the test did not list), and no
// notification for anybody. It returns the row.
func (b logBoard) expectLogRow(kind string, actor *client, want obj, change func()) logRow {
	b.e.t.Helper()
	return b.expectLogRowWith(kind, actor, func() obj { return want }, change)
}

// expectLogRowWith is expectLogRow for data that is only known after the change, such as the id
// of what it created.
func (b logBoard) expectLogRowWith(kind string, actor *client, wanted func() obj, change func()) logRow {
	b.e.t.Helper()
	before := len(b.rowsOf(kind))
	change()
	rows := b.rowsOf(kind)
	if len(rows) != before+1 {
		b.e.t.Fatalf("%s: the change wrote %d rows, want 1", kind, len(rows)-before)
	}
	row := rows[len(rows)-1]
	if row.UserID == nil || *row.UserID != actor.id {
		b.e.t.Errorf("%s: written for %v, want %s", kind, row.UserID, actor.id)
	}
	wantData := obj{}
	encoded, err := json.Marshal(wanted())
	if err != nil {
		b.e.t.Fatal(err)
	}
	if err := json.Unmarshal(encoded, &wantData); err != nil {
		b.e.t.Fatal(err)
	}
	if !reflect.DeepEqual(row.Data, wantData) {
		b.e.t.Errorf("%s: data is %v, want %v", kind, row.Data, wantData)
	}
	if got := b.e.count(`SELECT count(*) FROM notifications WHERE activity_id = $1`, row.ID); got != 0 {
		b.e.t.Errorf("%s: %d notifications, want none", kind, got)
	}
	return row
}

// expectNoLogRow runs the change and expects it not to have written a row of any of the kinds.
func (b logBoard) expectNoLogRow(kinds []string, change func()) {
	b.e.t.Helper()
	count := func() (n int) {
		for _, kind := range kinds {
			n += len(b.rowsOf(kind))
		}
		return n
	}
	before := count()
	change()
	if got := count(); got != before {
		b.e.t.Errorf("the change wrote %d rows of %v, want none", got-before, kinds)
	}
}

func TestListChangesAreLogged(t *testing.T) {
	t.Parallel()
	list := func(b logBoard, listID string, fields obj) func() {
		return func() { b.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+listID, fields) }
	}
	cases := map[string]func(t *testing.T, b logBoard){
		"list_renamed": func(t *testing.T, b logBoard) {
			b.expectLogRow("list_renamed", b.owner, obj{"list_id": b.todo, "from": "To do", "to": "Backlog"},
				list(b, b.todo, obj{"title": "Backlog"}))
		},
		"list_archived and list_restored": func(t *testing.T, b logBoard) {
			b.expectLogRow("list_archived", b.owner, obj{"list_id": b.todo, "title": "To do"}, list(b, b.todo, obj{"archived": true}))
			b.expectLogRow("list_restored", b.owner, obj{"list_id": b.todo, "title": "To do"}, list(b, b.todo, obj{"archived": false}))
		},
		"list_done_changed": func(t *testing.T, b logBoard) {
			b.expectLogRow("list_done_changed", b.owner, obj{"list_id": b.done, "title": "Done", "is_done": true}, list(b, b.done, obj{"is_done": true}))
			b.expectLogRow("list_done_changed", b.owner, obj{"list_id": b.done, "title": "Done", "is_done": false}, list(b, b.done, obj{"is_done": false}))
		},
		"list_moved": func(t *testing.T, b logBoard) {
			b.expectLogRow("list_moved", b.owner, obj{"list_id": b.done, "title": "Done", "to_index": 0}, func() {
				b.owner.expect(http.StatusOK, "POST", "/api/lists/"+b.done+"/move", obj{"index": 0})
			})
		},
		"list_deleted": func(t *testing.T, b logBoard) {
			b.addCard(b.done, "One")
			b.addCard(b.done, "Two")
			archived := b.addCard(b.done, "Three")
			b.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+archived, obj{"archived": true})
			list(b, b.done, obj{"archived": true})()
			b.expectLogRow("list_deleted", b.owner, obj{"list_id": b.done, "title": "Done", "cards": 3}, func() {
				b.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/lists/"+b.done, nil)
			})
			if got := b.e.count(`SELECT count(*) FROM cards WHERE board_id = $1`, b.boardID); got != 0 {
				t.Errorf("%d cards left, want none: the delete keeps no row per card", got)
			}
		},
		"a patch of three fields writes the rows in a fixed order": func(t *testing.T, b logBoard) {
			list(b, b.todo, obj{"title": "Later", "archived": true, "is_done": true})()
			renamed, archived, done := b.rowsOf("list_renamed")[0], b.rowsOf("list_archived")[0], b.rowsOf("list_done_changed")[0]
			if renamed.ID >= archived.ID || archived.ID >= done.ID {
				t.Errorf("rows are written in the order renamed, archived, done: got %d, %d, %d", renamed.ID, archived.ID, done.ID)
			}
		},
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			run(t, newLogBoard(t))
		})
	}
}

func TestAListChangeThatChangesNothingIsNotLogged(t *testing.T) {
	t.Parallel()
	b := newLogBoard(t)
	kinds := []string{"list_renamed", "list_archived", "list_restored", "list_done_changed", "list_moved", "list_deleted"}
	b.expectNoLogRow(kinds, func() {
		b.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+b.todo, obj{"title": "To do", "archived": false, "is_done": false})
		b.owner.expect(http.StatusOK, "POST", "/api/lists/"+b.todo+"/move", obj{"index": 0})
		b.owner.expectStatus(http.StatusConflict, "DELETE", "/api/lists/"+b.todo, nil)
		b.owner.expectStatus(http.StatusNotFound, "PATCH", "/api/lists/00000000-0000-0000-0000-000000000000", obj{"title": "X"})
	})
}
