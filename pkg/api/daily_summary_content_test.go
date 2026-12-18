package api_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/mail"
)

// summaryContent is a board with bob on it as an editor, who has the summary on, in UTC. The
// summaries are built for a fixed clock, Friday 18 December 2026 12:00 UTC.
type summaryContent struct {
	mailEnv
	boardFixture
	bob *client
	now time.Time
	// lastActivity is the highest activity id that settle has dated already.
	lastActivity int64
}

func newSummaryContent(t *testing.T) *summaryContent {
	t.Helper()
	m := newMailEnv(t)
	f := newBoardFixture(m.env)
	bob := m.register("bob")
	f.addBoardMember(bob, "editor")
	c := &summaryContent{mailEnv: m, boardFixture: f, bob: bob, now: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)}
	c.exec(`UPDATE users SET daily_summary = true, daily_summary_time_zone = 'UTC', notification_mail_confirmed_email = email WHERE id = $1`, bob.id)
	c.exec(`UPDATE notifications SET read_at = now()`) // what setting the board up made is not part of the tests
	c.settle(c.now.Add(-30 * 24 * time.Hour))
	return c
}

// settle dates the activity made since the last call: the API stamps it with the real clock.
func (c *summaryContent) settle(at time.Time) {
	c.t.Helper()
	c.exec(`UPDATE activity SET created_at = $1 WHERE id > $2`, at, c.lastActivity)
	if err := c.pool.QueryRow(context.Background(), `SELECT coalesce(max(id), 0) FROM activity`).Scan(&c.lastActivity); err != nil {
		c.t.Fatal(err)
	}
}

// addCard makes a card in the list that bob is a member of, due at due (not due when zero), and
// dates what making it logged long ago, so that it does not count as a change.
func (c *summaryContent) addCard(listID, title string, due time.Time) string {
	c.t.Helper()
	card := createCard(c.owner, listID, title)
	c.settle(c.now.Add(-30 * 24 * time.Hour))
	if !due.IsZero() {
		c.exec(`UPDATE cards SET due_at = $2 WHERE id = $1`, card, due)
	}
	c.exec(`INSERT INTO card_members (card_id, user_id) VALUES ($1, $2)`, card, c.bob.id)
	return card
}

// build is the summary mail of bob as of the clock, with prevAt as the time of the summary before.
func (c *summaryContent) build(prevAt *time.Time) *mail.Message {
	c.t.Helper()
	return c.buildFor(c.bob, c.now, prevAt)
}

func (c *summaryContent) buildFor(user *client, now time.Time, prevAt *time.Time) *mail.Message {
	c.t.Helper()
	msg, err := api.BuildSummaryMail(context.Background(), c.pool, user.id, now, prevAt)
	if err != nil {
		c.t.Fatal(err)
	}
	return msg
}

// text is the text of the summary, which must exist.
func (c *summaryContent) text() string {
	c.t.Helper()
	msg := c.build(nil)
	if msg == nil {
		c.t.Fatal("no summary was built")
	}
	return msg.Text
}

func (c *summaryContent) set(assignments string, args ...any) {
	c.t.Helper()
	c.exec(`UPDATE users SET `+assignments+` WHERE id = $1`, append([]any{c.bob.id}, args...)...)
}

// sectionsOf cuts the text of a summary at its headings, the lines that are underlined with dashes.
func sectionsOf(text string) map[string]string {
	sections := map[string]string{}
	lines := strings.Split(text, "\n")
	heading := ""
	for i, line := range lines {
		if i+1 < len(lines) && line != "" && strings.Trim(lines[i+1], "-") == "" && lines[i+1] != "" {
			heading = line
			continue
		}
		if heading != "" && !strings.HasPrefix(line, "---") {
			sections[heading] += line + "\n"
		}
	}
	return sections
}

func at(c *summaryContent, d time.Duration) time.Time { return c.now.Add(d) }

func expectIn(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("the summary lacks %q:\n%s", want, text)
		}
	}
}

func expectNotIn(t *testing.T, text string, unwanted ...string) {
	t.Helper()
	for _, bad := range unwanted {
		if strings.Contains(text, bad) {
			t.Errorf("the summary has %q:\n%s", bad, text)
		}
	}
}

func TestSummaryHasEachSectionAndEachSwitchHidesIt(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	c.addCard(c.todo, "Late card", at(c, -2*time.Hour))
	c.addCard(c.todo, "Today card", at(c, 2*time.Hour))
	c.addCard(c.todo, "Soon card", at(c, 48*time.Hour))
	changed := c.addCard(c.todo, "Changed card", time.Time{})
	c.bob.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+changed+"/watch", nil)
	c.owner.expect(http.StatusCreated, "POST", "/api/cards/"+changed+"/comments", obj{"body": "something happened"})
	c.settle(at(c, -time.Hour))

	msg := c.build(nil)
	if msg == nil {
		t.Fatal("no summary")
	}
	expectIn(t, msg.Text, "Overdue (1)", "Late card", "Due today (1)", "Today card", "Due in the next 7 days (1)", "Soon card",
		"Assigned cards that changed (1)", "Changed card", "1 unread notification", "commented on")
	if msg.Subject != "Your Lanes summary, Fri 18 Dec: 1 overdue, 1 due today" {
		t.Errorf("subject %q", msg.Subject)
	}
	if msg.To != "bob@example.com" {
		t.Errorf("to %q", msg.To)
	}

	for column, hidden := range map[string][]string{
		"daily_summary_overdue":       {"Overdue", "Late card"},
		"daily_summary_due":           {"Due today", "Today card"},
		"daily_summary_soon":          {"Due in the next", "Soon card"},
		"daily_summary_changed":       {"that changed"},
		"daily_summary_notifications": {"unread notification"},
	} {
		c.set(column + " = false")
		expectNotIn(t, c.text(), hidden...)
		c.set(column + " = true")
	}
}

func TestSummaryUndatedCardsAppearOnlyAsChanged(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	c.addCard(c.todo, "Undated card", time.Time{})
	if msg := c.build(nil); msg != nil {
		t.Fatalf("an undated card that did not change made a summary:\n%s", msg.Text)
	}
}

func TestSummarySectionsAreCutAtTheBoundariesOfTheUsersDay(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	// Midnight: the end of today is 00:00 of the 19th, and the next 3 days end 00:00 of the 22nd.
	c.set(`daily_summary_soon_days = 3`)
	for title, due := range map[string]time.Time{
		"Just late":     at(c, -time.Second),
		"Exactly now":   c.now,
		"Last of today": time.Date(2026, 12, 18, 23, 59, 59, 0, time.UTC),
		"First of soon": time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC),
		"Last of soon":  time.Date(2026, 12, 21, 23, 59, 59, 0, time.UTC),
		"After soon":    time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC),
	} {
		c.addCard(c.todo, title, due)
	}
	sections := sectionsOf(c.text())
	section := func(title string) string { return sections[title] }
	expectIn(t, section("Overdue (1)"), "Just late")
	expectIn(t, section("Due today (2)"), "Exactly now", "Last of today")
	expectIn(t, section("Due in the next 3 days (2)"), "First of soon", "Last of soon")
	expectNotIn(t, strings.Join(slices.Collect(maps.Values(sections)), "\n"), "After soon")
}

func TestSummaryDaysAreTheUsersOwn(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	// 13:00 in Berlin: the day ends at 23:00 UTC.
	c.set(`daily_summary_time_zone = 'Europe/Berlin'`)
	c.addCard(c.todo, "Before midnight in Berlin", time.Date(2026, 12, 18, 22, 30, 0, 0, time.UTC))
	c.addCard(c.todo, "After midnight in Berlin", time.Date(2026, 12, 18, 23, 30, 0, 0, time.UTC))
	text := c.text()
	expectIn(t, text, "Due today (1)", "Due in the next 7 days (1)", "due Fri 18 Dec, 23:30", "due Sat 19 Dec, 00:30")
}

func TestWeeklySummaryLooksAWeekAhead(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	c.set(`daily_summary_frequency = 'weekly', daily_summary_weekday = 5, daily_summary_soon_days = 2`)
	c.addCard(c.todo, "Tomorrow", time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC))
	c.addCard(c.todo, "Last day of the week", time.Date(2026, 12, 24, 23, 0, 0, 0, time.UTC))
	c.addCard(c.todo, "First of the following", time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC))
	c.addCard(c.todo, "Last of the following", time.Date(2026, 12, 26, 23, 0, 0, 0, time.UTC))
	c.addCard(c.todo, "Beyond", time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC))
	msg := c.build(nil)
	expectIn(t, msg.Text, "Due this week (2)", "Tomorrow", "Last day of the week", "Due in the following 2 days (2)", "First of the following", "Last of the following")
	expectNotIn(t, msg.Text, "Beyond", "Due today")
	if msg.Subject != "Your Lanes week, Fri 18 Dec: 2 due this week" {
		t.Errorf("subject %q", msg.Subject)
	}
	c.set(`daily_summary_soon_days = 1`)
	expectIn(t, c.text(), "Due in the following day (1)", "First of the following")
}

func TestSummaryLeavesDoneCardsOut(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	c.addCard(c.todo, "Open card", at(c, -time.Hour))
	inDone := c.addCard(c.done, "In the done list", at(c, -time.Hour))
	complete := c.addCard(c.todo, "Complete card", at(c, -time.Hour))
	archived := c.addCard(c.todo, "Archived card", at(c, -time.Hour))
	c.exec(`UPDATE lists SET is_done = true WHERE id = $1`, c.done)
	c.exec(`UPDATE cards SET due_complete = true WHERE id = $1`, complete)
	c.exec(`UPDATE cards SET archived = true WHERE id = $1`, archived)
	_ = inDone
	text := c.text()
	expectIn(t, text, "Overdue (1)", "Open card")
	expectNotIn(t, text, "In the done list", "Complete card", "Archived card")
}

func TestSummaryListsOnlyAssignedCardsUnlessToldOtherwise(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	c.addCard(c.todo, "Mine", at(c, -time.Hour))
	other := createCard(c.owner, c.todo, "Somebody else's")
	c.settle(at(c, -30*24*time.Hour))
	c.exec(`UPDATE cards SET due_at = $2 WHERE id = $1`, other, at(c, -time.Hour))
	expectNotIn(t, c.text(), "Somebody else's")
	c.set(`daily_summary_assigned_only = false`)
	expectIn(t, c.text(), "Overdue (2)", "Mine", "Somebody else's")
}

func TestSummaryBoardsFollowAccessAndThePickedSet(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	c.addCard(c.todo, "On the work board", at(c, -time.Hour))
	other := createBoard(c.bob, obj{"title": "Home"})
	otherList := createList(c.bob, other, "To do")
	homeCard := createCard(c.bob, otherList, "On the home board")
	c.settle(at(c, -30*24*time.Hour))
	c.exec(`UPDATE cards SET due_at = $2 WHERE id = $1`, homeCard, at(c, -time.Hour))
	c.exec(`INSERT INTO card_members (card_id, user_id) VALUES ($1, $2)`, homeCard, c.bob.id)
	expectIn(t, c.text(), "Overdue (2)", "On the work board", "On the home board", "Work", "Home")

	// Only the picked boards.
	c.bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"daily_summary_all_boards": false, "daily_summary_boards": []string{other}})
	text := c.text()
	expectIn(t, text, "Overdue (1)", "On the home board")
	expectNotIn(t, text, "On the work board")
	c.bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"daily_summary_boards": []string{other, c.boardID}})
	expectIn(t, c.text(), "Overdue (2)")

	// A board the user lost is skipped, and its row kept; with nothing left, nothing is sent at
	// all, notifications included.
	c.exec(`DELETE FROM board_members WHERE board_id = $1 AND user_id = $2`, c.boardID, c.bob.id)
	text = c.text()
	expectIn(t, text, "On the home board")
	expectNotIn(t, text, "On the work board")
	c.exec(`UPDATE boards SET owner_user_id = $2 WHERE id = $1`, other, c.owner.id)
	if msg := c.build(nil); msg != nil {
		t.Fatalf("a summary of boards the user left was built:\n%s", msg.Text)
	}
	if n := c.count(`SELECT count(*) FROM daily_summary_boards WHERE user_id = $1`, c.bob.id); n != 2 {
		t.Errorf("%d picked boards kept, want 2", n)
	}
	// With the access back, the choice is back.
	c.addBoardMember(c.bob, "viewer")
	expectIn(t, c.text(), "On the work board")
}

func TestSummarySkipsArchivedBoardsAndListsKeepingThePick(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	c.addCard(c.todo, "Card", at(c, -time.Hour))
	c.owner.expect(http.StatusOK, "PATCH", c.boardViewPath, obj{"archived": true})
	if msg := c.build(nil); msg != nil {
		t.Fatalf("a card of an archived board was listed:\n%s", msg.Text)
	}
	c.owner.expect(http.StatusOK, "PATCH", c.boardViewPath, obj{"archived": false})
	c.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+c.todo, obj{"archived": true})
	if msg := c.build(nil); msg != nil {
		t.Fatalf("a card of an archived list was listed:\n%s", msg.Text)
	}
}

func TestSummaryNeedsMembershipNotJustReadAccess(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	c.addCard(c.todo, "Card of a board bob can read", at(c, -time.Hour))
	c.exec(`DELETE FROM board_members WHERE board_id = $1 AND user_id = $2`, c.boardID, c.bob.id)
	c.owner.expect(http.StatusOK, "PATCH", c.boardViewPath, obj{"visibility": "instance"})
	c.set(`daily_summary_assigned_only = false`)
	c.bob.expect(http.StatusOK, "GET", c.boardViewPath, nil) // bob reads it
	if msg := c.build(nil); msg != nil {
		t.Fatalf("a board that is only readable made a summary:\n%s", msg.Text)
	}
}

func TestSummaryOfAnInstanceAdminHoldsNoOneElsesBoards(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	c.addCard(c.todo, "Private card", at(c, -time.Hour))
	c.exec(`UPDATE users SET daily_summary = true, daily_summary_time_zone = 'UTC', daily_summary_assigned_only = false,
	        notification_mail_confirmed_email = email WHERE id = $1`, c.admin.id)
	if msg := c.buildFor(c.admin, c.now, nil); msg != nil {
		t.Fatalf("an instance admin got the cards of a board they are not on:\n%s", msg.Text)
	}
}

func TestSummaryMatchesTheCardsOfTheCardsPage(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	c.set(`daily_summary_assigned_only = false`)
	overdue := at(c, -time.Hour)
	c.addCard(c.todo, "Visible on work", overdue)
	archivedCard := c.addCard(c.todo, "Archived card", overdue)
	c.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+archivedCard, obj{"archived": true})
	archivedList := createList(c.owner, c.boardID, "Closed")
	c.addCard(archivedList, "In an archived list", overdue)
	c.owner.expect(http.StatusOK, "PATCH", "/api/lists/"+archivedList, obj{"archived": true})

	closedBoard := createBoard(c.owner, obj{"title": "Closed board"})
	c.owner.expect(http.StatusCreated, "POST", "/api/boards/"+closedBoard+"/members", obj{"user_id": c.bob.id, "role": "viewer"})
	closedCard := createCard(c.owner, createList(c.owner, closedBoard, "To do"), "On an archived board")
	c.exec(`UPDATE cards SET due_at = $2 WHERE id = $1`, closedCard, overdue)
	c.owner.expect(http.StatusOK, "PATCH", "/api/boards/"+closedBoard, obj{"archived": true})

	readable := createBoard(c.owner, obj{"title": "For everybody", "visibility": "instance"})
	readableCard := createCard(c.owner, createList(c.owner, readable, "To do"), "On a readable board")
	c.exec(`UPDATE cards SET due_at = $2 WHERE id = $1`, readableCard, overdue)
	private := createBoard(c.owner, obj{"title": "Private"})
	privateCard := createCard(c.owner, createList(c.owner, private, "To do"), "On a private board")
	c.exec(`UPDATE cards SET due_at = $2 WHERE id = $1`, privateCard, overdue)
	c.settle(at(c, -30*24*time.Hour))

	page := workspaceTitles(c.bob, "")
	text := c.text()
	for _, title := range []string{"Visible on work", "Archived card", "In an archived list", "On an archived board", "On a readable board", "On a private board"} {
		if onPage, inMail := slices.Contains(page, title), strings.Contains(text, title); onPage != inMail {
			t.Errorf("%q: on the cards page %v, in the summary %v", title, onPage, inMail)
		}
	}
	if !strings.Contains(text, "Visible on work") || strings.Contains(text, "On a private board") {
		t.Errorf("the summary is not what the test set up:\n%s", text)
	}
}

func TestSummaryCapsASectionAtFiftyAndCountsTheRest(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	for i := range 55 {
		c.addCard(c.todo, fmt.Sprintf("Late %02d", i), at(c, -time.Duration(100-i)*time.Hour))
	}
	text := c.text()
	expectIn(t, text, "Overdue (50+)", "and more", "https://lanes.example.com/cards", "Late 00", "Late 49")
	expectNotIn(t, text, "Late 50")
	if got := strings.Count(text, "* WO-"); got != 50 {
		t.Errorf("%d card lines, want 50", got)
	}
	// Oldest due first.
	if strings.Index(text, "Late 49") < strings.Index(text, "Late 00") {
		t.Error("the overdue cards are not listed oldest first")
	}
}

func TestSummaryChangedComesFromTheActivityOfOthers(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	moved := c.addCard(c.todo, "Moved", time.Time{})
	member := createCard(c.owner, c.todo, "Assigned later")
	dueEdited := c.addCard(c.todo, "Due edited", time.Time{})
	commented := c.addCard(c.todo, "Commented", time.Time{})
	own := c.addCard(c.todo, "Changed by bob", time.Time{})
	reminded := c.addCard(c.todo, "Reminded", time.Time{})
	c.addCard(c.todo, "Quiet", time.Time{})
	c.settle(at(c, -30*24*time.Hour))

	c.owner.expect(http.StatusOK, "POST", "/api/cards/"+moved+"/move", obj{"list_id": c.done, "index": 0})
	c.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+member+"/members/"+c.bob.id, nil)
	c.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+dueEdited, obj{"due_at": dueIn(10 * 24 * time.Hour)})
	c.owner.expect(http.StatusCreated, "POST", "/api/cards/"+commented+"/comments", obj{"body": "hello"})
	c.bob.expect(http.StatusCreated, "POST", "/api/cards/"+own+"/comments", obj{"body": "my own note"})
	c.exec(`INSERT INTO activity (board_id, card_id, user_id, kind) VALUES ($1, $2, NULL, 'card_due_soon')`, c.boardID, reminded)
	c.settle(at(c, -time.Hour))

	text := c.text()
	expectIn(t, text, "Assigned cards that changed (4)", "Moved", "Assigned later", "Due edited", "Commented")
	expectNotIn(t, text, "Changed by bob", "Reminded", "Quiet")
}

// The summary reads the activity log because cards.updated_at misses the changes a person wants to
// hear about (see "Content" in docs/design.md); this pins the reason.
func TestMovingACardAndChangingItsMembersLeavesUpdatedAtAlone(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	card := c.addCard(c.todo, "Card", time.Time{})
	updatedAt := func() time.Time {
		var stamp time.Time
		if err := c.pool.QueryRow(context.Background(), `SELECT updated_at FROM cards WHERE id = $1`, card).Scan(&stamp); err != nil {
			t.Fatal(err)
		}
		return stamp
	}
	before := updatedAt()
	c.owner.expect(http.StatusOK, "POST", "/api/cards/"+card+"/move", obj{"list_id": c.done, "index": 0})
	c.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/members/"+c.owner.id, nil)
	c.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/cards/"+card+"/members/"+c.owner.id, nil)
	if after := updatedAt(); !after.Equal(before) {
		t.Errorf("updated_at moved from %v to %v", before, after)
	}
}

func TestSummaryChangedStartsAtTheLastSummary(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	card := c.addCard(c.todo, "Card", time.Time{})
	c.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "a change"})
	changeAt := func(at time.Time) {
		c.exec(`UPDATE activity SET created_at = $1 WHERE card_id = $2 AND kind = 'comment_added'`, at, card)
	}
	build := func(prev *time.Time) bool {
		msg := c.build(prev)
		return msg != nil && strings.Contains(msg.Text, "Assigned cards that changed")
	}
	ago := func(d time.Duration) *time.Time { t := at(c, -d); return &t }

	changeAt(at(c, -20*time.Hour))
	if !build(nil) {
		t.Error("the first daily summary looks back less than a day")
	}
	changeAt(at(c, -25*time.Hour))
	if build(nil) {
		t.Error("the first daily summary looks back more than a day")
	}
	if !build(ago(26 * time.Hour)) {
		t.Error("a change after the last summary is missing")
	}
	if build(ago(24 * time.Hour)) {
		t.Error("a change before the last summary is listed")
	}
	// The Monday after a Friday: the summary reaches back to the last one.
	changeAt(at(c, -60*time.Hour))
	if !build(ago(72 * time.Hour)) {
		t.Error("a change of the weekend is missing on Monday")
	}
	// But never further than 7 days.
	changeAt(at(c, -8*24*time.Hour))
	if build(ago(10 * 24 * time.Hour)) {
		t.Error("a change older than 7 days is listed")
	}
	// A weekly summary looks back a week the first time.
	c.set(`daily_summary_frequency = 'weekly'`)
	changeAt(at(c, -6*24*time.Hour))
	if !build(nil) {
		t.Error("the first weekly summary looks back less than a week")
	}
}

func TestSummaryChangedDoesNotRepeatCardsOfEarlierSections(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	card := c.addCard(c.todo, "Late and changed", at(c, -time.Hour))
	c.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "hello"})
	c.settle(at(c, -time.Hour))
	text := c.text()
	expectIn(t, text, "Overdue (1)")
	expectNotIn(t, text, "that changed")
}

func TestSummaryChangedRespectsTheActivitySettingOfTheBoard(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	card := c.addCard(c.todo, "Card", time.Time{})
	c.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"due_at": dueIn(10 * 24 * time.Hour)})
	c.settle(at(c, -time.Hour))
	expectIn(t, c.text(), "that changed")
	c.exec(`UPDATE boards SET activity_editors = false WHERE id = $1`, c.boardID)
	if msg := c.build(nil); msg != nil {
		t.Fatalf("a change the board hides from editors made the card appear:\n%s", msg.Text)
	}
}

func TestSummaryNotifications(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	card := c.addCard(c.todo, "Watched card", time.Time{})
	c.bob.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/watch", nil)
	for i := range 12 {
		c.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": fmt.Sprintf("note %d", i)})
	}
	c.settle(at(c, -time.Hour))

	// Chat messages are left out, a mention in the chat is not.
	c.bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"browser_chat_messages": true})
	c.exec(`UPDATE notifications SET read_at = now() WHERE user_id = $1 AND id IN (SELECT n.id FROM notifications n JOIN activity a ON a.id = n.activity_id WHERE a.kind <> 'comment_added')`, c.bob.id)
	channel := c.owner.channelNamed("Work")
	c.owner.say(channel, "just a message")
	text := c.text()
	expectIn(t, text, "12 unread notifications", "See all notifications", "/settings/notifications")
	if got := strings.Count(text, "commented on"); got != 10 {
		t.Errorf("%d notification lines, want the 10 newest", got)
	}
	expectNotIn(t, text, "wrote in the chat")
	c.owner.say(channel, "ping @user:"+c.bob.id+" please")
	expectIn(t, c.text(), "13 unread notifications", "mentioned you in the chat of Work")

	// Nothing was read or handed to the mail copies.
	if n := c.count(`SELECT count(*) FROM notifications WHERE user_id = $1 AND read_at IS NULL`, c.bob.id); n != 14 {
		t.Errorf("%d unread notifications left, want 14 (the chat message too)", n)
	}
	if n := c.count(`SELECT count(*) FROM notifications WHERE user_id = $1 AND mailed_at IS NOT NULL`, c.bob.id); n != 0 {
		t.Errorf("%d notifications were handed to the mail copies", n)
	}
}

func TestSummaryCountsOnlyNotificationsTheUserCanRead(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	card := c.addCard(c.todo, "Watched card", time.Time{})
	c.bob.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/watch", nil)
	c.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "hello"})
	c.settle(at(c, -time.Hour))
	expectIn(t, c.text(), "1 unread notification")

	// Without the board, the notification neither counts nor shows.
	c.exec(`DELETE FROM board_members WHERE board_id = $1 AND user_id = $2`, c.boardID, c.bob.id)
	if msg := c.build(nil); msg != nil {
		t.Fatalf("a notification of a board the user left made a summary:\n%s", msg.Text)
	}
}

func TestSummaryNotificationsFollowThePickedBoards(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	card := c.addCard(c.todo, "Watched card", time.Time{})
	c.bob.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/watch", nil)
	c.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "hello"})
	c.settle(at(c, -time.Hour))
	other := createBoard(c.bob, obj{"title": "Home"})
	c.bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"daily_summary_all_boards": false, "daily_summary_boards": []string{other}})
	if msg := c.build(nil); msg != nil {
		t.Fatalf("notifications of a board that is not picked made a summary:\n%s", msg.Text)
	}
	c.bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"daily_summary_boards": []string{other, c.boardID}})
	expectIn(t, c.text(), "1 unread notification")
}

func TestSummaryAccessIsCheckedAtSendTime(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	c.addCard(c.todo, "Card", at(c, -time.Hour))
	expectIn(t, c.text(), "Overdue (1)")
	c.owner.expectStatus(http.StatusNoContent, "DELETE", c.boardViewPath+"/members/"+c.bob.id, nil)
	if msg := c.build(nil); msg != nil {
		t.Fatalf("a user who was removed from the board still got its cards:\n%s", msg.Text)
	}

	// A board that the user reads through a team goes with the team membership.
	team := id(c.owner.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"}))
	c.owner.expect(http.StatusCreated, "POST", "/api/teams/"+team+"/members", obj{"user_id": c.bob.id, "role": "member"})
	teamBoard := createBoard(c.owner, obj{"title": "Sprint", "owner_team_id": team})
	teamCard := createCard(c.owner, createList(c.owner, teamBoard, "To do"), "Team card")
	c.settle(at(c, -30*24*time.Hour))
	c.exec(`UPDATE cards SET due_at = $2 WHERE id = $1`, teamCard, at(c, -time.Hour))
	c.exec(`INSERT INTO card_members (card_id, user_id) VALUES ($1, $2)`, teamCard, c.bob.id)
	expectIn(t, c.text(), "Team card")
	c.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/teams/"+team+"/members/"+c.bob.id, nil)
	if msg := c.build(nil); msg != nil {
		t.Fatalf("a removed team member still got the team's cards:\n%s", msg.Text)
	}
}

func TestSummaryIsNotBuiltForAUserWhoStoppedWantingIt(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	c.addCard(c.todo, "Card", at(c, -time.Hour))
	for _, change := range []string{
		`daily_summary = false`,
		`deactivated = true`,
		`notification_mail_confirmed_email = 'other@example.com'`,
		`daily_summary_time_zone = 'Mars/Olympus'`,
	} {
		c.set(change)
		if msg := c.build(nil); msg != nil {
			t.Errorf("%s: a summary was built", change)
		}
		c.set(`daily_summary = true, deactivated = false, notification_mail_confirmed_email = email, daily_summary_time_zone = 'UTC'`)
	}
	expectIn(t, c.text(), "Card")
}

func TestSummaryLeavesOutWhatItDoesNotNeedAndAnyPrivateText(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	card := c.addCard(c.todo, "A plain title", at(c, -time.Hour))
	c.bob.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/watch", nil)
	const canary = "CANARY-7f3a"
	c.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"description": "description " + canary})
	c.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "comment " + canary})
	checklist := id(c.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/checklists", obj{"title": "list " + canary}))
	item := id(c.owner.expect(http.StatusCreated, "POST", "/api/checklists/"+checklist+"/items", obj{"text": "item " + canary}))
	c.owner.expect(http.StatusOK, "PATCH", "/api/checklist-items/"+item, obj{"done": true})
	c.owner.uploadOK("/api/cards/"+card+"/attachments", "file-"+canary+".png", []byte("not really a picture"))
	label := id(c.owner.expect(http.StatusCreated, "POST", "/api/boards/"+c.boardID+"/labels", obj{"name": "label " + canary, "color": "green"}))
	c.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/labels/"+label, nil)
	c.bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"browser_chat_messages": true})
	c.owner.say(c.owner.channelNamed("Work"), "chat "+canary+" @user:"+c.bob.id)
	c.settle(at(c, -time.Hour))

	msg := c.build(nil)
	if msg == nil {
		t.Fatal("no summary")
	}
	for _, what := range []string{msg.Text, msg.HTML, msg.Subject} {
		expectNotIn(t, what, canary)
	}
	expectIn(t, msg.Text, "completed an item on", "attached a file to", "mentioned you in the chat of Work", "A plain title")
}

func TestSummaryEscapesAndCutsWhatPeopleWrite(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	c.addCard(c.todo, `<script>alert("x")</script> & 'quotes'`, at(c, -time.Hour))
	c.addCard(c.todo, "Two\nlines\r\nand\ta tab", at(c, -time.Hour))
	c.addCard(c.todo, strings.Repeat("long ", 100), at(c, -time.Hour))
	msg := c.build(nil)
	expectNotIn(t, msg.HTML, "<script>")
	expectIn(t, msg.HTML, "&lt;script&gt;")
	expectIn(t, msg.Text, "Two lines and a tab", "…")
	for _, line := range strings.Split(msg.Text, "\n") {
		if len([]rune(line)) > 400 {
			t.Errorf("a line of %d characters: %.80s…", len([]rune(line)), line)
		}
	}
	expectNotIn(t, msg.Subject, "script", "long")
}

func TestSummaryLinksAndHeaders(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	card := c.addCard(c.todo, "Card", at(c, -time.Hour))
	msg := c.build(nil)
	expectIn(t, msg.Text, "https://lanes.example.com/b/"+c.boardID+"/c/"+card, "https://lanes.example.com/b/"+c.boardID+"\n",
		"https://lanes.example.com/settings/preferences", "https://lanes.example.com/unsubscribe?token=", "&scope=summary")
	for _, url := range regexp.MustCompile(`https?://\S+`).FindAllString(msg.Text, -1) {
		if !strings.HasPrefix(url, "https://lanes.example.com") {
			t.Errorf("a link that is not the instance's: %s", url)
		}
	}
	if strings.Contains(msg.HTML, "<img src=\"http") {
		t.Error("the mail loads a remote image")
	}
	unsubscribe := msg.Headers["List-Unsubscribe"]
	if !strings.HasPrefix(unsubscribe, "<https://lanes.example.com/api/notification-mail/unsubscribe-summary?token=") ||
		msg.Headers["List-Unsubscribe-Post"] != "List-Unsubscribe=One-Click" ||
		msg.Headers["Auto-Submitted"] != "auto-generated" || msg.Headers["Precedence"] != "bulk" {
		t.Errorf("headers: %v", msg.Headers)
	}
}

func TestSummaryWithEverySectionAtItsCapStaysSmall(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	long := strings.Repeat("x", 200) // cut at 120 in the mail
	var changed []string
	for section, due := range map[string]time.Time{"late": at(c, -time.Hour), "today": at(c, time.Hour), "soon": at(c, 36*time.Hour), "changed": {}} {
		for i := range 51 {
			card := c.addCard(c.todo, fmt.Sprintf("%s %02d %s", section, i, long), due)
			if section == "changed" {
				changed = append(changed, card)
			}
		}
	}
	for _, card := range changed {
		c.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "hi"})
	}
	c.settle(at(c, -time.Hour))
	msg := c.build(nil)
	expectIn(t, msg.Text, "Overdue (50+)", "Due today (50+)", "Due in the next 7 days (50+)", "Assigned cards that changed (50+)", "and more")
	// Gmail clips what is longer than 102 KB of HTML.
	if len(msg.HTML) > 100*1024 || len(msg.HTML)+len(msg.Text) > 160*1024 {
		t.Errorf("the mail is %d bytes of HTML and %d of text", len(msg.HTML), len(msg.Text))
	}
}

// buildWith is the summary of bob with a change made between the build and the check before sending.
func (c *summaryContent) buildWith(between func()) *mail.Message {
	c.t.Helper()
	msg, err := api.BuildSummaryMailWith(context.Background(), c.pool, c.bob.id, c.now, nil, api.SummaryBuildOptions{AfterBuild: between})
	if err != nil {
		c.t.Fatal(err)
	}
	return msg
}

func TestSummaryIsCheckedAgainRightBeforeItIsSent(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]string{
		"the account is deactivated": `deactivated = true`,
		"the summary is turned off":  `daily_summary = false`,
		"the address is changed":     `email = 'new-address@example.com'`,
		"the address is unconfirmed": `notification_mail_confirmed_email = NULL`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := newSummaryContent(t)
			c.addCard(c.todo, "Late card", at(c, -time.Hour))
			if msg := c.buildWith(func() { c.set(change) }); msg != nil {
				t.Fatalf("a summary was handed over after %s:\n%s", name, msg.Text)
			}
		})
	}
}

func TestSummaryDropsWhatTheUserLostAccessToBeforeItIsSent(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	c.addCard(c.todo, "On the work board", at(c, -time.Hour))
	home := createBoard(c.bob, obj{"title": "Home"})
	homeCard := createCard(c.bob, createList(c.bob, home, "To do"), "On the home board")
	c.settle(at(c, -30*24*time.Hour))
	c.exec(`UPDATE cards SET due_at = $2 WHERE id = $1`, homeCard, at(c, -time.Hour))
	c.exec(`INSERT INTO card_members (card_id, user_id) VALUES ($1, $2)`, homeCard, c.bob.id)
	watched := c.addCard(c.todo, "Watched card", time.Time{})
	c.bob.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+watched+"/watch", nil)
	c.owner.expect(http.StatusCreated, "POST", "/api/cards/"+watched+"/comments", obj{"body": "hello"})
	c.settle(at(c, -time.Hour))

	msg := c.buildWith(func() {
		c.exec(`DELETE FROM board_members WHERE board_id = $1 AND user_id = $2`, c.boardID, c.bob.id)
	})
	if msg == nil {
		t.Fatal("the summary was dropped although a board is left")
	}
	expectIn(t, msg.Text, "Overdue (1)", "On the home board")
	expectNotIn(t, msg.Text, "On the work board", "Watched card", "unread notification", "that changed")

	// With nothing left, nothing is sent.
	if msg := c.buildWith(func() { c.exec(`UPDATE boards SET owner_user_id = $2 WHERE id = $1`, home, c.owner.id) }); msg != nil {
		t.Fatalf("a summary of nothing was handed over:\n%s", msg.Text)
	}
}

func TestSummaryChangedNeedsTheBoardsActivitySettingForEveryChangeButComments(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	c.exec(`UPDATE boards SET activity_editors = false WHERE id = $1`, c.boardID)
	third := c.register("cleo")
	c.addBoardMember(third, "editor")
	card := c.addCard(c.todo, "Card", time.Time{})

	// A third person added to the card, and an automation run: recorded changes the board hides.
	c.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/members/"+third.id, nil)
	c.exec(`INSERT INTO activity (board_id, card_id, user_id, kind) VALUES ($1, $2, NULL, 'automation_ran')`, c.boardID, card)
	c.settle(at(c, -time.Hour))
	if msg := c.build(nil); msg != nil {
		t.Fatalf("a change the board hides from editors made the card appear:\n%s", msg.Text)
	}

	// An event addressed to the user, who is added to a card, still counts.
	other := createCard(c.owner, c.todo, "Assigned to bob now")
	c.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+other+"/members/"+c.bob.id, nil)
	c.settle(at(c, -time.Hour))
	text := c.text()
	expectIn(t, text, "Assigned to bob now")
	expectNotIn(t, text, "Card (")

	// So does a comment.
	c.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": "hello"})
	c.settle(at(c, -time.Hour))
	expectIn(t, c.text(), "Assigned cards that changed (2)")
}

func TestSummaryThatTakesTooLongIsSkipped(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	c.addCard(c.todo, "Late card", at(c, -time.Hour))

	// A statement that waits for a lock is cut by the statement timeout.
	lock, err := c.pool.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lock.Exec(context.Background(), `LOCK TABLE cards IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	_, err = api.BuildSummaryMailWith(context.Background(), c.pool, c.bob.id, c.now, nil, api.SummaryBuildOptions{StatementTimeout: 200 * time.Millisecond})
	if !errors.Is(err, api.ErrSummaryTooSlow) {
		t.Errorf("a statement that waited for a lock: %v", err)
	}
	if err := lock.Rollback(context.Background()); err != nil {
		t.Fatal(err)
	}

	// And the whole build has a deadline.
	_, err = api.BuildSummaryMailWith(context.Background(), c.pool, c.bob.id, c.now, nil, api.SummaryBuildOptions{Timeout: time.Nanosecond})
	if !errors.Is(err, api.ErrSummaryTooSlow) {
		t.Errorf("a build past its deadline: %v", err)
	}
	if msg := c.build(nil); msg == nil {
		t.Error("a build within its limits gave nothing")
	}
}

func TestSummaryDropsAChangedCardWhoseChangeTheBoardHidesBeforeItIsSent(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	card := c.addCard(c.todo, "Card", time.Time{})
	c.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"due_at": dueIn(10 * 24 * time.Hour)})
	c.settle(at(c, -time.Hour))
	expectIn(t, c.text(), "that changed")

	msg := c.buildWith(func() { c.exec(`UPDATE boards SET activity_editors = false WHERE id = $1`, c.boardID) })
	if msg != nil {
		t.Fatalf("a card whose only change the board hid meanwhile was mailed:\n%s", msg.Text)
	}
}

func TestSummaryCountsTheUnreadNotificationsAgainBeforeItIsSent(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	card := c.addCard(c.todo, "Watched card", time.Time{})
	c.bob.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/watch", nil)
	for i := range 12 {
		c.owner.expect(http.StatusCreated, "POST", "/api/cards/"+card+"/comments", obj{"body": fmt.Sprintf("note %d", i)})
	}
	c.settle(at(c, -time.Hour))
	expectIn(t, c.text(), "12 unread notifications")

	// The ten that are listed are dropped, and the two beyond them are not left to make a mail.
	if msg := c.buildWith(func() { c.exec(`DELETE FROM board_members WHERE board_id = $1 AND user_id = $2`, c.boardID, c.bob.id) }); msg != nil {
		t.Fatalf("a mail of notifications the user can no longer read was handed over:\n%s", msg.Text)
	}
}

func TestSummaryIsBuiltAgainWhenTheChoicesChangeWhileItIsBuilt(t *testing.T) {
	t.Parallel()
	c := newSummaryContent(t)
	c.addCard(c.todo, "On the work board", at(c, -time.Hour))
	home := createBoard(c.bob, obj{"title": "Home"})
	homeCard := createCard(c.bob, createList(c.bob, home, "To do"), "On the home board")
	c.settle(at(c, -30*24*time.Hour))
	c.exec(`UPDATE cards SET due_at = $2 WHERE id = $1`, homeCard, at(c, -time.Hour))
	c.exec(`INSERT INTO card_members (card_id, user_id) VALUES ($1, $2)`, homeCard, c.bob.id)

	for name, change := range map[string]func(){
		"all boards to a selection": func() {
			c.bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"daily_summary_all_boards": false, "daily_summary_boards": []string{home}})
		},
		"all cards": func() {
			c.bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"daily_summary_assigned_only": false})
		},
		"a section": func() { c.bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"daily_summary_overdue": false}) },
	} {
		_, err := api.BuildSummaryMailWith(context.Background(), c.pool, c.bob.id, c.now, nil, api.SummaryBuildOptions{AfterBuild: change})
		if !errors.Is(err, api.ErrSummaryChoicesChanged) {
			t.Errorf("%s: %v", name, err)
		}
		// Back to where it was, for the next change.
		c.exec(`UPDATE users SET daily_summary_all_boards = true, daily_summary_assigned_only = true, daily_summary_overdue = true WHERE id = $1`, c.bob.id)
		c.exec(`DELETE FROM daily_summary_boards WHERE user_id = $1`, c.bob.id)
	}
	// Another selection of boards, while only the selected boards count.
	c.bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"daily_summary_all_boards": false, "daily_summary_boards": []string{home}})
	_, err := api.BuildSummaryMailWith(context.Background(), c.pool, c.bob.id, c.now, nil, api.SummaryBuildOptions{AfterBuild: func() {
		c.bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"daily_summary_boards": []string{c.boardID}})
	}})
	if !errors.Is(err, api.ErrSummaryChoicesChanged) {
		t.Errorf("another selection: %v", err)
	}
	c.bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"daily_summary_all_boards": true})
	// A new name is only a greeting.
	if _, err := api.BuildSummaryMailWith(context.Background(), c.pool, c.bob.id, c.now, nil, api.SummaryBuildOptions{AfterBuild: func() { c.exec(`UPDATE users SET name = 'Robert' WHERE id = $1`, c.bob.id) }}); err != nil {
		t.Errorf("a changed name made the build stale: %v", err)
	}
}
