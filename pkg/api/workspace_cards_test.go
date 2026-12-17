package api_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/api"
)

const workspaceCardsPath = "/api/me/cards"

// workspaceTitles returns the titles of the cards the user's workspace views list for a query.
func workspaceTitles(c *client, query string) []string {
	c.t.Helper()
	titles := []string{}
	for _, card := range objsOf(c.t, c.expect(http.StatusOK, "GET", workspaceCardsPath+query, nil), "cards") {
		titles = append(titles, strOf(c.t, card, "title"))
	}
	return titles
}

func TestWorkspaceCardsListOpenCardsOfMyBoardsDueFirst(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	editor, viewer := e.register("editor"), e.register("viewer")
	f.addBoardMember(editor, "editor")
	f.addBoardMember(viewer, "viewer")
	plain, due, archived := f.addCard(f.todo, "Plain"), f.addCard(f.todo, "Due"), f.addCard(f.done, "Archived")
	f.addCard(f.todo, "Not mine")
	for _, card := range []string{plain, due, archived} {
		f.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/members/"+editor.id, nil)
	}
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+due, obj{"due_at": "2030-01-01T10:00:00Z"})
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+archived, obj{"archived": true})

	// Cards with a due date come first, then the most recently changed; archived cards are left out.
	if got := workspaceTitles(editor, ""); !slices.Equal(got, []string{"Due", "Not mine", "Plain"}) {
		t.Errorf("workspace cards %v, want [Due Not mine Plain]", got)
	}
	// "Assigned to me" keeps the cards the user is a member of.
	if got := workspaceTitles(editor, "?assigned=true"); !slices.Equal(got, []string{"Due", "Plain"}) {
		t.Errorf("assigned cards %v, want [Due Plain]", got)
	}
	if got := workspaceTitles(viewer, "?assigned=true"); len(got) != 0 {
		t.Errorf("a viewer without cards sees assigned %v", got)
	}

	first := objsOf(t, editor.expect(http.StatusOK, "GET", workspaceCardsPath, nil), "cards")[0]
	if first["board_title"] != "Work" || first["list_title"] != "To do" || first["due_at"] == nil || first["can_edit"] != true {
		t.Errorf("a card names its board, list and due date and says the editor may edit: %v", first)
	}
	if members := listOf(t, first, "members"); len(members) != 1 || members[0].(obj)["name"] != "editor" {
		t.Errorf("a card lists its members: %v", first["members"])
	}
	if labels, ok := first["labels"].([]any); !ok || len(labels) != 0 {
		t.Errorf("a card without labels has an empty list: %v", first["labels"])
	}
	viewed := objsOf(t, viewer.expect(http.StatusOK, "GET", workspaceCardsPath, nil), "cards")[0]
	if viewed["can_edit"] != false {
		t.Errorf("a viewer may not edit: %v", viewed)
	}

	// Without the board there is no card to show.
	f.owner.expectStatus(http.StatusNoContent, "DELETE", f.boardViewPath+"/members/"+editor.id, nil)
	if got := workspaceTitles(editor, ""); len(got) != 0 {
		t.Errorf("a removed editor still sees %v", got)
	}
	e.newClient().expectStatus(http.StatusUnauthorized, "GET", workspaceCardsPath, nil)
}

func TestWorkspaceCardsOnlyComeFromBoardsTheUserIsAMemberOf(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("admin") // the first account is the instance admin
	f := newBoardFixture(e)
	f.addCard(f.todo, "Private card")
	stranger := e.register("stranger")

	// Neither an instance admin nor a stranger gets content of a members-only board.
	for _, who := range []*client{admin, stranger} {
		if got := workspaceTitles(who, ""); len(got) != 0 {
			t.Errorf("%v sees %v on a board they are not a member of", who.id, got)
		}
	}

	// Reading an instance board is no membership: its cards are not "my cards".
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"visibility": "instance"})
	stranger.expect(http.StatusOK, "GET", f.boardViewPath, nil)
	if got := workspaceTitles(stranger, ""); len(got) != 0 {
		t.Errorf("a reader of an instance board sees %v", got)
	}

	// A closed board and a closed list are left out, and come back with the board.
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"visibility": "members"})
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"archived": true})
	if got := workspaceTitles(f.owner, ""); len(got) != 0 {
		t.Errorf("an archived board still lists %v", got)
	}
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"archived": false})
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.todo, obj{"archived": true})
	if got := workspaceTitles(f.owner, ""); len(got) != 0 {
		t.Errorf("an archived list still lists %v", got)
	}
}

func TestWorkspaceCardsScopeByPersonalAndTeamBoards(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, bob := e.register("ada"), e.register("bob")
	teamID := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	otherTeamID := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Others"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+teamID+"/members", obj{"user_id": bob.id, "role": "member"})

	addCardOn := func(owner *client, board obj, title string) {
		boardID := createBoard(owner, board)
		listID := createList(owner, boardID, "To do")
		createCard(owner, listID, title)
	}
	addCardOn(ada, obj{"title": "Mine"}, "personal card")
	addCardOn(ada, obj{"title": "Crew board", "owner_team_id": teamID}, "crew card")
	addCardOn(ada, obj{"title": "Other board", "owner_team_id": otherTeamID}, "other team card")
	addCardOn(bob, obj{"title": "Bob's"}, "bob card")

	cases := []struct {
		who   *client
		scope string
		want  []string
	}{
		{ada, "", []string{"other team card", "crew card", "personal card"}},
		{ada, "?scope=personal", []string{"personal card"}},
		{ada, "?scope=team:" + teamID, []string{"crew card"}},
		// A team member sees the team's board but neither the other team's nor its owner's personal one.
		{bob, "", []string{"bob card", "crew card"}},
		{bob, "?scope=team:" + teamID, []string{"crew card"}},
		{bob, "?scope=team:" + otherTeamID, []string{}},
		{bob, "?scope=personal", []string{"bob card"}},
	}
	for _, c := range cases {
		got := workspaceTitles(c.who, c.scope)
		slices.Sort(got)
		want := slices.Clone(c.want)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s as %s: %v, want %v", c.scope, c.who.id, got, c.want)
		}
	}

	// A team member who leaves the team loses the team board's cards.
	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+teamID+"/members/"+bob.id, nil)
	if got := workspaceTitles(bob, "?scope=team:"+teamID); len(got) != 0 {
		t.Errorf("a former team member still sees %v", got)
	}
	for _, scope := range []string{"?scope=nonsense", "?scope=team:", "?scope=team:x", "?due_from=yesterday"} {
		bob.expect(http.StatusBadRequest, "GET", workspaceCardsPath+scope, nil)
	}
}

func TestWorkspaceCardsFilterByDueRange(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	for title, due := range map[string]string{"May": "2030-05-10T09:00:00Z", "June": "2030-06-10T09:00:00Z", "July": "2030-07-10T09:00:00Z"} {
		f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+f.addCard(f.todo, title), obj{"due_at": due})
	}
	f.addCard(f.todo, "Undated")

	if got := workspaceTitles(f.owner, ""); !slices.Equal(got, []string{"May", "June", "July", "Undated"}) {
		t.Errorf("all cards %v, want the dated ones in order, then the undated", got)
	}
	// The end of the range is exclusive, the start inclusive; undated cards never match a range.
	if got := workspaceTitles(f.owner, "?due_from=2030-06-10T09:00:00Z&due_to=2030-07-10T09:00:00Z"); !slices.Equal(got, []string{"June"}) {
		t.Errorf("June range %v, want [June]", got)
	}
	if got := workspaceTitles(f.owner, "?due_from=2030-06-01T00:00:00Z"); !slices.Equal(got, []string{"June", "July"}) {
		t.Errorf("open-ended range %v, want [June July]", got)
	}
}

// Not parallel: it lowers the limit of the whole process, and parallel tests only start once the
// serial ones are done.
func TestWorkspaceCardsAreCutAtTheLimit(t *testing.T) {
	defer api.LowerMaxWorkspaceCards(2)()
	e := newEnv(t)
	f := newBoardFixture(e)
	for _, title := range []string{"One", "Two", "Three"} {
		f.addCard(f.todo, title)
	}
	page := f.owner.expect(http.StatusOK, "GET", workspaceCardsPath, nil)
	if got := len(listOf(t, page, "cards")); got != 2 || page["truncated"] != true {
		t.Errorf("%d cards, truncated %v; want 2 and true", got, page["truncated"])
	}
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"title": "Work"})
	page = f.owner.expect(http.StatusOK, "GET", workspaceCardsPath+"?scope=personal&assigned=true", nil)
	if len(listOf(t, page, "cards")) != 0 || page["truncated"] != false {
		t.Errorf("a query below the limit is not truncated: %v", page)
	}
}

func TestWorkspaceCardsHideDoneCardsOnRequest(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	f.addCard(f.todo, "Open")
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+f.addCard(f.todo, "Completed"), obj{"due_at": "2030-01-01T10:00:00Z", "due_complete": true})
	f.addCard(f.done, "In done list")
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.done, obj{"is_done": true})

	// Without the parameter nothing changes for existing clients.
	if got := workspaceTitles(f.owner, ""); len(got) != 3 {
		t.Errorf("default %v, want all three cards", got)
	}
	if got := workspaceTitles(f.owner, "?done=show"); len(got) != 3 {
		t.Errorf("done=show %v, want all three cards", got)
	}
	if got := workspaceTitles(f.owner, "?done=hide"); !slices.Equal(got, []string{"Open"}) {
		t.Errorf("done=hide %v, want [Open]", got)
	}
	for _, card := range objsOf(t, f.owner.expect(http.StatusOK, "GET", workspaceCardsPath, nil), "cards") {
		if want := card["title"] != "Open"; card["is_done"] != want {
			t.Errorf("%v: is_done %v, want %v", card["title"], card["is_done"], want)
		}
	}
	f.owner.expectStatus(http.StatusBadRequest, "GET", workspaceCardsPath+"?done=maybe", nil)
}

// Not parallel: it lowers the limit of the whole process.
func TestWorkspaceCardsLimitCountsOnlyMatchingCards(t *testing.T) {
	defer api.LowerMaxWorkspaceCards(2)()
	e := newEnv(t)
	f := newBoardFixture(e)
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+f.done, obj{"is_done": true})
	f.addCard(f.done, "Done one")
	f.addCard(f.done, "Done two")
	f.addCard(f.done, "Done three")
	f.addCard(f.todo, "Open")
	page := f.owner.expect(http.StatusOK, "GET", workspaceCardsPath+"?done=hide", nil)
	if got := len(listOf(t, page, "cards")); got != 1 || page["truncated"] != false {
		t.Errorf("%d cards, truncated %v; want 1 and false", got, page["truncated"])
	}
}

// Not parallel: it lowers the deadline of the whole process.
func TestWorkspaceCardsAnswerBusyWhenTheQueryIsTooSlow(t *testing.T) {
	e := newEnv(t)
	f := newBoardFixture(e)
	f.addCard(f.todo, "One")
	defer api.LowerWorkspaceQueryTimeout(time.Nanosecond)()
	f.owner.expectStatus(http.StatusServiceUnavailable, "GET", workspaceCardsPath, nil)
}

func TestWorkspaceCardsFilterByTitle(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	for _, title := range []string{"Fix the Login page", "login again", "100% done", "snake_case", "snakeXcase", "Unrelated"} {
		f.addCard(f.todo, title)
	}
	stranger := e.register("stranger")
	createCard(stranger, createList(stranger, createBoard(stranger, obj{"title": "Theirs"}), "To do"), "Foreign login")

	titles := func(query string) []string {
		got := workspaceTitles(f.owner, query)
		slices.Sort(got)
		return got
	}
	// Anywhere in the title, whatever the case; the text is trimmed.
	if got := titles("?q=%20LOGIN%20"); !slices.Equal(got, []string{"Fix the Login page", "login again"}) {
		t.Errorf("q=LOGIN %v", got)
	}
	// LIKE wildcards match themselves.
	if got := titles("?q=%25"); !slices.Equal(got, []string{"100% done"}) {
		t.Errorf("q=%% %v, want the one card with a percent sign", got)
	}
	if got := titles("?q=_"); !slices.Equal(got, []string{"snake_case"}) {
		t.Errorf("q=_ %v, want only the card with an underscore", got)
	}
	// An empty or blank filter is no filter, and it combines with the other ones.
	if got := titles("?q=%20"); len(got) != 6 {
		t.Errorf("blank q %v, want all six cards", got)
	}
	if got := titles("?q=login&assigned=true"); len(got) != 0 {
		t.Errorf("q with assigned %v, want none", got)
	}
	// It only narrows: the cards of another user's boards stay out of reach.
	if got := workspaceTitles(stranger, "?q=login"); !slices.Equal(got, []string{"Foreign login"}) {
		t.Errorf("a stranger found %v, want only the own card", got)
	}
	f.owner.expectStatus(http.StatusOK, "GET", workspaceCardsPath+"?q="+strings.Repeat("é", 200), nil)
	f.owner.expectStatus(http.StatusBadRequest, "GET", workspaceCardsPath+"?q="+strings.Repeat("é", 201), nil)
}
