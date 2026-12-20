package api_test

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/api"
)

// reactionPath is the path of one reaction; the emoji is percent-encoded like a browser does.
func reactionPath(item, itemID, emoji string) string {
	return "/api/" + item + "/" + itemID + "/reactions/" + url.PathEscape(emoji)
}

// react changes a reaction, which answers with the item's reactions (a list).
func (c *client) react(method, path string) any {
	c.t.Helper()
	var out any
	if status := c.do(method, path, nil, &out); status != http.StatusOK {
		c.t.Fatalf("%s %s: status %d", method, path, status)
	}
	return out
}

// reactionSummary shows the reactions of an item as "👍 2 (ada,bob) mine" per emoji, in order.
func reactionSummary(t *testing.T, groups any) string {
	t.Helper()
	var parts []string
	for _, g := range groups.([]any) {
		group := g.(obj)
		var names []string
		for _, u := range objsOf(t, group, "users") {
			names = append(names, strOf(t, u, "name"))
		}
		part := fmt.Sprintf("%s %v (%s)", group["emoji"], group["count"], strings.Join(names, ","))
		if group["mine"] == true {
			part += " mine"
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, "; ")
}

// reactionFixture is a private board with a card and a comment on it: ada owns it, eve edits,
// vic only views, and zed has no access. The board's chat channel is in boardChannel.
type reactionFixture struct {
	e                    *env
	ada, eve, vic, zed   *client
	boardID, cardID      string
	commentID, messageID string
	boardChannel         string
}

func newReactionFixture(t *testing.T) reactionFixture {
	t.Helper()
	e := newEnv(t)
	f := reactionFixture{e: e, ada: e.register("ada"), eve: e.register("eve"), vic: e.register("vic"), zed: e.register("zed")}
	f.boardID = createBoard(f.ada, obj{"title": "Secret"})
	f.ada.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/members", obj{"user_id": f.eve.id, "role": "editor"})
	f.ada.expect(http.StatusCreated, "POST", "/api/boards/"+f.boardID+"/members", obj{"user_id": f.vic.id, "role": "viewer"})
	listID := createList(f.ada, f.boardID, "To do")
	f.cardID = createCard(f.ada, listID, "Plan")
	f.commentID = id(f.ada.expect(http.StatusCreated, "POST", "/api/cards/"+f.cardID+"/comments", obj{"body": "first"}))
	f.boardChannel = f.ada.channelNamed("Secret")
	f.messageID = id(f.ada.say(f.boardChannel, "hello"))
	return f
}

func TestReactionsToggleOnCardCommentAndMessage(t *testing.T) {
	t.Parallel()
	f := newReactionFixture(t)
	items := []struct{ kind, itemID string }{
		{"cards", f.cardID}, {"comments", f.commentID}, {"chat/messages", f.messageID},
	}
	for _, item := range items {
		t.Run(item.kind, func(t *testing.T) {
			thumbs, heart := "👍", "❤️"
			put := func(c *client, emoji string) string {
				var out any
				if status := c.do("PUT", reactionPath(item.kind, item.itemID, emoji), nil, &out); status != http.StatusOK {
					t.Fatalf("PUT %s: %d", emoji, status)
				}
				return reactionSummary(t, out)
			}
			if got := put(f.ada, thumbs); got != "👍 1 (ada) mine" {
				t.Fatalf("after ada: %s", got)
			}
			// Adding twice changes nothing.
			if got := put(f.ada, thumbs); got != "👍 1 (ada) mine" {
				t.Fatalf("after ada again: %s", got)
			}
			if got := put(f.eve, thumbs); got != "👍 2 (ada,eve) mine" {
				t.Fatalf("after eve: %s", got)
			}
			// The unqualified heart is the same reaction as the qualified one.
			put(f.eve, "❤")
			if got := put(f.ada, heart); got != "👍 2 (ada,eve) mine; ❤️ 2 (eve,ada) mine" {
				t.Fatalf("after hearts: %s", got)
			}

			var out any
			f.ada.do("DELETE", reactionPath(item.kind, item.itemID, thumbs), nil, &out)
			if got := reactionSummary(t, out); got != "👍 1 (eve); ❤️ 2 (eve,ada) mine" {
				t.Fatalf("after ada removed the thumb: %s", got)
			}
			// Removing what is not there is fine.
			f.ada.do("DELETE", reactionPath(item.kind, item.itemID, thumbs), nil, &out)
			f.ada.do("DELETE", reactionPath(item.kind, item.itemID, heart), nil, &out)
			f.eve.do("DELETE", reactionPath(item.kind, item.itemID, heart), nil, &out)
			f.eve.do("DELETE", reactionPath(item.kind, item.itemID, thumbs), nil, &out)
			if got := reactionSummary(t, out); got != "" {
				t.Fatalf("all removed, got %s", got)
			}
		})
	}
}

func TestReactionsAreShownWithTheItems(t *testing.T) {
	t.Parallel()
	f := newReactionFixture(t)
	f.ada.react("PUT", reactionPath("cards", f.cardID, "🎉"))
	f.eve.react("PUT", reactionPath("cards", f.cardID, "🎉"))
	f.ada.react("PUT", reactionPath("comments", f.commentID, "👍"))
	f.ada.react("PUT", reactionPath("chat/messages", f.messageID, "😀"))
	reply := id(f.ada.reply(f.boardChannel, f.messageID, "a reply"))
	f.eve.react("PUT", reactionPath("chat/messages", reply, "👀"))

	// A viewer reads them; "mine" is theirs only.
	card := f.vic.expect(http.StatusOK, "GET", "/api/cards/"+f.cardID, nil)
	if got := reactionSummary(t, card["reactions"]); got != "🎉 2 (ada,eve)" {
		t.Errorf("card: %s", got)
	}
	comments := listOf(t, card, "comments")
	if got := reactionSummary(t, comments[0].(obj)["reactions"]); got != "👍 1 (ada)" {
		t.Errorf("comment in card: %s", got)
	}
	if got := f.ada.expect(http.StatusOK, "GET", "/api/cards/"+f.cardID, nil); reactionSummary(t, got["reactions"]) != "🎉 2 (ada,eve) mine" {
		t.Errorf("own card view: %v", got["reactions"])
	}
	page := f.vic.expect(http.StatusOK, "GET", "/api/cards/"+f.cardID+"/comments", nil)
	if got := reactionSummary(t, objsOf(t, page, "comments")[0]["reactions"]); got != "👍 1 (ada)" {
		t.Errorf("comment list: %s", got)
	}
	activity := f.vic.expect(http.StatusOK, "GET", "/api/cards/"+f.cardID+"/activity", nil)
	for _, item := range objsOf(t, activity, "items") {
		reactions := item["reactions"]
		switch item["kind"] {
		case "comment":
			if got := reactionSummary(t, reactions); got != "👍 1 (ada)" {
				t.Errorf("comment in activity: %s", got)
			}
		default:
			if reactions != nil {
				t.Errorf("recorded change with reactions: %v", reactions)
			}
		}
	}
	messages := f.vic.expect(http.StatusOK, "GET", "/api/chat/channels/"+f.boardChannel+"/messages", nil)
	if got := reactionSummary(t, objsOf(t, messages, "messages")[0]["reactions"]); got != "😀 1 (ada)" {
		t.Errorf("message: %s", got)
	}
	replies := f.vic.expect(http.StatusOK, "GET", "/api/chat/messages/"+f.messageID+"/replies", nil)
	if got := reactionSummary(t, objsOf(t, replies, "messages")[0]["reactions"]); got != "👀 1 (eve)" {
		t.Errorf("reply: %s", got)
	}
	// An item without reactions has an empty list, not null.
	fresh := f.ada.say(f.boardChannel, "nothing yet")
	if reactions, ok := fresh["reactions"].([]any); !ok || len(reactions) != 0 {
		t.Errorf("fresh message reactions = %v", fresh["reactions"])
	}
}

func TestReactionPermissions(t *testing.T) {
	t.Parallel()
	f := newReactionFixture(t)
	anonymous := f.e.newClient()
	paths := []string{
		reactionPath("cards", f.cardID, "👍"), reactionPath("comments", f.commentID, "👍"), reactionPath("chat/messages", f.messageID, "👍"),
	}
	f.eve.react("PUT", paths[0])
	f.eve.react("PUT", paths[1])
	f.eve.react("PUT", paths[2])

	for _, path := range paths {
		for _, method := range []string{"PUT", "DELETE"} {
			// Somebody who cannot see the item learns nothing about it, not even that it exists.
			f.zed.expectStatus(http.StatusNotFound, method, path, nil)
			anonymous.expectStatus(http.StatusUnauthorized, method, path, nil)
		}
	}
	// A viewer reads the reactions but cannot react, like they cannot comment.
	for _, path := range paths[:2] {
		f.vic.expectStatus(http.StatusForbidden, "PUT", path, nil)
		f.vic.expectStatus(http.StatusForbidden, "DELETE", path, nil)
	}
	f.vic.expectStatus(http.StatusForbidden, "PUT", paths[2], nil)
	f.zed.expectStatus(http.StatusNotFound, "GET", "/api/cards/"+f.cardID, nil)

	// An editor who was removed is out at once, also for what they reacted to before.
	f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+f.boardID+"/members/"+f.eve.id, nil)
	for _, path := range paths {
		f.eve.expectStatus(http.StatusNotFound, "PUT", path, nil)
		f.eve.expectStatus(http.StatusNotFound, "DELETE", path, nil)
	}
	// Their old reactions stay, like their comments would.
	card := f.ada.expect(http.StatusOK, "GET", "/api/cards/"+f.cardID, nil)
	if got := reactionSummary(t, card["reactions"]); got != "👍 1 (eve)" {
		t.Errorf("reactions of the removed editor: %s", got)
	}
}

func TestReactionsOnPublicAndInstanceBoards(t *testing.T) {
	t.Parallel()
	f := newReactionFixture(t)
	f.ada.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID, obj{"visibility": "world"})
	f.ada.react("PUT", reactionPath("cards", f.cardID, "👍"))
	f.ada.react("PUT", reactionPath("comments", f.commentID, "👍"))

	// Everybody reads, including visitors who are not logged in; nobody but members reacts.
	anonymous := f.e.newClient()
	card := anonymous.expect(http.StatusOK, "GET", "/api/cards/"+f.cardID, nil)
	if got := reactionSummary(t, card["reactions"]); got != "👍 1 (ada)" {
		t.Errorf("anonymous: %s", got)
	}
	activity := anonymous.expect(http.StatusOK, "GET", "/api/cards/"+f.cardID+"/activity", nil)
	if got := reactionSummary(t, objsOf(t, activity, "items")[0]["reactions"]); got != "👍 1 (ada)" {
		t.Errorf("anonymous activity: %s", got)
	}
	f.zed.expectStatus(http.StatusForbidden, "PUT", reactionPath("cards", f.cardID, "🎉"), nil)
	f.zed.expectStatus(http.StatusForbidden, "PUT", reactionPath("comments", f.commentID, "🎉"), nil)
	anonymous.expectStatus(http.StatusUnauthorized, "PUT", reactionPath("cards", f.cardID, "🎉"), nil)
	// The channel of a public board is still only for its members.
	f.zed.expectStatus(http.StatusNotFound, "PUT", reactionPath("chat/messages", f.messageID, "🎉"), nil)
}

func TestChatReactionsFollowChannelAccess(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	message := id(f.ada.say(f.teamChannel, "hello team"))
	path := reactionPath("chat/messages", message, "👍")

	f.bob.react("PUT", path)
	f.outsider.expectStatus(http.StatusNotFound, "PUT", path, nil)
	f.outsider.expectStatus(http.StatusNotFound, "DELETE", path, nil)
	f.outsider.expectStatus(http.StatusNotFound, "GET", "/api/chat/messages/"+message, nil)

	// Bob leaves the team: no more reacting, and the message is gone for him.
	f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+f.teamID+"/members/"+f.bob.id, nil)
	f.bob.expectStatus(http.StatusNotFound, "PUT", path, nil)

	// Nobody reacts in the channel of a closed board, which is read-only.
	boardID := createBoard(f.ada, obj{"title": "Old", "owner_team_id": f.teamID})
	oldChannel := f.ada.channelNamed("Old")
	oldMessage := id(f.ada.say(oldChannel, "bye"))
	f.ada.expect(http.StatusOK, "PATCH", "/api/boards/"+boardID, obj{"archived": true})
	f.ada.expectStatus(http.StatusForbidden, "PUT", reactionPath("chat/messages", oldMessage, "👍"), nil)
}

func TestReactionValidation(t *testing.T) {
	t.Parallel()
	f := newReactionFixture(t)
	for _, bad := range []string{"a", "1", "ok", "👍👍", "👍a", " 👍", "‍", "️", "<b>", "%", strings.Repeat("👍", 100)} {
		f.ada.expectStatus(http.StatusBadRequest, "PUT", reactionPath("cards", f.cardID, bad), nil)
		f.ada.expectStatus(http.StatusBadRequest, "DELETE", reactionPath("cards", f.cardID, bad), nil)
	}
	// Skin tones, joined sequences, flags and keycaps are single emoji.
	for _, good := range []string{"👍🏽", "👨‍👩‍👧‍👦", "🇩🇪", "1️⃣", "🏳️‍🌈"} {
		f.ada.react("PUT", reactionPath("cards", f.cardID, good))
	}
	card := f.ada.expect(http.StatusOK, "GET", "/api/cards/"+f.cardID, nil)
	if got := len(listOf(t, card, "reactions")); got != 5 {
		t.Errorf("%d reactions", got)
	}
	var stored int
	err := f.e.pool.QueryRow(t.Context(), `SELECT count(*) FROM reactions WHERE emoji !~ '[^\x00-\x7f]'`).Scan(&stored)
	if err != nil || stored != 0 {
		t.Errorf("stored plain ASCII reactions: %d, %v", stored, err)
	}
}

func TestReactionsPerItemAreCapped(t *testing.T) {
	t.Parallel()
	f := newReactionFixture(t)
	emoji := []rune("😀😃😄😁😆😅🤣😂🙂🙃😉😊😇🥰😍🤩😘😗😚😙")
	for _, e := range emoji[:20] {
		f.ada.react("PUT", reactionPath("cards", f.cardID, string(e)))
	}
	f.ada.expect(http.StatusBadRequest, "PUT", reactionPath("cards", f.cardID, "🥲"), nil)
	// Joining an emoji that is there is fine, and so is removing one to make room.
	f.eve.react("PUT", reactionPath("cards", f.cardID, string(emoji[0])))
	f.ada.react("DELETE", reactionPath("cards", f.cardID, string(emoji[1])))
	f.ada.react("PUT", reactionPath("cards", f.cardID, "🥲"))
}

func TestReactionsDisappearWithTheirItem(t *testing.T) {
	t.Parallel()
	f := newReactionFixture(t)
	count := func() int {
		var n int
		if err := f.e.pool.QueryRow(t.Context(), `SELECT count(*) FROM reactions`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	react := func() {
		f.ada.react("PUT", reactionPath("cards", f.cardID, "👍"))
		f.ada.react("PUT", reactionPath("comments", f.commentID, "👍"))
		f.ada.react("PUT", reactionPath("chat/messages", f.messageID, "👍"))
	}

	react()
	if got := count(); got != 3 {
		t.Fatalf("%d reactions", got)
	}
	f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/comments/"+f.commentID, nil)
	if got := count(); got != 2 {
		t.Errorf("after the comment was deleted: %d", got)
	}
	// A deleted message keeps its row for its thread but not its reactions, and takes no more.
	f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/chat/messages/"+f.messageID, nil)
	if got := count(); got != 1 {
		t.Errorf("after the message was deleted: %d", got)
	}
	f.ada.expectStatus(http.StatusNotFound, "PUT", reactionPath("chat/messages", f.messageID, "👍"), nil)
	f.ada.expectStatus(http.StatusNotFound, "PUT", reactionPath("comments", f.commentID, "👍"), nil)
	messages := f.ada.expect(http.StatusOK, "GET", "/api/chat/channels/"+f.boardChannel+"/messages", nil)
	if got := objsOf(t, messages, "messages")[0]["reactions"]; len(got.([]any)) != 0 {
		t.Errorf("deleted message shows %v", got)
	}
	f.ada.expect(http.StatusOK, "PATCH", "/api/cards/"+f.cardID, obj{"archived": true})
	f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/cards/"+f.cardID, nil)
	if got := count(); got != 0 {
		t.Errorf("after the card was deleted: %d", got)
	}
	f.ada.expectStatus(http.StatusNotFound, "PUT", reactionPath("cards", f.cardID, "👍"), nil)

	// Deleting the board and a person's account takes their reactions along.
	secondBoard := createBoard(f.ada, obj{"title": "Second"})
	list := createList(f.ada, secondBoard, "L")
	card := createCard(f.ada, list, "C")
	comment := id(f.ada.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "x"}))
	f.ada.react("PUT", reactionPath("cards", card, "👍"))
	f.ada.react("PUT", reactionPath("comments", comment, "👍"))
	f.ada.react("PUT", reactionPath("chat/messages", id(f.ada.say(f.ada.channelNamed("Second"), "m")), "👍"))
	if got := count(); got != 3 {
		t.Fatalf("%d reactions on the second board", got)
	}
	f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+secondBoard, nil)
	if got := count(); got != 0 {
		t.Errorf("after the board was deleted: %d", got)
	}
	if _, err := f.e.pool.Exec(t.Context(), `INSERT INTO reactions (card_id, user_id, emoji) VALUES ($1, $2, '👍')`, f.cardID, f.eve.id); err == nil {
		t.Error("a reaction to a card that is gone was stored")
	}
}

func TestReactionsNeitherNotifyNorShowInActivity(t *testing.T) {
	t.Parallel()
	f := newReactionFixture(t)
	f.eve.react("PUT", reactionPath("cards", f.cardID, "👍"))
	f.eve.react("PUT", reactionPath("comments", f.commentID, "👍"))
	f.eve.react("PUT", reactionPath("chat/messages", f.messageID, "👍"))

	var activities, notifications int
	err := f.e.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM activity WHERE kind ILIKE '%reaction%'), (SELECT count(*) FROM notifications)`).
		Scan(&activities, &notifications)
	if err != nil {
		t.Fatal(err)
	}
	if activities != 0 {
		t.Errorf("%d activity rows about reactions", activities)
	}
	for _, c := range []*client{f.ada, f.eve} {
		for _, kind := range f.e.notificationKindsInDB(c.id) {
			if strings.Contains(kind, "reaction") {
				t.Errorf("%s was notified of a reaction: %s", c.id, kind)
			}
		}
	}
}

func TestReactionsAreLiveForThoseWhoSeeTheItem(t *testing.T) {
	t.Parallel()
	f := newReactionFixture(t)
	vicStream := f.vic.mustOpenStream(f.boardID)
	zedStream := f.zed.mustOpenStream("")

	f.eve.clientID = "tab-of-eve"
	f.eve.react("PUT", reactionPath("cards", f.cardID, "👍"))
	if got := vicStream.next(); got["type"] != "card.detail" || got["card_id"] != f.cardID || got["board_id"] != f.boardID || got["client_id"] != "tab-of-eve" {
		t.Fatalf("card reaction: %v", got)
	}
	f.eve.react("PUT", reactionPath("comments", f.commentID, "👍"))
	if got := vicStream.next(); got["type"] != "card.detail" || got["card_id"] != f.cardID {
		t.Fatalf("comment reaction: %v", got)
	}
	f.eve.react("PUT", reactionPath("chat/messages", f.messageID, "👍"))
	if got := vicStream.next(); got["type"] != "message.updated" || got["message_id"] != f.messageID || got["channel_id"] != f.boardChannel {
		t.Fatalf("message reaction: %v", got)
	}
	// Taking a reaction back is announced; doing nothing is not.
	f.eve.react("DELETE", reactionPath("cards", f.cardID, "👍"))
	if got := vicStream.next(); got["type"] != "card.detail" {
		t.Fatalf("removed: %v", got)
	}
	f.eve.react("DELETE", reactionPath("cards", f.cardID, "👍"))
	vicStream.expectNoEvent()
	// Somebody without access to the board gets nothing about any of it.
	zedStream.expectNoEvent()
}

func TestReactionListsNameOnlyTheFirstReactors(t *testing.T) {
	t.Parallel()
	f := newReactionFixture(t)
	// Fifteen people reacted before ada, one after another.
	_, err := f.e.pool.Exec(t.Context(), `
		WITH crowd AS (
		  INSERT INTO users (email, name, password_hash)
		  SELECT 'p' || n || '@example.com', 'Person ' || lpad(n::text, 2, '0'), 'x' FROM generate_series(1, 15) n
		  RETURNING id, name)
		INSERT INTO reactions (card_id, user_id, emoji, created_at)
		SELECT $1, id, '👍', now() - interval '1 hour' + (substr(name, 8)::int * interval '1 second') FROM crowd`, f.cardID)
	if err != nil {
		t.Fatal(err)
	}
	groups := f.ada.react("PUT", reactionPath("cards", f.cardID, "👍")).([]any)
	group := groups[0].(obj)
	users := listOf(t, group, "users")
	if group["count"] != float64(16) || group["mine"] != true || len(users) != 10 {
		t.Fatalf("count %v, mine %v, %d names", group["count"], group["mine"], len(users))
	}
	if first, last := users[0].(obj)["name"], users[9].(obj)["name"]; first != "Person 01" || last != "Person 10" {
		t.Errorf("names from %v to %v, want the first ten reactors", first, last)
	}
	// The read paths give the same bounded list; the caller is counted although not named.
	card := f.ada.expect(http.StatusOK, "GET", "/api/cards/"+f.cardID, nil)
	again := objsOf(t, card, "reactions")[0]
	if again["count"] != float64(16) || again["mine"] != true || len(listOf(t, again, "users")) != 10 {
		t.Errorf("card read: %v", again)
	}
	if other := objsOf(t, f.eve.expect(http.StatusOK, "GET", "/api/cards/"+f.cardID, nil), "reactions")[0]; other["mine"] != false {
		t.Errorf("mine for somebody else: %v", other["mine"])
	}
}

// A response that is built after its request's own check must not name reactors to somebody
// whose access ended in between: the reaction query applies the board's read rule itself.
func TestReactionQueryAppliesCurrentReadAccess(t *testing.T) {
	t.Parallel()
	f := newReactionFixture(t)
	f.ada.react("PUT", reactionPath("cards", f.cardID, "👍"))
	f.ada.react("PUT", reactionPath("comments", f.commentID, "👍"))
	f.ada.react("PUT", reactionPath("chat/messages", f.messageID, "👍"))
	groups := func(column, itemID, readerID string) int {
		n, err := api.ReactionGroupsFor(t.Context(), f.e.pool, column, itemID, readerID)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	for column, itemID := range map[string]string{"card_id": f.cardID, "comment_id": f.commentID, "chat_message_id": f.messageID} {
		if groups(column, itemID, f.eve.id) != 1 || groups(column, itemID, f.vic.id) != 1 {
			t.Errorf("%s: members do not see the reaction", column)
		}
		if groups(column, itemID, f.zed.id) != 0 || groups(column, itemID, "") != 0 {
			t.Errorf("%s: somebody without access sees the reaction", column)
		}
	}
	// The access ends behind the back of a request that already passed its check.
	f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+f.boardID+"/members/"+f.eve.id, nil)
	if groups("card_id", f.cardID, f.eve.id) != 0 || groups("comment_id", f.commentID, f.eve.id) != 0 || groups("chat_message_id", f.messageID, f.eve.id) != 0 {
		t.Error("a removed member still gets the reactions")
	}
	// Members keep reading the history of a closed board.
	f.ada.expect(http.StatusOK, "PATCH", "/api/boards/"+f.boardID, obj{"archived": true})
	if groups("chat_message_id", f.messageID, f.vic.id) != 1 {
		t.Error("a member of a closed board no longer gets the reactions of its chat")
	}
}

// The answer to a changed comment or message is read in the transaction that checked the access
// (loadComment, loadChatMessage) and carries the reactions as the caller sees them.
func TestChangedCommentsAndMessagesCarryTheirReactions(t *testing.T) {
	t.Parallel()
	f := newReactionFixture(t)
	f.ada.react("PUT", reactionPath("comments", f.commentID, "👍"))
	f.eve.react("PUT", reactionPath("chat/messages", f.messageID, "👍"))
	edited := f.ada.expect(http.StatusOK, "PATCH", "/api/comments/"+f.commentID, obj{"body": "edited"})
	if got := reactionSummary(t, edited["reactions"]); got != "👍 1 (ada) mine" {
		t.Errorf("edited comment: %s", got)
	}
	// The answer carries everything a comment has: files and bot badge next to the reactions.
	if _, ok := edited["attachments"].([]any); !ok {
		t.Errorf("edited comment has no attachments list: %v", edited)
	}
	if _, ok := edited["bot"]; !ok {
		t.Errorf("edited comment has no bot field: %v", edited)
	}
	created := f.ada.expect(http.StatusCreated, "POST", "/api/cards/"+f.cardID+"/comments", obj{"body": "new"})
	if got := reactionSummary(t, created["reactions"]); got != "" {
		t.Errorf("new comment: %s", got)
	}
	own := f.eve.say(f.boardChannel, "mine")
	patched := f.eve.expect(http.StatusOK, "PATCH", "/api/chat/messages/"+id(own), obj{"body": "mine, edited"})
	if reactions, ok := patched["reactions"].([]any); !ok || len(reactions) != 0 {
		t.Errorf("edited message: %v", patched["reactions"])
	}
}

func TestReactionQueryAppliesTeamChannelAccess(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newChatFixture(e)
	message := id(f.ada.say(f.teamChannel, "hello team"))
	f.ada.react("PUT", reactionPath("chat/messages", message, "👍"))
	groups := func(readerID string) int {
		n, err := api.ReactionGroupsFor(t.Context(), e.pool, "chat_message_id", message, readerID)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if groups(f.ada.id) != 1 || groups(f.bob.id) != 1 {
		t.Fatal("team members do not see the reaction")
	}
	if groups(f.outsider.id) != 0 || groups("") != 0 {
		t.Error("somebody outside the team sees the reaction")
	}
	f.ada.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+f.teamID+"/members/"+f.bob.id, nil)
	if groups(f.bob.id) != 0 {
		t.Error("a removed team member still gets the reactions")
	}
}

// TestTwoPeopleRemovingTheSameReactionAtOnceBothSucceed removes a reaction from two sides at the
// same time: two people who both reacted, and one person in two tabs. The test holds the item's
// row lock until both removals wait on it, so they really overlap. Both answer 200, neither
// answer shows the remover's own reaction, and nothing is left afterwards. The e2e step of
// reactions does its removals one after the other (LT-122), so this is where the race is tested.
func TestTwoPeopleRemovingTheSameReactionAtOnceBothSucceed(t *testing.T) {
	t.Parallel()
	f := newReactionFixture(t)
	thumbs := "👍"
	for _, item := range []struct{ kind, itemID, lock string }{
		{"cards", f.cardID, `SELECT 1 FROM cards WHERE id = $1 FOR UPDATE`},
		{"chat/messages", f.messageID, `SELECT 1 FROM chat_messages WHERE id = $1 FOR UPDATE`},
	} {
		t.Run(item.kind, func(t *testing.T) {
			path := reactionPath(item.kind, item.itemID, thumbs)
			for _, removers := range [][2]*client{{f.ada, f.eve}, {f.ada, f.ada}} {
				for _, c := range removers {
					c.react("PUT", path)
				}
				tx, err := f.e.pool.Begin(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				defer tx.Rollback(context.Background()) // a no-op after the commit
				if _, err := tx.Exec(t.Context(), item.lock, item.itemID); err != nil {
					t.Fatal(err)
				}
				var statuses [2]int
				var answers [2]any
				var wg sync.WaitGroup
				for i, c := range removers {
					wg.Add(1)
					go func() {
						defer wg.Done()
						statuses[i] = c.do("DELETE", path, nil, &answers[i])
					}()
				}
				waitForLockWaits(t, f.e, 2)
				if err := tx.Commit(t.Context()); err != nil {
					t.Fatal(err)
				}
				wg.Wait()
				for i := range removers {
					if statuses[i] != http.StatusOK {
						t.Fatalf("removal %d answered %d", i, statuses[i])
					}
					for _, g := range answers[i].([]any) {
						if g.(obj)["mine"] == true {
							t.Errorf("removal %d still shows the remover's reaction: %v", i, g)
						}
					}
				}
				// Removing a reaction that is not there answers with what is left.
				if got := reactionSummary(t, f.ada.react("DELETE", reactionPath(item.kind, item.itemID, "❤️"))); got != "" {
					t.Fatalf("after both removals: %q", got)
				}
			}
		})
	}
}
