package api_test

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
)

// search returns the titles of the cards found for q.
func (c *client) search(q string) []string {
	c.t.Helper()
	titles := []string{}
	for _, found := range c.expectList(http.StatusOK, "GET", "/api/search?q="+url.QueryEscape(q), nil) {
		titles = append(titles, found["title"].(string))
	}
	slices.Sort(titles)
	return titles
}

// searchPublic is search with "include public boards" switched on.
func (c *client) searchPublic(q string) []string {
	c.t.Helper()
	titles := []string{}
	for _, found := range c.expectList(http.StatusOK, "GET", "/api/search?include_public=true&q="+url.QueryEscape(q), nil) {
		titles = append(titles, found["title"].(string))
	}
	slices.Sort(titles)
	return titles
}

// addCardTo creates a list with a card on the board and returns the card id.
func addCardTo(c *client, boardID, title string) string {
	c.t.Helper()
	listID := id(c.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/lists", obj{"title": "List of " + title}))
	return id(c.expect(http.StatusCreated, "POST", "/api/lists/"+listID+"/cards", obj{"title": title}))
}

func TestSearchOnlyFindsCardsOnBoardsTheUserBelongsTo(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	cy := e.register("cy")
	outsider := e.register("outsider")
	teamID := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+teamID+"/members", obj{"user_id": bob.id, "role": "member"})

	privateBoard := createBoard(ada, obj{"title": "Private"})
	teamBoard := createBoard(ada, obj{"title": "Team", "owner_team_id": teamID})
	publicBoard := createBoard(ada, obj{"title": "Public", "visibility": "world"})
	instanceBoard := createBoard(ada, obj{"title": "Instance", "visibility": "instance"})
	sharedBoard := createBoard(ada, obj{"title": "Shared"})
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+sharedBoard+"/members", obj{"user_id": cy.id, "role": "viewer"})
	addCardTo(ada, privateBoard, "needle private")
	addCardTo(ada, teamBoard, "needle team")
	addCardTo(ada, publicBoard, "needle public")
	addCardTo(ada, instanceBoard, "needle instance")
	addCardTo(ada, sharedBoard, "needle shared")

	cases := []struct {
		name string
		who  *client
		want []string
	}{
		{"owner sees all of her boards", ada, []string{"needle instance", "needle private", "needle public", "needle shared", "needle team"}},
		{"team member sees only the team's board", bob, []string{"needle team"}},
		{"explicit viewer sees the shared board", cy, []string{"needle shared"}},
		{"outsider sees nothing, not even public boards", outsider, []string{}},
	}
	for _, c := range cases {
		if got := c.who.search("NEEDLE"); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}

	// "Include public boards" adds the instance and world boards the user only reads.
	if got := outsider.searchPublic("needle"); !slices.Equal(got, []string{"needle instance", "needle public"}) {
		t.Errorf("public boards of others: %v", got)
	}
	if got := bob.searchPublic("needle"); !slices.Equal(got, []string{"needle instance", "needle public", "needle team"}) {
		t.Errorf("a member's own boards and public ones: %v", got)
	}

	// Leaving the team takes the team's cards out of the results at once.
	bob.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+teamID+"/members/"+bob.id, nil)
	if got := bob.search("needle"); len(got) != 0 {
		t.Errorf("a board of a team the user left still shows up: %v", got)
	}
	e.newClient().expect(http.StatusUnauthorized, "GET", "/api/search?q=needle", nil)
}

func TestSearchMatchesTitleAndDescriptionAndSkipsArchivedCards(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	byTitle := f.addCard(f.todo, "Fix the Login page")
	byDescription := f.addCard(f.todo, "Docs")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+byDescription, obj{"description": "explain LOGIN flow"})
	archived := f.addCard(f.todo, "old login idea")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+archived, obj{"archived": true})
	f.addCard(f.done, "login in archived list")
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.done, obj{"archived": true})
	f.addCard(f.todo, "100% done_ish")
	label := id(f.owner.expect(http.StatusCreated, "POST", f.boardViewPath+"/labels", obj{"name": "Bug", "color": "red"}))
	f.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+byTitle+"/labels/"+label, nil)

	if got := f.owner.search("login"); !slices.Equal(got, []string{"Docs", "Fix the Login page"}) {
		t.Errorf("login: %v", got)
	}
	// Wildcard characters in the query are literal.
	if got := f.owner.search("100%"); !slices.Equal(got, []string{"100% done_ish"}) {
		t.Errorf("100%%: %v", got)
	}
	if got := f.owner.search("%"); !slices.Equal(got, []string{"100% done_ish"}) {
		t.Errorf("%%: %v", got)
	}
	if got := f.owner.search("  "); len(got) != 0 {
		t.Errorf("blank query: %v", got)
	}

	found := f.owner.expectList(http.StatusOK, "GET", "/api/search?q=fix", nil)
	if len(found) != 1 {
		t.Fatalf("fix: %v", found)
	}
	result := found[0]
	labels := result["labels"].([]any)
	if result["board_title"] != "Work" || result["list_title"] != "To do" || result["board_id"] != f.boardID ||
		len(labels) != 1 || labels[0].(obj)["name"] != "Bug" {
		t.Errorf("result details: %v", result)
	}
}

func TestSearchReturnsAtMostFiftyCards(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	for i := range 60 {
		f.addCard(f.todo, "card "+strings.Repeat("x", i%3))
	}
	if got := len(f.owner.search("card")); got != 50 {
		t.Errorf("got %d results, want 50", got)
	}
}

func TestSearchCanBeLimitedToOneBoard(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	first := createBoard(ada, obj{"title": "First"})
	second := createBoard(ada, obj{"title": "Second"})
	addCardTo(ada, first, "needle one")
	addCardTo(ada, second, "needle two")

	found := ada.expectList(http.StatusOK, "GET", "/api/search?q=needle&board_id="+second, nil)
	if len(found) != 1 || found[0]["title"] != "needle two" {
		t.Fatalf("search on the second board: %v", found)
	}
	// A board the user does not belong to finds nothing, and a malformed id is refused.
	outsider := e.register("outsider")
	if found := outsider.expectList(http.StatusOK, "GET", "/api/search?q=needle&board_id="+second, nil); len(found) != 0 {
		t.Fatalf("outsider found %v", found)
	}
	ada.expectStatus(http.StatusBadRequest, "GET", "/api/search?q=needle&board_id=nope", nil)
}
