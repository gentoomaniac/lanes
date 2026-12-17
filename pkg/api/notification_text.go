package api

import (
	"encoding/json"
	"strings"
)

// The wording and the policy of the desktop notifications, mirrored from web/src/browserNotifications/policy.ts
// and web/src/notifications/describe.ts, so that a push says what the desktop notification of an
// open tab would. notification_text_test.go checks both against the same examples
// (testdata/notification_wording.json); change them together.

// browserKind is the grouping the notification switches use. The values are the names of the
// switches (browser_chat_messages, ...), not those of policy.ts: "chat_message" is an activity kind.
type browserKind string

const (
	kindChatMessage browserKind = "chat_messages"
	kindMention     browserKind = "mentions"
	kindCardUpdate  browserKind = "card_updates"
	kindAdded       browserKind = "added"
	kindDueSoon     browserKind = "due_soon"
)

func kindOfNotification(n notification) browserKind {
	switch n.Reason {
	case reasonMention:
		return kindMention
	case reasonChat:
		return kindChatMessage
	case reasonDue:
		return kindDueSoon
	case reasonAdded:
		return kindAdded
	default:
		return kindCardUpdate
	}
}

// isWantedOutsideTheTab is isWanted of policy.ts for a tab that is hidden: the master switch and
// the switch of the kind. Whether a window of the browser is open and visible is for the service
// worker to decide (browser_only_hidden).
func isWantedOutsideTheTab(settings notificationSettings, kind browserKind, isChatMention bool) bool {
	if !settings.BrowserNotifications {
		return false
	}
	switch kind {
	case kindChatMessage:
		return settings.BrowserChatMessages
	case kindMention:
		return settings.BrowserMentions || (isChatMention && settings.BrowserChatMessages)
	case kindAdded:
		return settings.BrowserAdded
	case kindDueSoon:
		return settings.BrowserDueSoon
	default:
		return settings.BrowserCardUpdates
	}
}

// notificationText is what a notification says: the title, the line below it, and where it leads
// (an app path, or empty for a chat, which opens the chat of ChannelID).
type notificationText struct {
	Title, Body, Path string
	ChannelID         string
}

func textOfNotification(n notification) notificationText {
	action, subject, suffix := describeNotification(n)
	body := strings.Join(nonEmptyParts(action, subject, suffix), " ")
	if n.Board != nil && n.Card != nil {
		body += " (" + n.Board.Title + ")"
	}
	title := "Lanes"
	if n.Actor != nil {
		title = n.Actor.Name
	}
	text := notificationText{Title: title, Body: body, Path: pathOfNotification(n)}
	if n.ChannelID != nil {
		text.ChannelID = *n.ChannelID
	}
	return text
}

func nonEmptyParts(parts ...string) []string {
	var kept []string
	for _, part := range parts {
		if part != "" {
			kept = append(kept, part)
		}
	}
	return kept
}

// quoted is the text in curly quotes, or nothing for a missing value.
func quoted(value any) string {
	if text, ok := value.(string); ok && text != "" {
		return "“" + text + "”"
	}
	return ""
}

func orDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

// describeNotification is describe of describe.ts: the notification as action, subject and suffix.
func describeNotification(n notification) (action, subject, suffix string) {
	var data map[string]any
	if len(n.Data) > 0 {
		_ = json.Unmarshal(n.Data, &data) // data of another shape reads as no data
	}
	card := "a deleted card"
	if n.Card != nil {
		card = strings.Join(nonEmptyParts(n.Card.Ref, n.Card.Title), " ")
	}
	boardTitle := func(fallback string) string {
		if n.Board != nil {
			return n.Board.Title
		}
		return fallback
	}
	chatPlace := func() string {
		switch {
		case n.Board != nil:
			return n.Board.Title
		case n.Team != nil:
			return n.Team.Title
		default:
			return "a channel"
		}
	}
	switch n.Kind {
	case activityCommentAdded:
		if n.Reason == reasonMention {
			return "mentioned you in a comment on", card, ""
		}
		return "commented on", card, ""
	case activityCardCreated:
		return "added the card", card, ""
	case activityCardAddedFromInbox:
		return "added from their inbox", card, ""
	case activityListCreated:
		return "added the list", orDefault(quoted(data["title"]), "a list"), ""
	case activityCardMoved:
		toList := "another list"
		if n.ToList != nil {
			toList = n.ToList.Title
		}
		return "moved", card, "to " + toList
	case activityCardDueChanged:
		return "changed the due date of", card, ""
	case activityCardDescriptionChanged:
		return "edited the description of", card, ""
	case activityChecklistItemDone:
		return "completed " + orDefault(quoted(data["text"]), "an item") + " on", card, ""
	case activityAttachmentAdded:
		filename, isText := data["filename"].(string)
		if !isText {
			filename = "a file"
		}
		return "attached " + filename + " to", card, ""
	case activityCardArchived:
		return "archived", card, ""
	case activityCardRestored:
		return "restored", card, ""
	case activityCardMemberAdded:
		return "added you to", card, ""
	case activityBoardMemberAdded:
		return "added you to the board", boardTitle("a board"), ""
	case activityTeamMemberAdded:
		team := "a team"
		if n.Team != nil {
			team = n.Team.Title
		}
		if data["via"] == teamMemberViaGroups {
			return "You were added to the team", team, "through your sign-in groups"
		}
		return "added you to the team", team, ""
	case activityChatMentioned:
		return "mentioned you in the chat of", chatPlace(), quoted(data["excerpt"])
	case activityChatMessage:
		return "wrote in the chat of", chatPlace(), quoted(data["excerpt"])
	case activityCardDueSoon:
		return "", card, "is due soon"
	default:
		return "changed", card, ""
	}
}

// pathOfNotification is entryPath of describe.ts: where a click leads, empty for a chat entry.
func pathOfNotification(n notification) string {
	switch {
	case n.Kind == activityChatMentioned || n.Kind == activityChatMessage:
		return ""
	case n.Card != nil && n.Board != nil:
		return "/b/" + n.Board.ID + "/c/" + n.Card.ID
	case n.Board != nil:
		return "/b/" + n.Board.ID
	case n.Team != nil:
		return "/settings/teams/" + n.Team.ID + "/boards"
	default:
		return "/"
	}
}
