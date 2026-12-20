package mcp_test

import (
	"strings"
	"testing"
)

// settingsFixture is a board owned by ada, with bob as a viewer and cy as a person without access.
type settingsFixture struct {
	ada, viewer, stranger *toolSession
	adaPerson, bob, cy    *person
	board                 string
}

func newSettingsFixture(t *testing.T) settingsFixture {
	t.Helper()
	s := newStack(t)
	f := settingsFixture{adaPerson: s.register("ada"), bob: s.register("bob"), cy: s.register("cy")}
	f.ada = f.adaPerson.connect()
	f.board = str(f.ada.call("create_board", obj{"title": "Work"}), "id")
	f.adaPerson.session("POST", "/api/boards/"+f.board+"/members", obj{"user_id": f.bob.id, "role": "viewer"})
	f.viewer = f.bob.connect()
	f.stranger = f.cy.connect()
	return f
}

func TestUpdateBoardSetsTheVisibilityForOwnersOnly(t *testing.T) {
	f := newSettingsFixture(t)

	if got := f.ada.call("update_board", obj{"board": f.board, "visibility": "instance"}); str(got, "visibility") != "instance" {
		t.Fatalf("visibility: %v", got)
	}
	if got := f.ada.call("update_board", obj{"board": "Work", "visibility": "world"}); str(got, "visibility") != "world" {
		t.Fatalf("a token needs no password to publish: %v", got)
	}
	if failure := f.ada.fails("update_board", obj{"board": f.board, "visibility": "everybody"}); !strings.Contains(failure, "visibility must be") {
		t.Errorf("an unknown visibility: %q", failure)
	}
	if failure := f.viewer.fails("update_board", obj{"board": f.board, "visibility": "members"}); !strings.Contains(failure, "403") {
		t.Errorf("a viewer: %q, want the API's refusal", failure)
	}
	if got := str(f.adaPerson.session("GET", "/api/boards/"+f.board, nil)["board"].(map[string]any), "visibility"); got != "world" {
		t.Errorf("the refused change left the visibility: %q", got)
	}
}

func TestStarBoardStarsAndUnstars(t *testing.T) {
	f := newSettingsFixture(t)
	isStarred := func() bool { return list(f.ada.call("list_boards", nil), "boards")[0]["starred"] == true }

	if got := f.ada.call("star_board", obj{"board": "Work", "starred": true}); got["starred"] != true || str(got, "id") != f.board {
		t.Fatalf("star: %v", got)
	}
	if !isStarred() {
		t.Fatal("the board is starred")
	}
	f.ada.call("star_board", obj{"board": f.board, "starred": false})
	if isStarred() {
		t.Fatal("the star is gone")
	}
	f.viewer.call("star_board", obj{"board": f.board, "starred": true})
	if failure := f.stranger.fails("star_board", obj{"board": f.board, "starred": true}); !strings.Contains(failure, "not found") {
		t.Errorf("a stranger: %q, want the API's refusal", failure)
	}
}

func TestBoardMemberToolsAddChangeAndRemoveAPerson(t *testing.T) {
	f := newSettingsFixture(t)
	roleOfCy := func() string {
		for _, m := range list(f.adaPerson.session("GET", "/api/boards/"+f.board, nil), "members") {
			if str(m, "user_id") == f.cy.id {
				return str(m, "role")
			}
		}
		return ""
	}

	added := f.ada.call("add_board_member", obj{"board": "Work", "user": "cy@example.com", "role": "viewer"})
	if str(added, "id") != f.cy.id || str(added, "name") != "cy" || str(added, "role") != "viewer" || roleOfCy() != "viewer" {
		t.Fatalf("add by email: %v", added)
	}
	if got := f.ada.call("set_board_member_role", obj{"board": f.board, "member": "cy", "role": "editor"}); str(got, "role") != "editor" || roleOfCy() != "editor" {
		t.Fatalf("set the role by name: %v", got)
	}
	if got := f.ada.call("remove_board_member", obj{"board": f.board, "member": f.cy.id}); str(got, "id") != f.cy.id || roleOfCy() != "" {
		t.Fatalf("remove: %v", got)
	}
	if got := f.ada.call("add_board_member", obj{"board": f.board, "user": f.cy.id, "role": "editor"}); str(got, "role") != "editor" {
		t.Fatalf("add by id: %v", got)
	}

	if failure := f.ada.fails("add_board_member", obj{"board": f.board, "user": f.cy.id, "role": "owner"}); !strings.Contains(failure, "role must be") {
		t.Errorf("a role the board has no use for: %q", failure)
	}
	if failure := f.ada.fails("set_board_member_role", obj{"board": f.board, "member": "nobody", "role": "viewer"}); !strings.Contains(failure, "not a member") {
		t.Errorf("not a member: %q", failure)
	}
}

func TestAViewerCannotAddChangeOrRemoveBoardMembers(t *testing.T) {
	f := newSettingsFixture(t)

	for tool, args := range map[string]obj{
		"add_board_member":      {"board": f.board, "user": "cy@example.com", "role": "viewer"},
		"set_board_member_role": {"board": f.board, "member": "bob", "role": "editor"},
		"remove_board_member":   {"board": f.board, "member": "ada"},
	} {
		if failure := f.viewer.fails(tool, args); !strings.Contains(failure, "403") {
			t.Errorf("%s as a viewer: %q, want the API's refusal", tool, failure)
		}
	}
	if members := list(f.adaPerson.session("GET", "/api/boards/"+f.board, nil), "members"); len(members) != 2 {
		t.Errorf("the refusals changed the members: %v", members)
	}

	f.viewer.call("remove_board_member", obj{"board": f.board, "member": "me"})
	if failure := f.viewer.fails("get_board", obj{"board": f.board}); failure == "" {
		t.Error("a member may leave the board, and then cannot read it")
	}
}

func TestABoardMemberNamedLikeAnotherIsNotGuessed(t *testing.T) {
	f := newSettingsFixture(t)
	other := f.adaPerson.stack.register("bob2")
	other.session("PATCH", "/api/me", obj{"name": "bob"})
	f.adaPerson.session("POST", "/api/boards/"+f.board+"/members", obj{"user_id": other.id, "role": "viewer"})

	for tool, args := range map[string]obj{
		"set_board_member_role": {"board": f.board, "member": "bob", "role": "editor"},
		"remove_board_member":   {"board": f.board, "member": "bob"},
	} {
		failure := f.ada.fails(tool, args)
		if !strings.Contains(failure, "matches 2 members") || !strings.Contains(failure, other.id) {
			t.Errorf("%s by a repeated name: %q", tool, failure)
		}
	}
	if got := f.ada.call("remove_board_member", obj{"board": f.board, "member": "bob2@example.com"}); str(got, "id") != other.id {
		t.Fatalf("by email: %v", got)
	}
	if got := f.ada.call("remove_board_member", obj{"board": f.board, "member": f.bob.id}); str(got, "id") != f.bob.id {
		t.Fatalf("by id: %v", got)
	}
}
