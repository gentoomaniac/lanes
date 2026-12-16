package api_test

import (
	"net/http"
	"slices"
	"sync"
	"testing"
)

// recentTitles returns the titles of the "Recently viewed" boards of the home listing.
func recentTitles(t *testing.T, c *client) []string {
	t.Helper()
	titles := []string{}
	for _, b := range c.expect(http.StatusOK, "GET", "/api/boards", nil)["recent"].([]any) {
		titles = append(titles, strOf(t, b.(obj), "title"))
	}
	return titles
}

func (e *env) visitCount(userID string) int {
	return e.count(`SELECT count(*) FROM board_visits WHERE user_id = $1`, userID)
}

func TestOpeningABoardMakesItRecentNewestFirstUpToFive(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	if got := recentTitles(t, ada); len(got) != 0 {
		t.Fatalf("nothing opened yet: %v", got)
	}
	var ids []string
	for _, title := range []string{"A", "B", "C", "D", "E", "F"} {
		boardID := createBoard(ada, obj{"title": title})
		ada.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)
		ids = append(ids, boardID)
	}
	if got := recentTitles(t, ada); !slices.Equal(got, []string{"F", "E", "D", "C", "B"}) {
		t.Fatalf("the last five, newest first: %v", got)
	}
	// Opening an older board again puts it first, once the throttle has passed.
	if _, err := e.pool.Exec(t.Context(), `UPDATE board_visits SET visited_at = visited_at - interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	ada.expect(http.StatusOK, "GET", "/api/boards/"+ids[1], nil)
	if got := recentTitles(t, ada); !slices.Equal(got, []string{"B", "F", "E", "D", "C"}) {
		t.Fatalf("B opened again: %v", got)
	}
}

func TestBoardVisitsAreThrottledAndTrimmed(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	first := createBoard(ada, obj{"title": "First"})
	visitedAt := func() string {
		var at string
		if err := e.pool.QueryRow(t.Context(), `SELECT visited_at::text FROM board_visits`).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	ada.expect(http.StatusOK, "GET", "/api/boards/"+first, nil)
	recorded := visitedAt()
	ada.expect(http.StatusOK, "GET", "/api/boards/"+first, nil)
	if again := visitedAt(); again != recorded {
		t.Fatalf("a second view within a minute wrote again: %s -> %s", recorded, again)
	}

	for range 25 {
		ada.expect(http.StatusOK, "GET", "/api/boards/"+createBoard(ada, obj{"title": "More"}), nil)
	}
	if n := e.visitCount(ada.id); n != 20 {
		t.Fatalf("20 visits are kept, got %d", n)
	}
}

func TestVisitsAreRecordedForPeopleOnly(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	boardID := createBoard(ada, obj{"title": "Token board"})
	token := createToken(t, ada, "ci", nil)
	if status, _ := e.withToken(token, "GET", "/api/boards/"+boardID, nil); status != http.StatusOK {
		t.Fatalf("GET with token: %d", status)
	}
	if n := e.visitCount(ada.id); n != 0 {
		t.Fatalf("a token view is no visit, got %d", n)
	}

	world := createBoard(ada, obj{"title": "World board", "visibility": "world"})
	e.newClient().expect(http.StatusOK, "GET", "/api/boards/"+world, nil)
	if n := e.count(`SELECT count(*) FROM board_visits`); n != 0 {
		t.Fatalf("an anonymous view is no visit, got %d", n)
	}
	ada.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)
	if n := e.visitCount(ada.id); n != 1 {
		t.Fatalf("a browser view is a visit, got %d", n)
	}
}

func TestRecentBoardsFollowAccessAndState(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	shared := createBoard(ada, obj{"title": "Shared"})
	archived := createBoard(ada, obj{"title": "Archived"})
	doomed := createBoard(ada, obj{"title": "Doomed"})
	for _, boardID := range []string{shared, archived, doomed} {
		ada.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/members", obj{"user_id": bob.id, "role": "viewer"})
		bob.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)
	}
	if got := recentTitles(t, bob); len(got) != 3 {
		t.Fatalf("bob has opened three boards: %v", got)
	}

	ada.expect(http.StatusOK, "PATCH", "/api/boards/"+archived, obj{"archived": true})
	if got := recentTitles(t, bob); !slices.Equal(got, []string{"Doomed", "Shared"}) {
		t.Fatalf("an archived board is hidden: %v", got)
	}
	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+doomed, nil)
	if got := recentTitles(t, bob); !slices.Equal(got, []string{"Shared"}) {
		t.Fatalf("a deleted board is gone: %v", got)
	}
	if n := e.count(`SELECT count(*) FROM board_visits WHERE board_id = $1`, doomed); n != 0 {
		t.Fatalf("deleting a board deletes its visits, %d left", n)
	}

	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+shared+"/members/"+bob.id, nil)
	if got := recentTitles(t, bob); len(got) != 0 {
		t.Fatalf("a board bob lost access to is not listed: %v", got)
	}
	// The visit stays, so regaining access brings the board back.
	ada.expect(http.StatusCreated, "POST", "/api/boards/"+shared+"/members", obj{"user_id": bob.id, "role": "viewer"})
	if got := recentTitles(t, bob); !slices.Equal(got, []string{"Shared"}) {
		t.Fatalf("access regained: %v", got)
	}
	if got := recentTitles(t, ada); len(got) != 0 {
		t.Fatalf("ada has not opened anything: %v", got)
	}
}

func TestRecentBoardsDropBoardsLostThroughVisibilityOrTeam(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	teamID := id(ada.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	ada.expect(http.StatusCreated, "POST", "/api/teams/"+teamID+"/members", obj{"user_id": bob.id, "role": "member"})
	teamBoard := createBoard(ada, obj{"title": "Team board", "owner_team_id": teamID})
	publicBoard := createBoard(ada, obj{"title": "Public board", "visibility": "instance"})
	for _, boardID := range []string{teamBoard, publicBoard} {
		bob.expect(http.StatusOK, "GET", "/api/boards/"+boardID, nil)
	}
	if got := recentTitles(t, bob); !slices.Equal(got, []string{"Public board", "Team board"}) {
		t.Fatalf("both opened: %v", got)
	}

	ada.expect(http.StatusOK, "PATCH", "/api/boards/"+publicBoard, obj{"visibility": "members"})
	if got := recentTitles(t, bob); !slices.Equal(got, []string{"Team board"}) {
		t.Fatalf("the board is no longer public: %v", got)
	}
	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+teamID+"/members/"+bob.id, nil)
	if got := recentTitles(t, bob); len(got) != 0 {
		t.Fatalf("bob left the team: %v", got)
	}
}

func TestConcurrentVisitsKeepTwentyRowsAndWriteOncePerMinute(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	var boardIDs []string
	for range 30 {
		boardIDs = append(boardIDs, createBoard(ada, obj{"title": "Board"}))
	}
	var wg sync.WaitGroup
	for _, boardID := range boardIDs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if status := ada.do("GET", "/api/boards/"+boardID, nil, nil); status != http.StatusOK {
				t.Errorf("GET board: %d", status)
			}
		}()
	}
	wg.Wait()
	if n := e.visitCount(ada.id); n != 20 {
		t.Fatalf("20 visits are kept under concurrent views, got %d", n)
	}

	// The row of a board seen a moment ago is not written again, however many views come at once.
	newest := recentIDs(t, ada)[0]
	rowVersion := func() string {
		var xmin string
		if err := e.pool.QueryRow(t.Context(), `SELECT xmin::text FROM board_visits WHERE board_id = $1`, newest).Scan(&xmin); err != nil {
			t.Fatal(err)
		}
		return xmin
	}
	before := rowVersion()
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ada.do("GET", "/api/boards/"+newest, nil, nil)
		}()
	}
	wg.Wait()
	if after := rowVersion(); after != before {
		t.Fatalf("concurrent views within a minute wrote the visit again: %s -> %s", before, after)
	}
}

// recentIDs returns the ids of the "Recently viewed" boards, newest first.
func recentIDs(t *testing.T, c *client) []string {
	t.Helper()
	ids := []string{}
	for _, b := range c.expect(http.StatusOK, "GET", "/api/boards", nil)["recent"].([]any) {
		ids = append(ids, id(b.(obj)))
	}
	return ids
}
