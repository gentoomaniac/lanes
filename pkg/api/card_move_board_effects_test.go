package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// expectEventOn reads the stream until it carries the event of the type about the card.
func expectEventOn(t *testing.T, stream *eventStream, boardID, eventType, cardID string) {
	t.Helper()
	var seen []string
	for range 10 {
		e := stream.next()
		if e["type"] == eventType && e["board_id"] == boardID && e["card_id"] == cardID {
			return
		}
		seen = append(seen, fmt.Sprint(e["type"]))
	}
	t.Fatalf("no %s of the card on board %s, only %v", eventType, boardID, seen)
}

func labelNamesOf(t *testing.T, card obj) []string {
	t.Helper()
	names := []string{}
	for _, l := range objsOf(t, card, "labels") {
		names = append(names, strOf(t, l, "name")+"/"+strOf(t, l, "color"))
	}
	slices.Sort(names)
	return names
}

func (f crossFixture) historyOf(kind string) []obj {
	f.e.t.Helper()
	rows, err := f.e.pool.Query(f.e.t.Context(), `SELECT board_id::text, data FROM activity WHERE card_id = $1 AND kind = $2 ORDER BY id`, f.card, kind)
	if err != nil {
		f.e.t.Fatal(err)
	}
	defer rows.Close()
	var history []obj
	for rows.Next() {
		var boardID string
		var data []byte
		if err := rows.Scan(&boardID, &data); err != nil {
			f.e.t.Fatal(err)
		}
		entry := obj{"board_id": boardID}
		if err := json.Unmarshal(data, &entry); err != nil {
			f.e.t.Fatal(err)
		}
		entry["board_id"] = boardID
		history = append(history, entry)
	}
	return history
}

// TestAMovedCardsOldNotificationDoesNotNameAListOfABoardTheRecipientLeft: the notification of a
// move within A went with the card to B, which the recipient still reads; the list it names is of
// A, which they left, and has been renamed since.
func TestAMovedCardsOldNotificationDoesNotNameAListOfABoardTheRecipientLeft(t *testing.T) {
	t.Parallel()
	f := newCrossFixture(t)
	other := createList(f.owner, f.sourceID, "Public name")
	f.editor.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+f.card+"/watch", nil)
	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+f.card+"/move", obj{"list_id": other, "index": 0})
	f.owner.expect(http.StatusOK, "POST", "/api/cards/"+f.card+"/move-board", obj{"list_id": f.todo})
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+f.sourceID+"/members/"+f.editor.id, nil)
	f.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+other, obj{"title": "Private plans"})

	list := f.editor.expect(http.StatusOK, "GET", "/api/notifications", nil)
	var sawMove bool
	for _, n := range objsOf(t, list, "notifications") {
		if n["kind"] == "card_moved" {
			sawMove = true
		}
	}
	if !sawMove {
		t.Fatalf("the test proves nothing without the notification of the move: %v", list)
	}
	if strings.Contains(asText(t, list), "Private plans") {
		t.Errorf("the notification names a list of a board the recipient left: %v", list)
	}
}

func TestLabelsAreMatchedByNameAndTheRestIsNamedInTheHistory(t *testing.T) {
	t.Parallel()
	f := newCrossFixture(t)
	label := func(boardID, name, color string) string {
		return id(f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+boardID+"/labels", obj{"name": name, "color": color}))
	}
	put := func(labelID string) {
		f.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+f.card+"/labels/"+labelID, nil)
	}
	put(label(f.sourceID, "Bug", "red"))
	put(label(f.sourceID, "Urgent", "purple"))
	// A label with no name matches the one of its colour.
	for _, l := range objsOf(t, f.owner.expect(http.StatusOK, "GET", "/api/boards/"+f.sourceID, nil), "labels") {
		if l["color"] == "green" && l["name"] == "" {
			put(id(l))
		}
	}
	label(f.boardID, "  bug ", "blue")

	moved := f.move(f.editor, http.StatusOK, f.card, f.todo, nil)

	if got := labelNamesOf(t, moved); !slices.Equal(got, []string{"  bug /blue", "/green"}) {
		t.Errorf("labels after the move: %v", got)
	}
	data := f.historyOf("card_moved_board")[0]
	dropped := objsOf(t, data, "labels_dropped")
	if len(dropped) != 1 || dropped[0]["name"] != "Urgent" || dropped[0]["color"] != "purple" || dropped[0]["reason"] != "no match" {
		t.Errorf("the history names the dropped labels %v", dropped)
	}
	if got := listOf(t, data, "labels_carried"); len(got) != 2 {
		t.Errorf("the history names the carried labels %v", got)
	}
	// No label of the target was made, and the source board keeps its own.
	if n := f.e.count(`SELECT count(*) FROM labels WHERE board_id = $1 AND name = 'Urgent'`, f.boardID); n != 0 {
		t.Error("a label was made on the target board")
	}
}

func TestPeopleWhoCannotReadTheNewBoardAsMembersLeaveTheCard(t *testing.T) {
	t.Parallel()
	f := newCrossFixture(t)
	sourceOnly := f.e.register("sourceonly")
	viewerOnBoth := f.e.register("viewer")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.sourceID+"/members", obj{"user_id": sourceOnly.id, "role": "editor"})
	for _, board := range []string{f.sourceID, f.boardID} {
		f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/members", obj{"user_id": viewerOnBoth.id, "role": "viewer"})
	}
	for _, member := range []*client{sourceOnly, viewerOnBoth, f.editor} {
		f.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+f.card+"/members/"+member.id, nil)
		member.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+f.card+"/watch", nil)
	}
	sourceOnly.expectStatus(http.StatusNoContent, "PUT", "/api/boards/"+f.sourceID+"/watch", nil)

	moved := f.move(f.owner, http.StatusOK, f.card, f.todo, nil)

	var memberIDs []string
	for _, m := range objsOf(t, moved, "members") {
		memberIDs = append(memberIDs, strOf(t, m, "user_id"))
	}
	if slices.Contains(memberIDs, sourceOnly.id) || !slices.Contains(memberIDs, viewerOnBoth.id) || !slices.Contains(memberIDs, f.editor.id) {
		t.Errorf("members after the move: %v", memberIDs)
	}
	watching := func(user *client) int {
		return f.e.count(`SELECT count(*) FROM watches WHERE user_id = $1 AND object_kind = 'card' AND object_id = $2`, user.id, f.card)
	}
	if watching(sourceOnly) != 0 || watching(viewerOnBoth) != 1 || watching(f.editor) != 1 {
		t.Errorf("card watches after the move: %d %d %d", watching(sourceOnly), watching(viewerOnBoth), watching(f.editor))
	}
	// A watch of the old board or list is not the card's.
	if n := f.e.count(`SELECT count(*) FROM watches WHERE user_id = $1 AND object_kind = 'board' AND object_id = $2`, sourceOnly.id, f.sourceID); n != 1 {
		t.Errorf("%d watches of the old board are left, want 1", n)
	}
	data := f.historyOf("card_moved_board")[0]
	removedMembers, removedWatchers := objsOf(t, data, "members_removed"), objsOf(t, data, "watchers_removed")
	if len(removedMembers) != 1 || removedMembers[0]["id"] != sourceOnly.id || removedMembers[0]["name"] != "sourceonly" ||
		len(removedWatchers) != 1 || removedWatchers[0]["id"] != sourceOnly.id {
		t.Errorf("the history names %v and %v", removedMembers, removedWatchers)
	}
}

func TestWatchersWhoKeepAccessHearOfTheMoveAndTheOthersDoNot(t *testing.T) {
	t.Parallel()
	f := newCrossFixture(t)
	sourceOnly := f.e.register("sourceonly")
	quiet := f.e.register("quiet")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.sourceID+"/members", obj{"user_id": sourceOnly.id, "role": "editor"})
	// A viewer sees the changes of a board only when its setting allows: here it does not.
	for _, board := range []string{f.sourceID, f.boardID} {
		f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/members", obj{"user_id": quiet.id, "role": "viewer"})
	}
	for _, watcher := range []*client{sourceOnly, quiet, f.editor, f.owner} {
		watcher.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+f.card+"/watch", nil)
	}
	f.e.exec(`DELETE FROM notifications`)

	f.move(f.owner, http.StatusOK, f.card, f.todo, nil)

	for name, c := range map[string]struct {
		user *client
		want int
	}{"an editor of both boards that watches the card": {f.editor, 1}, "a watcher who lost access": {sourceOnly, 0}, "a viewer of a board with the changes hidden": {quiet, 0}, "the person who moved it": {f.owner, 0}} {
		if got := countKind(notificationKindsShownTo(c.user), "card_moved_board"); got != c.want {
			t.Errorf("%s hears of the move %d times, want %d", name, got, c.want)
		}
	}
	if got := countKind(notificationKindsShownTo(sourceOnly), "card_left_board"); got != 0 {
		t.Error("the entry of the board that lost the card notified someone")
	}
}

func TestTheHistoryOfAMoveIsOneEntryPerBoardAndTheCardsOwnRowsGoWithIt(t *testing.T) {
	t.Parallel()
	f := newCrossFixture(t)
	f.editor.expect(http.StatusCreated, "POST", "/api/cards/"+f.card+"/comments", obj{"body": "before"})
	sourceOnly := f.e.register("sourceonly")
	f.owner.expect(http.StatusCreated, "POST", "/api/boards/"+f.sourceID+"/members", obj{"user_id": sourceOnly.id, "role": "editor"})

	f.move(f.editor, http.StatusOK, f.card, f.todo, nil)

	moved, left := f.historyOf("card_moved_board"), f.historyOf("card_left_board")
	if len(moved) != 1 || len(left) != 1 || moved[0]["board_id"] != f.boardID || left[0]["board_id"] != f.sourceID {
		t.Fatalf("history rows: moved %v, left %v", moved, left)
	}
	if moved[0]["from_board_id"] != f.sourceID || moved[0]["from_number"] != float64(3) || moved[0]["to_board_id"] != f.boardID ||
		moved[0]["to_number"] != float64(3) || moved[0]["list_id"] != f.todo || moved[0]["from_list_id"] != f.sourceList {
		t.Errorf("the entry of the new board: %v", moved[0])
	}
	if left[0]["number"] != float64(3) || left[0]["title"] != "Fix the roof" || left[0]["to_board_id"] != f.boardID {
		t.Errorf("the entry of the old board: %v", left[0])
	}
	// What is stored names no slug and no title of a board.
	var stored string
	if err := f.e.pool.QueryRow(t.Context(), `SELECT string_agg(data::text, ' ') FROM activity WHERE card_id = $1 AND kind IN ('card_moved_board', 'card_left_board')`, f.card).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Alpha", f.slugA, "Work"} {
		if strings.Contains(stored, `"`+name+`"`) || strings.Contains(stored, name+"-") {
			t.Errorf("the stored rows name %q: %s", name, stored)
		}
	}
	// The card's other rows moved with it; the old board keeps only the entry that says it left.
	if n := f.e.count(`SELECT count(*) FROM activity WHERE card_id = $1 AND board_id = $2 AND kind <> 'card_left_board'`, f.card, f.sourceID); n != 0 {
		t.Errorf("%d rows of the card are left on the old board", n)
	}
	feed := sourceOnly.expect(http.StatusOK, "GET", "/api/boards/"+f.sourceID+"/activity", nil)
	for _, entry := range objsOf(t, feed, "items") {
		if entry["card_id"] == f.card && entry["kind"] != "card_left_board" {
			t.Errorf("the old board's feed still has %v of the card", entry["kind"])
		}
	}
	if strings.Contains(asText(t, feed), "Work") {
		t.Errorf("the old board's feed names the new board: %v", feed)
	}

	// Back again: the rows follow it, the entries of the boards it left stay on them.
	f.move(f.editor, http.StatusOK, f.card, f.sourceList, nil)
	if n := f.e.count(`SELECT count(*) FROM activity WHERE card_id = $1 AND board_id = $2 AND kind <> 'card_left_board'`, f.card, f.sourceID); n < 3 {
		t.Errorf("only %d rows of the card are on the board it came back to", n)
	}
	if n := f.e.count(`SELECT count(*) FROM activity WHERE card_id = $1 AND kind = 'card_left_board'`, f.card); n != 2 {
		t.Errorf("%d entries of boards the card left, want 2", n)
	}
	if n := f.e.count(`SELECT count(*) FROM activity WHERE card_id = $1 AND kind = 'card_left_board' AND board_id = $2`, f.card, f.boardID); n != 1 {
		t.Errorf("%d left entries on the board it left second, want 1", n)
	}
}

func TestTheBoardsStreamsGetTheEventsOfTheMove(t *testing.T) {
	t.Parallel()
	f := newCrossFixture(t)
	sourceStream, targetStream := f.owner.mustOpenStream(f.sourceID), f.owner.mustOpenStream(f.boardID)

	f.move(f.editor, http.StatusOK, f.card, f.todo, nil)

	expectEventOn(t, sourceStream, f.sourceID, "card.deleted", f.card)
	expectEventOn(t, targetStream, f.boardID, "card.created", f.card)
}

func TestARefusedMoveSendsNoEventAndWritesNothing(t *testing.T) {
	t.Parallel()
	f := newCrossFixture(t)
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+f.card, obj{"archived": true})
	sourceStream := f.owner.mustOpenStream(f.sourceID)
	f.move(f.editor, http.StatusConflict, f.card, f.todo, nil)
	sourceStream.expectNoEvent()
	if f.e.count(`SELECT count(*) FROM activity WHERE kind IN ('card_moved_board', 'card_left_board')`) != 0 {
		t.Error("a refused move wrote history")
	}
}

func TestOnlyTheRulesOfTheListTheCardArrivesInRun(t *testing.T) {
	t.Parallel()
	f := newCrossFixture(t)
	f.putRuleAsOwner(f.todo, f.markerAction("📥"))
	f.putRule(f.owner, http.StatusOK, f.sourceList, f.markerAction("🔵"))
	f.putRule(f.owner, http.StatusOK, f.done, f.markerAction("🟢"))

	moved := f.move(f.editor, http.StatusOK, f.card, f.todo, nil)

	if moved["marker"] != "📥" {
		t.Errorf("the marker after the move: %v, want the one of the list the card arrived in", moved["marker"])
	}
	if n := f.e.count(`SELECT count(*) FROM activity WHERE card_id = $1 AND kind = 'automation_ran'`, f.card); n != 1 {
		t.Errorf("%d automation runs, want one", n)
	}
}

func TestLinksOfATypeLocalToTheOldBoardAreConvertedOrDroppedAndTheOldBoardCanBeDeleted(t *testing.T) {
	t.Parallel()
	f := newLinkFixtureOn(t)
	global := f.link(f.card, "relates to", f.sibling, "outward")
	twinType := id(f.owner.expect(http.StatusCreated, "POST", "/api/link-types", obj{"board_id": f.sourceID, "outward_name": "blocks", "inward_name": "is blocked by", "blocks_target": true}))
	lonelyType := id(f.owner.expect(http.StatusCreated, "POST", "/api/link-types", obj{"board_id": f.sourceID, "outward_name": "fixes", "inward_name": "is fixed by"}))
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+f.card+"/links", obj{"link_type_id": twinType, "other_card_id": f.sibling})
	f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+f.sibling+"/links", obj{"link_type_id": lonelyType, "other_card_id": f.card})

	moved := f.move(f.editor, http.StatusOK, f.card, f.todo, nil)
	_ = moved

	var names []string
	for _, link := range f.editor.expectList(http.StatusOK, "GET", "/api/cards/"+f.card+"/links", nil) {
		names = append(names, strOf(t, link, "name"))
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"blocks", "relates to"}) {
		t.Errorf("the links after the move: %v, want the global one and the converted one", names)
	}
	if n := f.e.count(`SELECT count(*) FROM card_links WHERE id = $1`, id(global)); n != 1 {
		t.Error("the link of a global type was touched")
	}
	dropped := objsOf(t, f.historyOf("card_moved_board")[0], "links_dropped")
	if len(dropped) != 1 || dropped[0]["name"] != "is fixed by" || dropped[0]["direction"] != "inward" || dropped[0]["other_card_id"] != f.sibling {
		t.Errorf("the history names the dropped links %v", dropped)
	}
	// The old board holds no link of one of its types to a card elsewhere, so it can go.
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+f.sourceID, nil)
}

// linkedFixture is a crossFixture with a second card on the source board and the link types.
type linkedFixture struct {
	crossFixture
	sibling string
	types   map[string]string
}

func newLinkFixtureOn(t *testing.T) linkedFixture {
	t.Helper()
	f := linkedFixture{crossFixture: newCrossFixture(t), types: map[string]string{}}
	f.sibling = f.addSourceCard("sibling")
	for _, linkType := range f.owner.expectList(http.StatusOK, "GET", "/api/link-types", nil) {
		f.types[strOf(t, linkType, "outward_name")] = id(linkType)
	}
	return f
}

func (f linkedFixture) link(card, typeName, other, direction string) obj {
	return f.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/links", obj{"link_type_id": f.types[typeName], "other_card_id": other, "direction": direction})
}
