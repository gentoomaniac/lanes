package mcp_test

import (
	"fmt"
	"strings"
	"testing"
)

func TestGetBoardLogReadsTheLogPageByPage(t *testing.T) {
	f := newSettingsFixture(t)
	// One statement, so the rows share their time: a cursor that is only a time would lose or repeat some.
	_, err := f.adaPerson.stack.pool.Exec(t.Context(),
		`INSERT INTO activity (board_id, user_id, kind, data)
		 SELECT $1, $2, 'list_renamed', jsonb_build_object('n', n) FROM generate_series(1, 5) AS n`, f.board, f.adaPerson.id)
	if err != nil {
		t.Fatal(err)
	}

	var seen []string
	cursor := ""
	for pages := 0; pages < 10; pages++ {
		page := f.ada.call("get_board_log", obj{"board": "Work", "type": "lists", "limit": 2, "cursor": cursor})
		for _, item := range list(page, "items") {
			seen = append(seen, fmt.Sprint(item["data"].(map[string]any)["n"]))
		}
		cursor = str(page, "next_cursor")
		if page["has_more"] != true {
			break
		}
		if cursor == "" {
			t.Fatalf("a page with more has no next_cursor: %v", page)
		}
	}
	if got := strings.Join(seen, ","); got != "5,4,3,2,1" {
		t.Errorf("the pages hold %q, want every row once, newest first", got)
	}
}

func TestGetBoardLogHasTheNamesAndTheFilter(t *testing.T) {
	f := newSettingsFixture(t)
	page := f.ada.call("get_board_log", obj{"board": f.board, "type": "people"})
	items := list(page, "items")
	if len(items) != 1 || str(items[0], "kind") != "board_member_added" || str(items[0], "subject_user_name") != "bob" {
		t.Fatalf("the people of the board: %v", items)
	}
	if got := list(f.ada.call("get_board_log", obj{"board": f.board, "type": "labels"}), "items"); len(got) != 0 {
		t.Errorf("the labels group holds %v", got)
	}
	if failure := f.ada.fails("get_board_log", obj{"board": f.board, "type": "bogus"}); !strings.Contains(failure, "type") {
		t.Errorf("an unknown group: %q", failure)
	}
}

func TestGetBoardLogRefusesWhatTheAPIRefuses(t *testing.T) {
	f := newSettingsFixture(t)
	if failure := f.viewer.fails("get_board_log", obj{"board": f.board}); !strings.Contains(failure, "403") {
		t.Errorf("a viewer the setting excludes: %q, want the API's refusal", failure)
	}
	if failure := f.stranger.fails("get_board_log", obj{"board": f.board}); failure == "" {
		t.Error("a person without access read the log")
	}
	if failure := f.ada.fails("get_board_log", obj{"board": f.board, "cursor": "not-a-cursor"}); !strings.Contains(failure, "cursor") {
		t.Errorf("a cursor that is none: %q", failure)
	}
}
