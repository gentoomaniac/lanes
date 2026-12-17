package mcp_test

import (
	"fmt"
	"strings"
	"testing"
)

// inboxWorkflow runs the tools of the inbox through one transport.
func inboxWorkflow(t *testing.T, tools *toolSession) {
	t.Helper()
	plain := tools.call("add_to_inbox", obj{"title": "read later", "description": strings.Repeat("long ", 100)})
	cardID := str(plain, "id")
	tools.call("add_to_inbox", obj{"title": "https://example.com/article"})

	inbox := tools.call("list_inbox", nil)
	cards := list(inbox, "cards")
	if fmt.Sprint(inbox["total"]) != "2" || len(cards) != 2 || str(cards[0], "title") != "https://example.com/article" || str(cards[1], "id") != cardID {
		t.Fatalf("list_inbox: %v", inbox)
	}
	if len(str(cards[1], "description")) != 200 {
		t.Errorf("the excerpt has %d characters, want 200", len(str(cards[1], "description")))
	}
	if page := list(tools.call("list_inbox", obj{"limit": 1, "offset": 1}), "cards"); len(page) != 1 || str(page[0], "id") != cardID {
		t.Errorf("the second page: %v", page)
	}

	// The card is read and changed through the tools of every card: no board view, no links.
	card := tools.call("get_card", obj{"card_id": cardID})
	if str(card, "title") != "read later" || str(card, "board") != "Inbox" || str(card, "list") != "" || card["links"] != nil {
		t.Fatalf("get_card: %v", card)
	}
	tools.call("update_card", obj{"card_id": cardID, "title": "read soon", "due": "2026-12-31"})
	tools.call("add_comment", obj{"card_id": cardID, "body": "a thought"})
	checklist := tools.call("add_checklist", obj{"card_id": cardID, "title": "Steps", "items": []string{"one"}})
	if str(checklist, "id") == "" {
		t.Fatalf("add_checklist: %v", checklist)
	}
	card = tools.call("get_card", obj{"card_id": cardID})
	if str(card, "title") != "read soon" || len(list(card, "comments")) != 1 || len(list(card, "checklists")) != 1 || str(card, "due") == "" {
		t.Errorf("get_card after the changes: %v", card)
	}

	// What an inbox card does not have is refused with a clear message.
	for name, args := range map[string]obj{
		"update_card": {"card_id": cardID, "add_labels": []string{"red"}},
		"move_card":   {"card_id": cardID, "list": "Inbox"},
	} {
		if failure := tools.fails(name, args); !strings.Contains(failure, "in your inbox") {
			t.Errorf("%s on an inbox card: %q", name, failure)
		}
	}
	tools.call("update_card", obj{"card_id": cardID, "archived": true})
	if inbox := tools.call("list_inbox", nil); fmt.Sprint(inbox["total"]) != "1" {
		t.Errorf("list_inbox after an archive: %v", inbox)
	}
}

func TestTheInboxToolsOverStdioTransport(t *testing.T) {
	s := newStack(t)
	inboxWorkflow(t, s.register("ada").connect())
}

func TestTheInboxToolsOverHTTP(t *testing.T) {
	s := newStack(t)
	inboxWorkflow(t, s.register("ada").connectHTTP())
}

func TestMoveFromInboxMovesACardToABoard(t *testing.T) {
	s := newStack(t)
	ada, bob := s.register("ada"), s.register("bob")
	tools, bobTools := ada.connect(), bob.connect()
	boardID := str(tools.call("create_board", obj{"title": "Roadmap"}), "id")
	tools.call("create_list", obj{"board": boardID, "title": "To do"})
	tools.call("create_list", obj{"board": boardID, "title": "Doing"})
	ordinary := tools.call("create_card", obj{"board": boardID, "list": "To do", "title": "On a board"})
	bobBoard := str(bobTools.call("create_board", obj{"title": "Bob's"}), "id")
	bobTools.call("create_list", obj{"board": bobBoard, "title": "Only"})
	tools.call("add_to_inbox", obj{"title": "not yet"})
	inboxCard := str(tools.call("add_to_inbox", obj{"title": "sort me", "description": "details"}), "id")

	for name, args := range map[string]obj{
		"a card of a board":   {"card_id": str(ordinary, "id"), "board": "Roadmap", "list": "Doing"},
		"a board of another":  {"card_id": inboxCard, "board": bobBoard, "list": "Only"},
		"a list that is none": {"card_id": inboxCard, "board": "Roadmap", "list": "Nowhere"},
		"a bad position":      {"card_id": inboxCard, "board": "Roadmap", "list": "Doing", "position": "middle"},
	} {
		tools.fails("move_from_inbox", args)
		if total := fmt.Sprint(tools.call("list_inbox", nil)["total"]); total != "2" {
			t.Fatalf("%s: the inbox holds %s cards after the refusal, want 2", name, total)
		}
	}

	moved := tools.call("move_from_inbox", obj{"card_id": inboxCard, "board": "roadmap", "list": "doing", "position": "top"})
	if str(moved, "board") != "Roadmap" || str(moved, "list") != "Doing" || !strings.Contains(str(moved, "ref"), "-") {
		t.Fatalf("move_from_inbox: %v", moved)
	}
	card := tools.call("get_card", obj{"card_id": inboxCard})
	if str(card, "board") != "Roadmap" || str(card, "list") != "Doing" || str(card, "description") != "details" {
		t.Errorf("get_card after the move: %v", card)
	}
	if inbox := tools.call("list_inbox", nil); fmt.Sprint(inbox["total"]) != "1" {
		t.Errorf("list_inbox after the move: %v", inbox)
	}
	if failure := tools.fails("move_from_inbox", obj{"card_id": inboxCard, "board": "Roadmap", "list": "To do"}); !strings.Contains(failure, "not in your inbox") {
		t.Errorf("a second move: %q", failure)
	}
	left := str(list(tools.call("list_inbox", nil), "cards")[0], "id")
	if failure := tools.fails("move_card", obj{"card_id": left, "list": "Doing"}); !strings.Contains(failure, "move_from_inbox") {
		t.Errorf("move_card on an inbox card: %q", failure)
	}
}

// TestInboxCardsAreNotOnTheBoardsTools: the inbox is no board for the tools that list boards,
// search or look at dates, whatever it holds.
func TestInboxCardsAreNotOnTheBoardsTools(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	tools := ada.connect()
	secret := tools.call("add_to_inbox", obj{"title": "inbox secret", "description": "inbox secret"})
	tools.call("update_card", obj{"card_id": str(secret, "id"), "due": "2026-12-30"})

	if boards := list(tools.call("list_boards", nil), "boards"); len(boards) != 0 {
		t.Errorf("list_boards shows %v", boards)
	}
	if found := list(tools.call("search_cards", obj{"query": "inbox secret"}), "cards"); len(found) != 0 {
		t.Errorf("search_cards finds %v", found)
	}
	if due := list(tools.call("list_due_cards", obj{"from": "2026-12-01", "to": "2027-01-01"}), "cards"); len(due) != 0 {
		t.Errorf("list_due_cards shows %v", due)
	}
	if failure := tools.fails("get_board", obj{"board": "Inbox"}); !strings.Contains(failure, "not found") && !strings.Contains(failure, "no board") {
		t.Errorf("get_board of the inbox: %q", failure)
	}
	bob := s.register("bob").connect()
	if failure := bob.fails("get_card", obj{"card_id": str(secret, "id")}); !strings.Contains(failure, "not found") {
		t.Errorf("another person reads the card: %q", failure)
	}
}

// TestBotsAndReadTokensHaveNoWayIntoTheInbox: a bot has no inbox, a read token does not add.
func TestBotsAndReadTokensHaveNoWayIntoTheInbox(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	bot := ada.session("POST", "/api/bots", obj{"name": "Helper"})
	botToken := str(ada.session("POST", "/api/bots/"+str(bot, "id")+"/tokens", obj{"name": "ci"}), "token")
	readToken := str(ada.session("POST", "/api/me/tokens", obj{"name": "ro", "scope": "read"}), "token")

	botTools := (&person{token: botToken, stack: s}).connect()
	for name, args := range map[string]obj{"add_to_inbox": {"title": "x"}, "list_inbox": nil} {
		if failure := botTools.fails(name, args); !strings.Contains(failure, "bots cannot") {
			t.Errorf("%s with a bot token: %q", name, failure)
		}
	}
	readTools := (&person{token: readToken, stack: s}).connect()
	if failure := readTools.fails("add_to_inbox", obj{"title": "x"}); failure == "" {
		t.Error("a read token adds to the inbox")
	}
	readTools.call("list_inbox", nil)
	if n := len(list(ada.connect().call("list_inbox", nil), "cards")); n != 0 {
		t.Errorf("%d cards in the inbox after the refused calls", n)
	}
}
