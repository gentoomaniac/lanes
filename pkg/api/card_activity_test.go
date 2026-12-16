package api_test

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"
)

func activityKinds(page obj) []string {
	var out []string
	for _, item := range page["items"].([]any) {
		out = append(out, item.(obj)["kind"].(string))
	}
	return out
}

// cursor is the query that pages on from an item.
func cursor(item obj) string {
	return "before=" + id(item) + "&before_at=" + url.QueryEscape(item["created_at"].(string))
}

// activityBodies pages through a card's comments one at a time and returns their bodies, newest first.
func activityBodies(f boardFixture, cardID string) []string {
	var bodies []string
	query := ""
	for {
		page := f.owner.expect(http.StatusOK, "GET", "/api/cards/"+cardID+"/activity?only=comments&limit=1"+query, nil)
		items := page["items"].([]any)
		if len(items) == 0 {
			return bodies
		}
		bodies = append(bodies, items[0].(obj)["body"].(string))
		if page["has_more"] != true {
			return bodies
		}
		query = "&" + cursor(items[0].(obj))
	}
}

func TestCardActivityPagesPastEqualTimesDeletedAndForeignCursors(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	cardID := f.addCard(f.todo, "Busy")
	otherID := f.addCard(f.todo, "Other")
	// Three comments at the same instant, and a newer one.
	_, err := e.pool.Exec(t.Context(),
		`INSERT INTO comments (card_id, user_id, body, created_at)
		 SELECT $1, $2, 'same' || n, '2026-01-01T10:00:00.5Z' FROM generate_series(1, 3) n`, cardID, f.owner.id)
	if err != nil {
		t.Fatal(err)
	}
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+cardID+"/comments", obj{"body": "newest"})

	bodies := activityBodies(f, cardID)
	if len(bodies) != 4 || bodies[0] != "newest" {
		t.Fatalf("paging one at a time gave %v, want newest and the three equal-time comments once each", bodies)
	}
	if seen := map[string]bool{bodies[1]: true, bodies[2]: true, bodies[3]: true}; len(seen) != 3 {
		t.Errorf("equal-time comments repeated or lost: %v", bodies)
	}

	// The anchor of the cursor is deleted: paging goes on from its time.
	page := f.owner.expect(http.StatusOK, "GET", "/api/cards/"+cardID+"/activity?only=comments&limit=2", nil)
	anchor := page["items"].([]any)[1].(obj)
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/comments/"+id(anchor), nil)
	after := f.owner.expect(http.StatusOK, "GET", "/api/cards/"+cardID+"/activity?only=comments&"+cursor(anchor), nil)
	if len(after["items"].([]any)) != 2 {
		t.Errorf("after a deleted anchor: %v", after)
	}

	// A cursor taken from another card is only a position in time; only this card's items show.
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+otherID+"/comments", obj{"body": "elsewhere"})
	foreign := f.owner.expect(http.StatusOK, "GET", "/api/cards/"+otherID+"/activity?only=comments", nil)["items"].([]any)[0].(obj)
	got := f.owner.expect(http.StatusOK, "GET", "/api/cards/"+cardID+"/activity?only=comments&"+cursor(foreign), nil)
	if len(got["items"].([]any)) != 3 {
		t.Errorf("foreign cursor gave %v, want this card's three remaining comments", got)
	}
}

func TestCardActivityShowsChangesToEditorsOnly(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	cardID := f.addCard(f.todo, "Busy")
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+cardID+"/comments", obj{"body": "first"})
	editor, viewer, reader := e.register("editor"), e.register("viewer"), e.register("reader")
	f.addBoardMember(editor, "editor")
	f.addBoardMember(viewer, "viewer")
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, f.owner.makeWorld())

	for _, c := range []struct {
		who    string
		client *client
		want   string
	}{
		{"editor", editor, "[comment card_created]"},
		{"viewer", viewer, "[comment]"},
		{"reader", reader, "[comment]"},
		{"anonymous", e.newClient(), "[comment]"},
	} {
		page := c.client.expect(http.StatusOK, "GET", "/api/cards/"+cardID+"/activity", nil)
		if got := fmt.Sprint(activityKinds(page)); got != c.want {
			t.Errorf("%s sees %s, want %s", c.who, got, c.want)
		}
		if page["changes_included"] != (c.who == "editor") {
			t.Errorf("%s: changes_included is %v", c.who, page["changes_included"])
		}
	}
}

func TestCardActivityMergesCommentsAndChangesNewestFirst(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	cardID := f.addCard(f.todo, "Busy")
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+cardID+"/comments", obj{"body": "first"})
	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+cardID+"/move", obj{"list_id": f.done, "index": 0})

	page := f.owner.expect(http.StatusOK, "GET", "/api/cards/"+cardID+"/activity", nil)
	// The comment_added row is not repeated next to the comment itself.
	if got := fmt.Sprint(activityKinds(page)); got != "[card_moved comment card_created]" || page["has_more"] != false {
		t.Errorf("activity %s, has_more %v", got, page["has_more"])
	}

	small := f.owner.expect(http.StatusOK, "GET", "/api/cards/"+cardID+"/activity?limit=2", nil)
	items := small["items"].([]any)
	if small["has_more"] != true || len(items) != 2 {
		t.Fatalf("first page of two: %v", small)
	}
	older := f.owner.expect(http.StatusOK, "GET", "/api/cards/"+cardID+"/activity?limit=2&"+cursor(items[1].(obj)), nil)
	if got := fmt.Sprint(activityKinds(older)); got != "[card_created]" || older["has_more"] != false {
		t.Errorf("older activity %s, has_more %v", got, older["has_more"])
	}

	comments := f.owner.expect(http.StatusOK, "GET", "/api/cards/"+cardID+"/activity?only=comments", nil)
	if got := fmt.Sprint(activityKinds(comments)); got != "[comment]" {
		t.Errorf("comments only: %s", got)
	}
	f.owner.expectStatus(http.StatusBadRequest, "GET", "/api/cards/"+cardID+"/activity?limit=51", nil)
	f.owner.expectStatus(http.StatusBadRequest, "GET", "/api/cards/"+cardID+"/activity?before=nope&before_at=2026-01-01T00:00:00Z", nil)
	f.owner.expectStatus(http.StatusBadRequest, "GET", "/api/cards/"+cardID+"/activity?before="+id(items[0].(obj)), nil)
	f.owner.expectStatus(http.StatusBadRequest, "GET", "/api/cards/"+cardID+"/activity?before="+id(items[0].(obj))+"&before_at=yesterday", nil)
	e.register("outsider").expectStatus(http.StatusNotFound, "GET", "/api/cards/"+cardID+"/activity", nil)
}
