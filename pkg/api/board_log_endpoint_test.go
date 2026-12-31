package api_test

import (
	"net/http"
	"net/url"
	"slices"
	"testing"
)

// worldLogBoard is a world board with a person of every role, a non-member reader and a logged-out
// visitor, and a private board nobody but the owner reads.
type worldLogBoard struct {
	boardFixture
	e                      *env
	editor, viewer, reader *client
	anonymous              *client
}

func newWorldLogBoard(t *testing.T) worldLogBoard {
	e := newEnv(t)
	f := newBoardFixture(e)
	b := worldLogBoard{boardFixture: f, e: e, editor: e.register("editor"), viewer: e.register("viewer"), reader: e.register("reader"), anonymous: e.newClient()}
	f.addBoardMember(b.editor, "editor")
	f.addBoardMember(b.viewer, "viewer")
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, f.owner.makeWorld())
	return b
}

func (b worldLogBoard) logPath() string { return b.boardViewPath + "/log" }

func TestTheLogIsForMembersWhomTheActivitySettingShows(t *testing.T) {
	t.Parallel()
	b := newWorldLogBoard(t)
	people := []struct {
		name   string
		client *client
	}{{"owner", b.owner}, {"editor", b.editor}, {"viewer", b.viewer}, {"reader", b.reader}, {"anonymous", b.anonymous}}
	check := func(when string, want map[string]int) {
		t.Helper()
		for _, p := range people {
			resp, _ := p.client.fetch(b.logPath())
			if resp.StatusCode != want[p.name] {
				t.Errorf("%s, %s: status %d, want %d", when, p.name, resp.StatusCode, want[p.name])
			}
			if got := resp.Header.Get("Cache-Control"); got != "private, no-store" {
				t.Errorf("%s, %s: Cache-Control %q", when, p.name, got)
			}
			view := p.client.expect(http.StatusOK, "GET", b.boardViewPath, nil)
			if view["can_see_log"] != (want[p.name] == http.StatusOK) {
				t.Errorf("%s, %s: can_see_log is %v for the status %d", when, p.name, view["can_see_log"], want[p.name])
			}
		}
	}
	const ok, forbidden, loginNeeded = http.StatusOK, http.StatusForbidden, http.StatusUnauthorized

	check("the defaults", map[string]int{"owner": ok, "editor": ok, "viewer": forbidden, "reader": forbidden, "anonymous": loginNeeded})
	b.owner.expect(http.StatusOK, "PATCH", b.boardViewPath, obj{"activity_visibility": obj{"viewers": true}})
	check("viewers on", map[string]int{"owner": ok, "editor": ok, "viewer": ok, "reader": forbidden, "anonymous": loginNeeded})
	b.owner.expect(http.StatusOK, "PATCH", b.boardViewPath, obj{"activity_visibility": obj{"readers": true}})
	check("readers on", map[string]int{"owner": ok, "editor": ok, "viewer": ok, "reader": forbidden, "anonymous": loginNeeded})
	b.owner.expect(http.StatusOK, "PATCH", b.boardViewPath, obj{"activity_visibility": obj{"editors": false, "viewers": false}})
	check("editors and viewers off", map[string]int{"owner": ok, "editor": forbidden, "viewer": forbidden, "reader": forbidden, "anonymous": loginNeeded})

	private := createBoard(b.owner, obj{"title": "Private"})
	b.reader.expectStatus(http.StatusNotFound, "GET", "/api/boards/"+private+"/log", nil)
	b.anonymous.expectStatus(http.StatusUnauthorized, "GET", "/api/boards/"+private+"/log", nil)
}

func TestTheLogFiltersByGroupAndRejectsWhatItDoesNotKnow(t *testing.T) {
	t.Parallel()
	b := newLogBoard(t)
	b.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+b.todo, obj{"title": "Backlog"})
	anna := b.e.register("anna")
	b.addBoardMember(anna, "editor")
	b.owner.expect(http.StatusCreated, "POST", b.boardViewPath+"/labels", obj{"name": "Bug", "color": "red"})
	b.addCard(b.todo, "A card")

	kindsOf := func(query string) []string {
		kinds := kindsOfItems(t, b.owner.expect(http.StatusOK, "GET", b.boardViewPath+"/log"+query, nil))
		slices.Sort(kinds)
		return slices.Compact(kinds)
	}
	for query, want := range map[string][]string{
		"?type=lists":        {"list_created", "list_renamed"},
		"?type=people":       {"board_member_added"},
		"?type=labels":       {"label_created"},
		"?type=cards":        {"card_created"},
		"?type=lists,people": {"board_member_added", "list_created", "list_renamed"},
		"?type=board":        nil,
	} {
		if got := kindsOf(query); !slices.Equal(got, want) {
			t.Errorf("%s shows %v, want %v", query, got, want)
		}
	}
	everything := kindsOf("")
	for _, excluded := range []string{"comment_added", "card_moved", "card_due_changed"} {
		if slices.Contains(everything, excluded) {
			t.Errorf("the log shows %s", excluded)
		}
	}
	for _, bad := range []string{"?type=bogus", "?type=lists,bogus", "?before=abc", "?limit=0"} {
		b.owner.expectStatus(http.StatusBadRequest, "GET", b.boardViewPath+"/log"+bad, nil)
	}
}

func TestTheLogPagesWithoutLosingOrRepeatingRowsOfOneTime(t *testing.T) {
	t.Parallel()
	b := newLogBoard(t)
	other := createBoard(b.owner, obj{"title": "Other"})
	// One statement, so every row has the same time.
	_, err := b.e.pool.Exec(b.e.t.Context(),
		`INSERT INTO activity (board_id, user_id, kind, data)
		 SELECT $1, $2, 'list_renamed', jsonb_build_object('n', n) FROM generate_series(1, 120) AS n`, b.boardID, b.owner.id)
	if err != nil {
		t.Fatal(err)
	}
	foreign := b.e.addActivity(other, "", b.owner.id, "list_renamed")

	var seen []float64
	query, wantMore := "?type=lists&limit=50", []bool{true, true, false}
	for page, hasMore := range wantMore {
		result := b.owner.expect(http.StatusOK, "GET", b.boardViewPath+"/log"+query, nil)
		items := objsOf(t, result, "items")
		for _, item := range items {
			if n, isRow := objOf(t, item, "data")["n"].(float64); isRow {
				seen = append(seen, n)
			}
			if item["id"] == foreign {
				t.Errorf("a row of another board is in the log")
			}
		}
		if result["has_more"] != hasMore {
			t.Errorf("page %d: has_more is %v, want %v", page+1, result["has_more"], hasMore)
		}
		last := items[len(items)-1]
		query = "?type=lists&limit=50&before=" + last["id"].(string) + "&before_at=" + url.QueryEscape(last["created_at"].(string))
	}
	slices.Sort(seen)
	if len(seen) != 120 || seen[0] != 1 || seen[119] != 120 || len(slices.Compact(seen)) != 120 {
		t.Errorf("the pages hold %d rows (%d different), want the 120 once each", len(seen), len(slices.Compact(seen)))
	}
	// A cursor that is a row of another board only positions the page: nothing of that board shows.
	page := b.owner.expect(http.StatusOK, "GET", b.boardViewPath+"/log?before="+foreign+"&before_at="+url.QueryEscape("2999-01-01T00:00:00Z"), nil)
	for _, item := range objsOf(t, page, "items") {
		if item["id"] == foreign {
			t.Error("the log shows the row that was the cursor")
		}
	}
}

func TestTheLogNamesPeopleAndTeamsAtReadTimeAndOnlyToThoseWhoMaySee(t *testing.T) {
	t.Parallel()
	b := newLogBoard(t)
	insider, outsider := b.e.register("insider"), b.e.register("outsider")
	b.addBoardMember(insider, "editor")
	b.addBoardMember(outsider, "editor")
	team := id(b.owner.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Guests"}))
	b.owner.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": insider.id, "role": "member"})
	b.owner.expect(http.StatusCreated, "POST", b.boardViewPath+"/teams", obj{"team_id": team, "role": "viewer"})
	b.owner.expectStatus(http.StatusNoContent, "DELETE", b.boardViewPath+"/teams/"+team, nil)
	b.owner.expect(http.StatusOK, "PATCH", "/api/teams/"+team, obj{"name": "Visitors"})
	gone := "00000000-0000-4000-8000-000000000001"
	b.e.addActivity(b.boardID, "", b.owner.id, "board_member_removed")
	if _, err := b.e.pool.Exec(b.e.t.Context(), `UPDATE activity SET data = jsonb_build_object('user_id', $1::text, 'role', 'editor') WHERE id = (SELECT max(id) FROM activity)`, gone); err != nil {
		t.Fatal(err)
	}

	subjects := func(c *client, field string) []any {
		var found []any
		for _, item := range objsOf(t, c.expect(http.StatusOK, "GET", b.boardViewPath+"/log?type=people", nil), "items") {
			if item[field] != nil {
				found = append(found, item[field])
			}
		}
		slices.SortFunc(found, func(a, b any) int { return compareText(a.(string), b.(string)) })
		return found
	}
	if got := subjects(b.owner, "subject_user_name"); !slices.Equal(got, []any{"insider", "outsider", "watcher"}) {
		t.Errorf("people named: %v, want the three members, and nobody for the account that is gone", got)
	}
	if got := subjects(insider, "subject_team_name"); !slices.Equal(got, []any{"Visitors", "Visitors"}) {
		t.Errorf("a member of the team sees %v, want its current name on both rows", got)
	}
	if got := subjects(outsider, "subject_team_name"); len(got) != 0 {
		t.Errorf("a board member outside the team sees the team's name: %v", got)
	}
}

func compareText(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// A copy of a board starts its own log: nothing of the source's changes is in it.
func TestACopyOfABoardDoesNotCarryTheLog(t *testing.T) {
	t.Parallel()
	b := newLogBoard(t)
	b.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+b.todo, obj{"title": "Backlog"})
	b.owner.expect(http.StatusOK, "PATCH", b.boardViewPath, obj{"is_template": true})
	copied := id(b.owner.expect(http.StatusCreated, "POST", "/api/boards", obj{"template_id": b.boardID}))

	kinds := kindsOfItems(t, b.owner.expect(http.StatusOK, "GET", "/api/boards/"+copied+"/log", nil))
	if len(kinds) != 1 || kinds[0] != "board_created_from_template" {
		t.Errorf("the log of the copy is %v, want only its own start", kinds)
	}
}

// The history of a card that moved is shown as the board of each reader may know it.
func TestTheLogKeepsTheOtherBoardOfAMoveFromThoseWhoCannotReadIt(t *testing.T) {
	t.Parallel()
	f := newMoveHistoryFixture(t)
	read := func(c *client, board string) (kinds []string, raw string) {
		page := c.expect(http.StatusOK, "GET", "/api/boards/"+board+"/log", nil)
		return kindsOfItems(t, page), asText(t, page)
	}

	kinds, raw := read(f.srcOnly, f.boardA)
	if !slices.Contains(kinds, "card_left_board") || f.namesTarget(raw) {
		t.Errorf("a member of the old board sees %v and names the new one: %v", kinds, f.namesTarget(raw))
	}
	// The row says which card left, by the title it had; the card itself is on a board this reader cannot read.
	f.srcOnly.expectStatus(http.StatusNotFound, "GET", "/api/cards/"+f.card, nil)
	kinds, raw = read(f.dstOnly, f.boardB)
	if !slices.Contains(kinds, "card_moved_board") || f.namesSource(raw) {
		t.Errorf("a member of the new board sees %v and names the old one: %v", kinds, f.namesSource(raw))
	}
	if _, raw = read(f.both, f.boardA); !f.namesTarget(raw) {
		t.Error("a reader of both boards does not see where the card went")
	}
	if _, raw = read(f.both, f.boardB); !f.namesSource(raw) {
		t.Error("a reader of both boards does not see where the card came from")
	}
	f.dstOnly.expectStatus(http.StatusNotFound, "GET", "/api/boards/"+f.boardA+"/log", nil)
}
