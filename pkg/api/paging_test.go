package api_test

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"
)

// commentBodies returns the bodies of a page of comments, oldest first.
func commentBodies(page obj) []string {
	var out []string
	for _, c := range page["comments"].([]any) {
		out = append(out, c.(obj)["body"].(string))
	}
	return out
}

func TestCardShowsTheNewestCommentsAndPagesBack(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	cardID := f.addCard(f.todo, "Busy")
	// c1 is the oldest of 55 comments.
	_, err := e.pool.Exec(t.Context(),
		`INSERT INTO comments (card_id, user_id, body, created_at)
		 SELECT $1, $2, 'c' || n, now() + n * interval '1 second' FROM generate_series(1, 55) n`, cardID, f.owner.id)
	if err != nil {
		t.Fatal(err)
	}

	card := f.owner.expect(http.StatusOK, "GET", "/api/cards/"+cardID, nil)
	shown := card["comments"].([]any)
	if card["comment_count"] != 55.0 || len(shown) != 50 || shown[0].(obj)["body"] != "c6" || shown[49].(obj)["body"] != "c55" {
		t.Fatalf("card shows %d comments of %v, from %v", len(shown), card["comment_count"], shown[0])
	}

	older := f.owner.expect(http.StatusOK, "GET", "/api/cards/"+cardID+"/comments?"+olderThan(shown[0].(obj)), nil)
	if got := fmt.Sprint(commentBodies(older)); got != "[c1 c2 c3 c4 c5]" || older["has_more"] != false {
		t.Errorf("older comments %s, has_more %v", got, older["has_more"])
	}

	small := f.owner.expect(http.StatusOK, "GET", "/api/cards/"+cardID+"/comments?limit=2", nil)
	if got := fmt.Sprint(commentBodies(small)); got != "[c54 c55]" || small["has_more"] != true {
		t.Errorf("newest two comments %s, has_more %v", got, small["has_more"])
	}
	f.owner.expectStatus(http.StatusBadRequest, "GET", "/api/cards/"+cardID+"/comments?limit=51", nil)
	f.owner.expectStatus(http.StatusBadRequest, "GET", "/api/cards/"+cardID+"/comments?before=nope&before_at=2026-01-01T00:00:00Z", nil)
	f.owner.expectStatus(http.StatusBadRequest, "GET", "/api/cards/"+cardID+"/comments?before="+id(shown[0].(obj)), nil)
}

// olderThan is the query of the page of comments before the given one.
func olderThan(comment obj) string {
	return "before=" + id(comment) + "&before_at=" + url.QueryEscape(comment["created_at"].(string))
}

// The page before a comment that was deleted meanwhile is the same as if it were still there.
func TestCommentPageBeforeADeletedCommentIsNotEmpty(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	cardID := f.addCard(f.todo, "Busy")
	for _, body := range []string{"c1", "c2", "c3"} {
		f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+cardID+"/comments", obj{"body": body})
	}
	shown := f.owner.expect(http.StatusOK, "GET", "/api/cards/"+cardID+"/comments?limit=1", nil)["comments"].([]any)
	newest := shown[0].(obj)
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/comments/"+id(newest), nil)

	older := f.owner.expect(http.StatusOK, "GET", "/api/cards/"+cardID+"/comments?"+olderThan(newest), nil)
	if got := fmt.Sprint(commentBodies(older)); got != "[c1 c2]" {
		t.Errorf("comments before the deleted one: %s", got)
	}
}

func TestCommentPagesFollowCardAccess(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	cardID := f.addCard(f.todo, "Private")

	e.register("outsider").expectStatus(http.StatusNotFound, "GET", "/api/cards/"+cardID+"/comments", nil)
}

func TestChatRepliesArePagedLikeMessages(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	parent := id(f.ada.say(f.teamChannel, "question"))
	for i := 1; i <= 3; i++ {
		f.ada.reply(f.teamChannel, parent, fmt.Sprintf("r%d", i))
	}

	newest := f.bob.expect(http.StatusOK, "GET", "/api/chat/messages/"+parent+"/replies?limit=2", nil)
	if got := fmt.Sprint(bodies(newest)); got != "[r2 r3]" || newest["has_more"] != true {
		t.Fatalf("newest replies %s, has_more %v", got, newest["has_more"])
	}
	first := newest["messages"].([]any)[0].(obj)
	older := f.bob.expect(http.StatusOK, "GET", "/api/chat/messages/"+parent+"/replies?before="+id(first), nil)
	if got := fmt.Sprint(bodies(older)); got != "[r1]" || older["has_more"] != false {
		t.Errorf("older replies %s, has_more %v", got, older["has_more"])
	}
}
