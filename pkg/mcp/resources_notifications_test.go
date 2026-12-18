package mcp_test

import "testing"

func TestTheNotificationsResourceIsTheCallersOwnUnreadNotifications(t *testing.T) {
	s := newStack(t)
	ada, bob := s.register("ada"), s.register("bob")
	adaTools, bobTools := ada.connectHTTP(), bob.connectHTTP()
	boardID := str(adaTools.call("create_board", obj{"title": "Shared", "visibility": "members"}), "id")
	ada.session("POST", "/api/boards/"+boardID+"/members", obj{"user_id": bob.id, "role": "editor"})

	got, want := bobTools.resource("lanes://notifications"), bobTools.call("list_notifications", nil)
	if !sameJSON(got, want) || len(list(got, "notifications")) != 1 {
		t.Errorf("lanes://notifications\n got %v\nwant %v", got, want)
	}
	if notifications := list(adaTools.resource("lanes://notifications"), "notifications"); len(notifications) != 0 {
		t.Errorf("ada sees bob's notifications: %v", notifications)
	}
}
