package api

import (
	"encoding/json"
	"strings"
	"testing"
)

// The lines of the summary email quote nothing a notification carries: every kind of activity
// gets a line, and the text of its data is nowhere in it.
func TestEveryActivityKindHasASummaryLineWithoutData(t *testing.T) {
	t.Parallel()
	const canary = "CANARY-9b1d"
	data, err := json.Marshal(map[string]string{
		"title": canary, "text": canary, "filename": canary, "excerpt": canary, "body": canary, "name": canary,
	})
	if err != nil {
		t.Fatal(err)
	}
	for kind := range constValues(t, "activity_kinds.go", "activityKind") {
		for _, reason := range append(notificationReasons, "") {
			n := notification{
				Kind: activityKind(kind), Reason: reason, Data: data,
				Actor: &notificationActor{Name: "Anna"},
				Card:  &notificationTarget{Ref: "LT-1", Title: "Plan"}, Board: &notificationTarget{Title: "Work"},
				Team: &notificationTarget{Title: "Crew"}, ToList: &notificationTarget{Title: "Done"},
			}
			line := summaryLineOfNotification(n)
			if line == "" || strings.Contains(line, canary) {
				t.Errorf("%s (%s): line %q", kind, reason, line)
			}
			n.Actor, n.Card, n.Board, n.Team, n.ToList = nil, nil, nil, nil, nil
			if line := summaryLineOfNotification(n); line == "" || strings.Contains(line, canary) {
				t.Errorf("%s without targets: line %q", kind, line)
			}
		}
	}
}

func TestSummaryLinesSayWhoDidWhatToWhich(t *testing.T) {
	t.Parallel()
	anna := &notificationActor{Name: "Anna"}
	card := &notificationTarget{Ref: "LT-12", Title: "Release plan"}
	for _, c := range []struct {
		n    notification
		want string
	}{
		{notification{Kind: activityChecklistItemDone, Actor: anna, Card: card}, "Anna completed an item on LT-12 Release plan"},
		{notification{Kind: activityAttachmentAdded, Actor: anna, Card: card}, "Anna attached a file to LT-12 Release plan"},
		{notification{Kind: activityChatMentioned, Actor: anna, Board: &notificationTarget{Title: "Board X"}}, "Anna mentioned you in the chat of Board X"},
		{notification{Kind: activityCommentAdded, Reason: reasonMention, Actor: anna, Card: card}, "Anna mentioned you in a comment on LT-12 Release plan"},
		{notification{Kind: activityCardMoved, Actor: anna, Card: card, ToList: &notificationTarget{Title: "Done"}}, "Anna moved LT-12 Release plan to Done"},
		{notification{Kind: activityCardDueSoon, Card: card}, "LT-12 Release plan is due soon"},
	} {
		if got := summaryLineOfNotification(c.n); got != c.want {
			t.Errorf("%s: %q, want %q", c.n.Kind, got, c.want)
		}
	}
}
