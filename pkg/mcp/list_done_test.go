package mcp_test

import "testing"

func TestListsCanBeMarkedDoneOnCreationAndLater(t *testing.T) {
	s := newStack(t)
	tools := s.register("ada").connect()
	boardID := str(tools.call("create_board", obj{"title": "Work"}), "id")

	tools.call("create_list", obj{"board": boardID, "title": "Done", "done": true})
	tools.call("create_list", obj{"board": boardID, "title": "Won't do"})
	tools.call("create_list", obj{"board": boardID, "title": "Plain"})

	doneFlags := func() []bool {
		var flags []bool
		for _, l := range list(tools.call("get_board", obj{"board": boardID}), "lists") {
			flags = append(flags, l["done"] == true)
		}
		return flags
	}
	if got := doneFlags(); !got[0] || got[1] || got[2] {
		t.Fatalf("done flags after create_list: %v", got)
	}

	tools.call("rename_list", obj{"board": boardID, "list": "Won't do", "done": true})
	renamed := tools.call("rename_list", obj{"board": boardID, "list": "Plain", "title": "Backlog"})
	if got := doneFlags(); got[0] != true || !got[1] || got[2] || str(renamed, "title") != "Backlog" {
		t.Fatalf("done flags after rename_list: %v, %v", got, renamed)
	}
	tools.call("rename_list", obj{"board": boardID, "list": "Done", "done": false})
	if got := doneFlags(); got[0] {
		t.Fatalf("done=false did not unmark the list: %v", got)
	}

	if failure := tools.fails("rename_list", obj{"board": boardID, "list": "Backlog"}); failure == "" {
		t.Error("rename_list without a title or done succeeded")
	}
}
