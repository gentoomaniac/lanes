package mcp_test

import (
	"slices"
	"testing"
)

// memberNames returns the names of the card's members, sorted.
func memberNames(tools *toolSession, cardID string) []string {
	var names []string
	for _, m := range tools.call("get_card", obj{"card_id": cardID})["members"].([]any) {
		names = append(names, m.(string))
	}
	slices.Sort(names)
	return names
}

func TestMeNamesTheTokensOwnAccountAsMember(t *testing.T) {
	s := newStack(t)
	ada := s.register("ada")
	bob := s.register("bob")
	boardID := str(ada.session("POST", "/api/boards", obj{"title": "Roadmap"}), "id")
	ada.session("POST", "/api/boards/"+boardID+"/members", obj{"user_id": bob.id, "role": "editor"})
	bot := ada.session("POST", "/api/bots", obj{"name": "Helper"})
	ada.session("POST", "/api/boards/"+boardID+"/members", obj{"user_id": str(bot, "id"), "role": "editor"})
	botToken := str(ada.session("POST", "/api/bots/"+str(bot, "id")+"/tokens", obj{"name": "ci"}), "token")

	adaTools := ada.connect()
	botTools := (&person{token: botToken, stack: s}).connect()
	adaTools.call("create_list", obj{"board": boardID, "title": "To do"})

	// A person's token: "me" is the person, next to other names.
	card := adaTools.call("create_card", obj{"board": boardID, "list": "To do", "title": "Mixed", "members": []string{"me", "bob"}})
	cardID := str(card, "id")
	if got := memberNames(adaTools, cardID); !slices.Equal(got, []string{"ada", "bob"}) {
		t.Errorf("create_card members with a person token: %v", got)
	}

	// A bot's token: "me" is the bot, not the person who made it.
	botCard := botTools.call("create_card", obj{"board": boardID, "list": "To do", "title": "Bot's", "members": []string{"me"}})
	if got := memberNames(botTools, str(botCard, "id")); !slices.Equal(got, []string{"Helper"}) {
		t.Errorf("create_card members with a bot token: %v", got)
	}

	// update_card takes it in add_members and remove_members.
	botTools.call("update_card", obj{"card_id": cardID, "add_members": []string{"me"}, "remove_members": []string{"bob"}})
	if got := memberNames(botTools, cardID); !slices.Equal(got, []string{"Helper", "ada"}) {
		t.Errorf("after add_members me, remove_members bob: %v", got)
	}
	botTools.call("update_card", obj{"card_id": cardID, "remove_members": []string{"me"}})
	if got := memberNames(botTools, cardID); !slices.Equal(got, []string{"ada"}) {
		t.Errorf("after remove_members me: %v", got)
	}
}
