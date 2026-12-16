package api_test

import (
	"net/http"
	"testing"
)

// boardTitlesIn returns the titles of one group of the home page listing.
func boardTitlesIn(c *client, group string) []string {
	c.t.Helper()
	titles := []string{}
	for _, b := range c.expect(http.StatusOK, "GET", "/api/boards", nil)[group].([]any) {
		titles = append(titles, strOf(c.t, b.(obj), "title"))
	}
	return titles
}

func TestOnlyTheOwnerMarksABoardAsTemplateAndItIsListedApart(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	boardID := createBoard(ada, obj{"title": "Sprint kit"})
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/members", obj{"user_id": bob.id, "role": "editor"})

	bob.expect(http.StatusForbidden, "PATCH", "/api/boards/"+boardID, obj{"is_template": true})
	marked := ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"is_template": true})
	if marked["is_template"] != true {
		t.Fatalf("not marked: %v", marked)
	}

	for _, who := range []*client{ada, bob} {
		if got := boardTitlesIn(who, "templates"); len(got) != 1 || got[0] != "Sprint kit" {
			t.Fatalf("templates of %s: %v", who.id, got)
		}
	}
	if got := boardTitlesIn(ada, "personal"); len(got) != 0 {
		t.Fatalf("a template is not repeated among the boards: %v", got)
	}

	ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"is_template": false})
	if got := boardTitlesIn(ada, "personal"); len(got) != 1 {
		t.Fatalf("an unmarked board is a normal board again: %v", got)
	}
}
