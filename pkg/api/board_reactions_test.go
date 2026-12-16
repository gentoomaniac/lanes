package api_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// The board's cards carry their reactions as groups without names, and "mine" is the reader's.
func TestBoardCardsCarryGroupedReactionsWithoutNames(t *testing.T) {
	t.Parallel()
	f := newReactionFixture(t)
	f.ada.react("PUT", reactionPath("cards", f.cardID, "🎉"))
	f.eve.react("PUT", reactionPath("cards", f.cardID, "🎉"))
	f.eve.react("PUT", reactionPath("cards", f.cardID, "👍"))
	f.ada.react("PUT", reactionPath("comments", f.commentID, "😀"))

	summary := func(c *client) string {
		board := c.expect(http.StatusOK, "GET", "/api/boards/"+f.boardID, nil)
		var parts []string
		for _, g := range board["cards"].([]any)[0].(obj)["reactions"].([]any) {
			group := g.(obj)
			if _, hasUsers := group["users"]; hasUsers {
				t.Errorf("board summary names reactors: %v", group)
			}
			part := fmt.Sprintf("%s %v", group["emoji"], group["count"])
			if group["mine"] == true {
				part += " mine"
			}
			parts = append(parts, part)
		}
		return strings.Join(parts, "; ")
	}
	if got := summary(f.ada); got != "🎉 2 mine; 👍 1" {
		t.Errorf("ada: %s", got)
	}
	if got := summary(f.eve); got != "🎉 2 mine; 👍 1 mine" {
		t.Errorf("eve: %s", got)
	}
	if got := summary(f.vic); got != "🎉 2; 👍 1" {
		t.Errorf("vic: %s", got)
	}

	// A card without reactions has [], and the answer to creating a card carries the field too.
	listID := f.ada.expect(http.StatusOK, "GET", "/api/boards/"+f.boardID, nil)["lists"].([]any)[0].(obj)["id"].(string)
	created := f.ada.expect(http.StatusCreated, "POST", "/api/lists/"+listID+"/cards", obj{"title": "Fresh"})
	if reactions, ok := created["reactions"].([]any); !ok || len(reactions) != 0 {
		t.Errorf("fresh card reactions = %v", created["reactions"])
	}

	// Whoever cannot read the board gets no card, so no reaction either.
	f.zed.expectStatus(http.StatusNotFound, "GET", "/api/boards/"+f.boardID, nil)
	f.e.newClient().expectStatus(http.StatusUnauthorized, "GET", "/api/boards/"+f.boardID, nil)
}
