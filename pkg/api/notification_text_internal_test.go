package api

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// wordingExamples are shared with web/src/browserNotifications/policy.test.ts, which checks them
// against the TypeScript code they were made from: both languages must give the same answers.
type wordingExamples struct {
	Entries []struct {
		Name  string       `json:"name"`
		Entry notification `json:"entry"`
		Kind  string       `json:"kind"`
		Text  struct {
			Title     string  `json:"title"`
			Body      string  `json:"body"`
			Path      *string `json:"path"`
			ChannelID *string `json:"channel_id"`
		} `json:"text"`
	} `json:"entries"`
	Wanted []struct {
		Master        bool     `json:"master"`
		On            []string `json:"on"`
		Kind          string   `json:"kind"`
		IsChatMention bool     `json:"is_chat_mention"`
		Wanted        bool     `json:"wanted"`
	} `json:"wanted"`
}

// kindsOfPolicyTS are the names policy.ts gives the kinds.
var kindsOfPolicyTS = map[string]browserKind{
	"chat_message": kindChatMessage, "mention": kindMention, "card_update": kindCardUpdate, "added": kindAdded, "due_soon": kindDueSoon,
}

func loadWordingExamples(t *testing.T) wordingExamples {
	t.Helper()
	raw, err := os.ReadFile("testdata/notification_wording.json")
	if err != nil {
		t.Fatal(err)
	}
	var examples wordingExamples
	if err := json.Unmarshal(raw, &examples); err != nil {
		t.Fatal(err)
	}
	return examples
}

func TestTextOfNotificationMatchesTheDesktopNotification(t *testing.T) {
	t.Parallel()
	for _, example := range loadWordingExamples(t).Entries {
		if got := kindOfNotification(example.Entry); got != kindsOfPolicyTS[example.Kind] {
			t.Errorf("%s: kind %q, want %q", example.Name, got, example.Kind)
		}
		got := textOfNotification(example.Entry)
		wantPath, wantChannel := "", ""
		if example.Text.Path != nil {
			wantPath = *example.Text.Path
		}
		if example.Text.ChannelID != nil {
			wantChannel = *example.Text.ChannelID
		}
		if got.Title != example.Text.Title || got.Body != example.Text.Body || got.Path != wantPath || got.ChannelID != wantChannel {
			t.Errorf("%s:\n got %+v\nwant %+v", example.Name, got, example.Text)
		}
	}
}

func TestIsWantedOutsideTheTabMatchesTheDesktopNotification(t *testing.T) {
	t.Parallel()
	for _, example := range loadWordingExamples(t).Wanted {
		settings := notificationSettings{
			BrowserNotifications: example.Master,
			BrowserChatMessages:  slices.Contains(example.On, "browser_chat_messages"),
			BrowserMentions:      slices.Contains(example.On, "browser_mentions"),
			BrowserCardUpdates:   slices.Contains(example.On, "browser_card_updates"),
			BrowserAdded:         slices.Contains(example.On, "browser_added"),
			BrowserDueSoon:       slices.Contains(example.On, "browser_due_soon"),
		}
		if got := isWantedOutsideTheTab(settings, kindsOfPolicyTS[example.Kind], example.IsChatMention); got != example.Wanted {
			t.Errorf("master %v, on %v, %s, chat mention %v: got %v, want %v", example.Master, example.On, example.Kind, example.IsChatMention, got, example.Wanted)
		}
	}
}
