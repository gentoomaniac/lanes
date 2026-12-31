package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// moveHistoryFixture is a card that has moved from board A to board B, as its history says it did,
// with the rows written directly (the route comes later), and four kinds of reader: one of A only,
// one of B only, one of both and the owner. The card was LT-149 on A and is 123 on B.
type moveHistoryFixture struct {
	e                         *env
	owner                     *client
	srcOnly, dstOnly, both    *client
	boardA, boardB            string
	slugA, slugB              string
	card, otherCard           string
	movedRow, leftRow, oldRow int64
}

const (
	movedCardTitle = "Fix the roof"
	boardBTitle    = "Beta"
)

func newMoveHistoryFixture(t *testing.T) moveHistoryFixture {
	t.Helper()
	e := newEnv(t)
	f := moveHistoryFixture{e: e, owner: e.register("owner")}
	f.srcOnly, f.dstOnly, f.both = e.register("src"), e.register("dst"), e.register("both")
	f.boardA = createBoard(f.owner, obj{"title": "Alpha"})
	f.boardB = createBoard(f.owner, obj{"title": boardBTitle})
	f.slugA = strOf(t, objOf(t, f.owner.expect(http.StatusOK, "GET", "/api/boards/"+f.boardA, nil), "board"), "slug")
	f.slugB = strOf(t, objOf(t, f.owner.expect(http.StatusOK, "GET", "/api/boards/"+f.boardB, nil), "board"), "slug")
	listA, listB := createList(f.owner, f.boardA, "To do"), createList(f.owner, f.boardB, "To do")
	for board, members := range map[string][]*client{f.boardA: {f.srcOnly, f.both}, f.boardB: {f.dstOnly, f.both}} {
		for _, member := range members {
			f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/members", obj{"user_id": member.id, "role": "editor"})
		}
	}
	f.card = createCard(f.owner, listA, movedCardTitle)
	f.otherCard = createCard(f.owner, listA, "Next to it")
	f.exec(`UPDATE cards SET board_id = $2, list_id = $3, number = 123 WHERE id = $1`, f.card, f.boardB, listB)

	moved := fmt.Sprintf(`{"from_board_id":%q,"from_number":149,"to_board_id":%q,"to_number":123,"from_list_id":%q,"list_id":%q,
		"labels_dropped":[{"name":"Bug","color":"red"}],
		"links_dropped":[{"name":"blocks","direction":"outward","other_card_id":%q}]}`, f.boardA, f.boardB, listA, listB, f.otherCard)
	left := fmt.Sprintf(`{"number":149,"title":%q,"to_board_id":%q}`, movedCardTitle, f.boardB)
	f.movedRow = f.activity(f.boardB, "card_moved_board", moved)
	f.leftRow = f.activity(f.boardA, "card_left_board", left)
	// A row of the card's life on A that nobody re-homed: it must not show the card's new title.
	f.oldRow = f.activity(f.boardA, "comment_added", `{}`)
	return f
}

func (f moveHistoryFixture) exec(query string, args ...any) {
	f.e.t.Helper()
	if _, err := f.e.pool.Exec(f.e.t.Context(), query, args...); err != nil {
		f.e.t.Fatalf("%s: %v", query, err)
	}
}

// activity writes a row of the card's history by the owner and returns its id.
func (f moveHistoryFixture) activity(boardID, kind, data string) int64 {
	f.e.t.Helper()
	var id int64
	err := f.e.pool.QueryRow(f.e.t.Context(),
		`INSERT INTO activity (board_id, card_id, user_id, kind, data) VALUES ($1, $2, $3, $4, $5::jsonb) RETURNING id`,
		boardID, f.card, f.owner.id, kind, data).Scan(&id)
	if err != nil {
		f.e.t.Fatal(err)
	}
	return id
}

// notify gives the user a notification for the row and returns its id.
func (f moveHistoryFixture) notify(user *client, activityID int64) int64 {
	f.e.t.Helper()
	var id int64
	err := f.e.pool.QueryRow(f.e.t.Context(), `INSERT INTO notifications (user_id, activity_id) VALUES ($1, $2) RETURNING id`, user.id, activityID).Scan(&id)
	if err != nil {
		f.e.t.Fatal(err)
	}
	return id
}

// refA and refB are the references the card had and has.
func (f moveHistoryFixture) refA() string { return f.slugA + "-149" }
func (f moveHistoryFixture) refB() string { return f.slugB + "-123" }

// namesTarget says whether the text names the board the card went to, by id, title, slug or
// reference: what a reader of the old board only must never see.
func (f moveHistoryFixture) namesTarget(text string) bool {
	return strings.Contains(text, f.boardB) || strings.Contains(text, boardBTitle) || strings.Contains(text, f.refB())
}

// namesSource says the same of the board the card came from, for a reader of the new one only.
func (f moveHistoryFixture) namesSource(text string) bool {
	return strings.Contains(text, f.boardA) || strings.Contains(text, "Alpha") || strings.Contains(text, f.refA())
}

func asText(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// item finds the feed item of the kind.
func item(t *testing.T, feed obj, kind string) obj {
	t.Helper()
	for _, candidate := range objsOf(t, feed, "items") {
		if candidate["kind"] == kind {
			return candidate
		}
	}
	t.Fatalf("no %s in %v", kind, feed)
	return nil
}

func TestBoardFeedOfTheOldBoardSaysThatTheCardLeftAndNeverWhereItWent(t *testing.T) {
	t.Parallel()
	f := newMoveHistoryFixture(t)

	feed := f.srcOnly.expect(http.StatusOK, "GET", "/api/boards/"+f.boardA+"/activity", nil)
	if f.namesTarget(asText(t, feed)) {
		t.Errorf("the feed of the old board names the new one: %v", feed)
	}
	left := item(t, feed, "card_left_board")
	data := objOf(t, left, "data")
	if left["card_title"] != movedCardTitle || data["ref"] != f.refA() || data["to_board_id"] != nil {
		t.Errorf("the entry of the card that left: %v", left)
	}
	// The row of an older stay does not follow the card: a snapshot is what the board knew.
	if title := item(t, feed, "comment_added")["card_title"]; title != nil {
		t.Errorf("an older row of the card shows its current title %v to a reader of the old board", title)
	}

	both := f.both.expect(http.StatusOK, "GET", "/api/boards/"+f.boardA+"/activity", nil)
	data = objOf(t, item(t, both, "card_left_board"), "data")
	if data["to_board_id"] != f.boardB || data["to_board_title"] != boardBTitle {
		t.Errorf("a reader of both boards: %v", data)
	}
	if title := item(t, both, "comment_added")["card_title"]; title != movedCardTitle {
		t.Errorf("a reader of the card's board sees the title %v of an older row, want it", title)
	}
}

func TestCardFeedNamesOnlyTheBoardsTheReaderMayRead(t *testing.T) {
	t.Parallel()
	f := newMoveHistoryFixture(t)
	url := "/api/cards/" + f.card + "/activity"
	f.srcOnly.expectStatus(http.StatusNotFound, "GET", url, nil)

	dst := f.dstOnly.expect(http.StatusOK, "GET", url, nil)
	if f.namesSource(asText(t, dst)) {
		t.Errorf("the card's feed names the board it came from to a reader of the new one only: %v", dst)
	}
	data := objOf(t, item(t, dst, "card_moved_board"), "data")
	if data["to_ref"] != f.refB() || data["to_board_title"] != boardBTitle || data["from_board_id"] != nil {
		t.Errorf("the entry for a reader of the new board only: %v", data)
	}
	dropped := objsOf(t, data, "links_dropped")
	if len(dropped) != 1 || dropped[0]["name"] != "blocks" || dropped[0]["ref"] != nil || dropped[0]["other_card_id"] != nil {
		t.Errorf("the dropped link names a card the reader cannot read: %v", dropped)
	}
	for _, feedItem := range objsOf(t, dst, "items") {
		if feedItem["kind"] == "card_left_board" {
			t.Errorf("the feed of the card holds the entry of the old board: %v", feedItem)
		}
	}

	both := f.both.expect(http.StatusOK, "GET", url, nil)
	data = objOf(t, item(t, both, "card_moved_board"), "data")
	if data["from_ref"] != f.refA() || data["from_board_title"] != "Alpha" || data["to_ref"] != f.refB() {
		t.Errorf("the entry for a reader of both boards: %v", data)
	}
	dropped = objsOf(t, data, "links_dropped")
	if len(dropped) != 1 || dropped[0]["ref"] != f.slugA+"-2" || dropped[0]["other_card_id"] != nil {
		t.Errorf("the dropped link for a reader of the other card: %v", dropped)
	}
}

func TestMyActivityRedactsTheMoveForWhoLostTheNewBoard(t *testing.T) {
	t.Parallel()
	f := newMoveHistoryFixture(t)
	f.exec(`UPDATE activity SET user_id = $1`, f.both.id)

	all := f.both.expect(http.StatusOK, "GET", "/api/me/activity", nil)
	if data := objOf(t, item(t, all, "card_left_board"), "data"); data["to_board_title"] != boardBTitle {
		t.Errorf("a reader of both boards: %v", data)
	}
	f.exec(`DELETE FROM board_members WHERE board_id = $1 AND user_id = $2`, f.boardB, f.both.id)
	after := f.both.expect(http.StatusOK, "GET", "/api/me/activity", nil)
	if f.namesTarget(asText(t, after)) {
		t.Errorf("my activity names the board the card went to after I lost it: %v", after)
	}
	if title := item(t, after, "comment_added")["card_title"]; title != nil {
		t.Errorf("my activity shows the current title %v of a card on a board I cannot read", title)
	}
	if title := item(t, after, "card_left_board")["card_title"]; title != movedCardTitle {
		t.Errorf("the entry of the card that left shows %v, want its snapshot", title)
	}
}

func notificationOf(t *testing.T, list obj, id int64) obj {
	t.Helper()
	for _, candidate := range objsOf(t, list, "notifications") {
		if candidate["id"] == float64(id) {
			return candidate
		}
	}
	t.Fatalf("notification %d is not in %v", id, list)
	return nil
}

// publish sends what recordActivity sends on commit, so that the stream of the user builds the
// frame of the notification.
func (f moveHistoryFixture) publish(user *client, notificationID int64) {
	f.e.t.Helper()
	f.exec(`SELECT pg_notify('notification_events', json_build_object('user_id', $1::text, 'notification_id', $2::bigint)::text)`, user.id, notificationID)
}

func TestNotificationsOfAMovedCardNameWhatTheRecipientMayRead(t *testing.T) {
	t.Parallel()
	f := newMoveHistoryFixture(t)
	stale := f.notify(f.srcOnly, f.oldRow)
	staleForBoth := f.notify(f.both, f.oldRow)
	movedForDst := f.notify(f.dstOnly, f.movedRow)
	movedForBoth := f.notify(f.both, f.movedRow)
	srcStream, dstStream, bothStream := f.srcOnly.mustOpenStream(""), f.dstOnly.mustOpenStream(""), f.both.mustOpenStream("")

	list := f.srcOnly.expect(http.StatusOK, "GET", "/api/notifications", nil)
	entry := notificationOf(t, list, stale)
	if entry["card"] != nil || f.namesTarget(asText(t, list)) || strings.Contains(asText(t, list), movedCardTitle) {
		t.Errorf("a reader of the old board only is told about the card: %v", list)
	}
	f.publish(f.srcOnly, stale)
	if frame := srcStream.next(); objOf(t, frame, "notification")["card"] != nil || strings.Contains(asText(t, frame), movedCardTitle) || f.namesTarget(asText(t, frame)) {
		t.Errorf("the frame for a reader of the old board only: %v", frame)
	}

	if card := objOf(t, notificationOf(t, f.both.expect(http.StatusOK, "GET", "/api/notifications", nil), staleForBoth), "card"); card["title"] != movedCardTitle || card["ref"] != f.refB() {
		t.Errorf("a reader of the card's board gets %v, want its title and reference", card)
	}

	dstList := f.dstOnly.expect(http.StatusOK, "GET", "/api/notifications", nil)
	data := objOf(t, notificationOf(t, dstList, movedForDst), "data")
	if f.namesSource(asText(t, data)) || data["to_ref"] != f.refB() {
		t.Errorf("a reader of the new board only: %v", data)
	}
	f.publish(f.dstOnly, movedForDst)
	if frame := dstStream.next(); f.namesSource(asText(t, objOf(t, frame, "notification")["data"])) {
		t.Errorf("the frame for a reader of the new board only names the old one: %v", frame)
	}
	bothData := objOf(t, notificationOf(t, f.both.expect(http.StatusOK, "GET", "/api/notifications", nil), movedForBoth), "data")
	if bothData["from_ref"] != f.refA() || bothData["from_slug"] != f.slugA {
		t.Errorf("a reader of both boards: %v", bothData)
	}
	f.publish(f.both, movedForBoth)
	if frame := bothStream.next(); objOf(t, objOf(t, frame, "notification"), "data")["from_ref"] != f.refA() {
		t.Errorf("the frame for a reader of both boards: %v", frame)
	}
}

// TestSummaryDropsTheNotificationOfACardOnABoardTheUserCannotRead: the notification was made
// while the card was on the board the user reads; the card is on another board now.
func TestSummaryDropsTheNotificationOfACardOnABoardTheUserCannotRead(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	card := c.addCard(c.todo, "Watched card", time.Time{})
	c.bob.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/watch", nil)
	c.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "hello"})
	c.settle(at(c, -time.Hour))
	expectIn(t, c.text(), "1 unread notification", "commented on")

	elsewhere := createBoard(c.owner, obj{"title": "Elsewhere"})
	elsewhereList := createList(c.owner, elsewhere, "To do")
	c.exec(`UPDATE cards SET board_id = $2, list_id = $3, number = 77 WHERE id = $1`, card, elsewhere, elsewhereList)
	if msg := c.build(nil); msg != nil {
		t.Fatalf("a notification about a card that left the readable boards made a summary:\n%s", msg.Text)
	}
}

// TestAPushRetryDoesNotNameACardThatMovedToABoardTheRecipientCannotRead: the retry builds its
// message at the moment it is sent, through the same loader as the live frame.
func TestAPushRetryDoesNotNameACardThatMovedToABoardTheRecipientCannotRead(t *testing.T) {
	t.Parallel()
	f := newPushFixture(t)
	f.queuedRetry()
	elsewhere := createBoard(f.owner, obj{"title": "Elsewhere"})
	elsewhereList := createList(f.owner, elsewhere, "To do")
	f.exec(`UPDATE cards SET board_id = $2, list_id = $3, number = 77 WHERE id = $1`, f.card, elsewhere, elsewhereList)
	f.clock.Advance(5 * time.Second)

	messages := f.waitForMessages(2)
	if first := string(messages[0].Payload); !strings.Contains(first, "Release plan") {
		t.Fatalf("the first message does not name the card, so the test proves nothing: %s", first)
	}
	for _, secret := range []string{"Release plan", "Elsewhere", "EL-77"} {
		if retry := string(messages[1].Payload); strings.Contains(retry, secret) {
			t.Errorf("the retry names %q of a card on a board the recipient cannot read: %s", secret, retry)
		}
	}
}

// TestDigestDoesNotNameACardThatIsOnABoardTheRecipientCannotRead is the same for the mail copy:
// it is built at send time, through the one loader.
func TestDigestDoesNotNameACardThatIsOnABoardTheRecipientCannotRead(t *testing.T) {
	t.Parallel()
	f := newDigestFixture(t)
	f.comment("first")
	f.age(11 * time.Minute)
	elsewhere := createBoard(f.owner, obj{"title": "Elsewhere"})
	elsewhereList := createList(f.owner, elsewhere, "To do")
	f.exec(`UPDATE cards SET board_id = $2, list_id = $3, number = 77 WHERE id = $1`, f.card, elsewhere, elsewhereList)

	f.run()
	messages := f.smtp.WaitForMessages(t, 1)
	for _, secret := range []string{"Release plan", "Elsewhere", elsewhere, "EL-77"} {
		if strings.Contains(messages[0].Data, secret) {
			t.Errorf("the mail names %q of a card on a board the recipient cannot read:\n%s", secret, messages[0].Data)
		}
	}
}
