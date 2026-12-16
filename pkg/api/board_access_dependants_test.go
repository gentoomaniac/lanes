package api_test

import (
	"net/http"
	"testing"
)

// TestBoardChatFollowsTheBoardRoles: everybody on the board reads its channel, editors write,
// viewers do not, and readers of an instance or world board have no channel at all.
func TestBoardChatFollowsTheBoardRoles(t *testing.T) {
	t.Parallel()
	f := newTeamBoardFixture(t)
	f.ada.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID, obj{"visibility": "instance"})
	f.ada.expect(http.StatusCreated, "POST", f.teamsPath, obj{"team_id": f.teamID, "role": "viewer"})
	f.ada.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/members", obj{"user_id": f.cy.id, "role": "editor"})
	channel := f.ada.channelNamed("Roadmap")
	f.ada.say(channel, "hello")

	// Cy is a viewer through the team and an editor explicitly: the strongest role counts.
	f.cy.say(channel, "cy writes")
	// Bob only has the team: he reads and cannot write.
	f.bob.expectStatus(http.StatusOK, "GET", "/api/chat/channels/"+channel+"/messages", nil)
	f.bob.expectStatus(http.StatusForbidden, "POST", "/api/chat/channels/"+channel+"/messages", obj{"body": "bob writes"})
	// Dee reads the board, as the instance allows, but is not a member: no channel.
	f.dee.expect(http.StatusOK, "GET", "/api/boards/"+f.boardID, nil)
	f.dee.expectStatus(http.StatusNotFound, "GET", "/api/chat/channels/"+channel+"/messages", nil)
	f.dee.expectStatus(http.StatusNotFound, "POST", "/api/chat/channels/"+channel+"/messages", obj{"body": "dee writes"})

	// The people the @ picker offers are the members: the owner and both teams' people.
	members := f.bob.expectList(http.StatusOK, "GET", "/api/chat/channels/"+channel+"/members", nil)
	names := map[string]bool{}
	for _, m := range members {
		names[m["name"].(string)] = true
	}
	if len(names) != 3 || !names["ada"] || !names["bob"] || !names["cy"] {
		t.Errorf("channel members: %v", names)
	}
}

func TestOwningTeamMembersChatAndEdit(t *testing.T) {
	t.Parallel()
	f := newTeamBoardFixture(t)
	board := createBoard(f.ada, obj{"title": "Owned", "owner_team_id": f.teamID})
	channel := f.bob.channelNamed("Owned")
	f.bob.say(channel, "bob is an editor through the owning team")
	f.bob.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/labels", obj{"color": "red"})
	f.dee.expectStatus(http.StatusNotFound, "GET", "/api/chat/channels/"+channel+"/messages", nil)
}

// TestNotificationsStopWhenAMemberTeamLeavesTheBoard: a notification is only shown while the
// user can still read what it is about.
func TestNotificationsStopWhenAMemberTeamLeavesTheBoard(t *testing.T) {
	t.Parallel()
	f := newTeamBoardFixture(t)
	f.ada.expect(http.StatusCreated, "POST", f.teamsPath, obj{"team_id": f.teamID, "role": "viewer"})
	// Viewers are notified of changes only when the board's activity setting lets them see them.
	f.ada.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID, obj{"activity_visibility": obj{"viewers": true}})
	f.bob.expectStatus(http.StatusNoContent, "PUT", "/api/boards/"+f.boardID+"/watch", nil)
	list := id(f.ada.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/lists", obj{"title": "To do"}))
	f.ada.expect(http.StatusCreated, "POST", "/api/lists/"+list+"/cards", obj{"title": "News"})
	f.e.expectKinds(f.bob, "team_member_added", "list_created", "card_created")

	f.ada.expectStatus(http.StatusNoContent, "DELETE", f.teamsPath+"/"+f.teamID, nil)
	// What is left is the team's own notice: Bob is still in the team.
	if shown := notificationsOf(f.bob, ""); len(shown) != 1 || shown[0]["kind"] != "team_member_added" || unreadCount(f.bob) != 1 {
		t.Fatalf("after losing access: %v unread, %v", unreadCount(f.bob), shown)
	}
	f.ada.expect(http.StatusCreated, "POST", "/api/lists/"+list+"/cards", obj{"title": "More news"})
	if got := unreadCount(f.bob); got != 1 {
		t.Fatalf("somebody without access is notified again: %v", got)
	}
}

// TestCardLinksToInstanceBoardsAreNotHidden: links name cards the viewer may read, and the rule
// is the access function, so a reader of an instance board sees the linked card.
func TestCardLinksToInstanceBoardsAreNotHidden(t *testing.T) {
	t.Parallel()
	f := newSecretFixture(t)
	other := func() obj {
		links := f.bob.expectList(http.StatusOK, "GET", "/api/cards/"+f.visible+"/links", nil)
		return links[0]["other"].(obj)
	}
	if got := other(); got["hidden"] != true {
		t.Fatalf("a members board hides its card: %v", got)
	}
	f.ada.expect(http.StatusOK, "PATCH", "/api/boards/"+f.secretBoard, obj{"visibility": "instance"})
	if got := other(); got["title"] != "Launch codes" {
		t.Fatalf("a card of an instance board is readable: %v", got)
	}
	f.ada.expect(http.StatusOK, "PATCH", "/api/boards/"+f.secretBoard, obj{"visibility": "members"})
	if got := other(); got["hidden"] != true {
		t.Fatalf("a members board hides its card again: %v", got)
	}
}
