package api_test

import (
	"net/http"
	"testing"
)

// refsIn is the refs object of an answer, indexed by the card id of the token.
func refsIn(t *testing.T, answer obj) obj { return objOf(t, answer, "refs") }

func TestReferencesInDescriptionsAndCommentsShowPerReader(t *testing.T) {
	t.Parallel()
	f := newRefsFixture(t)
	gone := "11111111-2222-4333-8444-555555555555"
	text := "see #card:" + f.private.cardID + " and #card:" + f.world.cardID + " and #card:" + gone

	// A reference is stored as written, whether or not the card exists or the writer may read it.
	f.ada.expect(http.StatusOK, "PATCH", "/api/cards/"+f.world.cardID, obj{"description": text})
	f.ada.expect(http.StatusCreated, "POST", "/api/cards/"+f.world.cardID+"/comments", obj{"body": text})
	if got := f.eve.expect(http.StatusOK, "GET", "/api/cards/"+f.world.cardID, nil); got["description"] != text {
		t.Fatalf("the description is kept as written: %v", got["description"])
	}

	check := func(who string, c *client, wantPrivate bool) {
		t.Helper()
		answer := c.expect(http.StatusOK, "GET", "/api/cards/"+f.world.cardID, nil)
		comment := objsOf(t, answer, "comments")[0]
		feedItem := objsOf(t, c.expect(http.StatusOK, "GET", "/api/cards/"+f.world.cardID+"/activity?only=comments", nil), "items")[0]
		for name, refs := range map[string]obj{"description": refsIn(t, answer), "comment": refsIn(t, comment), "activity feed": refsIn(t, feedItem)} {
			world, isKnown := refs[f.world.cardID].(obj)
			if !isKnown || world["ref"] != f.world.slug+"-1" || world["title"] != "a card" {
				t.Errorf("%s, %s: the readable card shows its reference: %v", who, name, refs)
			}
			if _, hasPrivate := refs[f.private.cardID]; !hasPrivate || (refs[f.private.cardID] != nil) != wantPrivate {
				t.Errorf("%s, %s: the private card shows %v, want shown: %v", who, name, refs[f.private.cardID], wantPrivate)
			}
			if value, isListed := refs[gone]; !isListed || value != nil {
				t.Errorf("%s, %s: a card that is gone is hidden like a private one: %v", who, name, refs)
			}
		}
	}
	check("a member of the private board only", f.bob, true)
	check("reader without role", f.eve, false)
	check("owner", f.ada, true)
	check("logged out", f.visitor, false)
}

func TestWorkspaceCardsCarryTheirReference(t *testing.T) {
	t.Parallel()
	f := newRefsFixture(t)

	cards := objsOf(t, f.ada.expect(http.StatusOK, "GET", "/api/me/cards", nil), "cards")
	if len(cards) == 0 {
		t.Fatal("no workspace cards")
	}
	for _, card := range cards {
		if card["ref"] == "" || numOf(t, card, "number") != 1 {
			t.Fatalf("a workspace card has its number and reference: %v", card)
		}
	}
}

func TestNotificationsShowTheReferenceOfTheirCard(t *testing.T) {
	t.Parallel()
	f := newRefsFixture(t)

	f.ada.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+f.private.cardID+"/members/"+f.bob.id, nil)
	notifications := notificationsOf(f.bob, "")
	if len(notifications) == 0 || objOf(t, notifications[0], "card")["ref"] != f.private.slug+"-1" {
		t.Fatalf("the notification names the card by its reference: %v", notifications)
	}
}
