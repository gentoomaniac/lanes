package mcp_test

import (
	"fmt"
	"strings"
	"testing"
)

func TestCleanupToolsSetReadPreviewAndRemoveACleanUp(t *testing.T) {
	f := newAutomationFixture(t)
	f.ada.call("create_card", obj{"board": f.board, "list": "To do", "title": "Fresh"})

	if got := f.ada.call("get_list_cleanup", obj{"board": f.board, "list": "To do"}); got["cleanup"] != nil {
		t.Fatalf("a list without a clean-up: %v", got)
	}
	// A card that has just entered the list is not older than a day.
	if got := f.ada.call("preview_list_cleanup", obj{"list": f.todo, "days": 1}); fmt.Sprint(got["count"]) != "0" {
		t.Fatalf("preview: %v", got)
	}

	set := f.ada.call("set_list_cleanup", obj{"board": f.board, "list": "To do", "days": 30})["cleanup"].(map[string]any)
	if fmt.Sprint(set["days"]) != "30" || str(set["updated_by"].(map[string]any), "name") != "ada" || set["paused"] != false {
		t.Fatalf("set: %v", set)
	}
	f.ada.call("set_list_cleanup", obj{"list": f.todo, "days": 7})
	if got := f.ada.call("get_list_cleanup", obj{"list": f.todo})["cleanup"].(map[string]any); fmt.Sprint(got["days"]) != "7" {
		t.Fatalf("a second set replaces the first: %v", got)
	}

	f.ada.call("remove_list_cleanup", obj{"board": f.board, "list": "To do"})
	if got := f.ada.call("get_list_cleanup", obj{"list": f.todo}); got["cleanup"] != nil {
		t.Fatalf("after remove: %v", got)
	}
}

func TestCleanupToolsSurfaceTheRefusalsOfTheAPI(t *testing.T) {
	f := newAutomationFixture(t)
	f.ada.call("set_list_cleanup", obj{"list": f.todo, "days": 30})

	if failure := f.ada.fails("set_list_cleanup", obj{"list": f.todo, "days": 366}); !strings.Contains(failure, "365") {
		t.Errorf("days out of range: %q", failure)
	}
	if failure := f.ada.fails("preview_list_cleanup", obj{"list": f.todo, "days": 0}); !strings.Contains(failure, "days") {
		t.Errorf("preview with days out of range: %q", failure)
	}
	for tool, args := range map[string]obj{
		"set_list_cleanup":     {"list": f.done, "days": 5},
		"remove_list_cleanup":  {"list": f.todo},
		"preview_list_cleanup": {"list": f.todo, "days": 5},
	} {
		if failure := f.viewer.fails(tool, args); !strings.Contains(failure, "403") {
			t.Errorf("%s as a viewer: %q, want the API's refusal", tool, failure)
		}
	}
	if got := f.viewer.call("get_list_cleanup", obj{"list": f.todo})["cleanup"]; got == nil {
		t.Error("a viewer reads the clean-up")
	}

	if failure := f.bot.fails("set_list_cleanup", obj{"list": f.done, "days": 5}); !strings.Contains(failure, "bot") {
		t.Errorf("set with a bot token: %q, want the API's refusal", failure)
	}
	f.bot.call("remove_list_cleanup", obj{"list": f.todo})
	if got := f.ada.call("get_list_cleanup", obj{"list": f.todo}); got["cleanup"] != nil {
		t.Errorf("the bot's remove: %v", got)
	}
}

func TestGetBoardSaysAfterHowManyDaysAListArchivesItsCards(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	tools := ada.connect()

	boardID := str(tools.call("create_board", obj{"title": "Work"}), "id")
	todo := str(tools.call("create_list", obj{"board": boardID, "title": "To do"}), "id")
	tools.call("create_list", obj{"board": boardID, "title": "Done"})
	ada.session("PUT", "/api/lists/"+todo+"/cleanup", obj{"days": 30})

	lists := list(tools.call("get_board", obj{"board": boardID}), "lists")
	if fmt.Sprint(lists[0]["cleanup_after_days"]) != "30" || lists[1]["cleanup_after_days"] != nil {
		t.Fatalf("lists: %v", lists)
	}
}
