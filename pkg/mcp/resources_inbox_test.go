package mcp_test

import (
	"fmt"
	"strings"
	"testing"
)

func TestTheInboxResourceIsTheCallersOwnInbox(t *testing.T) {
	s := newStack(t)
	ada, bob := s.register("ada"), s.register("bob")
	adaTools, bobTools := ada.connectHTTP(), bob.connectHTTP()
	adaTools.call("add_to_inbox", obj{"title": "ada's note", "description": "details"})
	adaTools.call("add_to_inbox", obj{"title": "ada's second note"})

	if got, want := adaTools.resource("lanes://inbox"), adaTools.call("list_inbox", obj{"limit": 100}); !sameJSON(got, want) || len(list(got, "cards")) != 2 {
		t.Errorf("lanes://inbox\n got %v\nwant %v", got, want)
	}
	if cards := list(bobTools.resource("lanes://inbox"), "cards"); len(cards) != 0 {
		t.Errorf("bob's inbox shows %v", cards)
	}
}

func TestTheInboxResourceIsPagedAtTheLimit(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	for i := range 101 {
		ada.session("POST", "/api/inbox/cards", obj{"title": fmt.Sprintf("note %03d", i)})
	}
	inbox := ada.connect().resource("lanes://inbox")
	if len(list(inbox, "cards")) != 100 || inbox["total"] != float64(101) || inbox["truncated"] != true || !strings.Contains(str(inbox, "note"), "list_inbox") {
		t.Errorf("%d cards, total %v, truncated %v, note %q", len(list(inbox, "cards")), inbox["total"], inbox["truncated"], str(inbox, "note"))
	}
}

func TestABotGetsTheAPIsRefusalForTheInboxResource(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	bot := ada.session("POST", "/api/bots", obj{"name": "Helper"})
	botToken := str(ada.session("POST", "/api/bots/"+str(bot, "id")+"/tokens", obj{"name": "ci"}), "token")

	err := (&person{token: botToken, stack: s}).connectHTTP().missing("lanes://inbox")
	if !strings.Contains(err.Error(), "bots cannot") || isNotFound(err) {
		t.Errorf("a bot reads the inbox: %v", err)
	}
}
