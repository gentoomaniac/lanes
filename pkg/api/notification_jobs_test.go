package api_test

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/api"
)

func (e *env) runJobs() {
	e.t.Helper()
	if err := api.RunNotificationJobs(e.t.Context(), e.pool); err != nil {
		e.t.Fatal(err)
	}
}

func dueIn(d time.Duration) string { return time.Now().Add(d).UTC().Format(time.RFC3339) }

func TestDueSoonNotifiesCardMembersOncePerDueDate(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	bob := e.register("bob")
	f.addBoardMember(bob, "editor")
	soon := f.addCard(f.todo, "soon")
	later := f.addCard(f.todo, "later")
	complete := f.addCard(f.todo, "complete")
	past := f.addCard(f.todo, "past")
	for _, c := range []string{soon, later, complete, past} {
		f.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+c+"/members/"+bob.id, nil)
	}
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+soon, obj{"due_at": dueIn(2 * time.Hour)})
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+later, obj{"due_at": dueIn(48 * time.Hour)})
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+complete, obj{"due_at": dueIn(2 * time.Hour), "due_complete": true})
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+past, obj{"due_at": dueIn(-2 * time.Hour)})
	before := len(e.notificationKindsInDB(bob.id))

	e.runJobs()
	e.runJobs()
	kinds := e.notificationKindsInDB(bob.id)
	if got := kinds[before:]; !slices.Equal(got, []string{"card_due_soon"}) {
		t.Fatalf("new notifications after two runs: %v", got)
	}
	entry := notificationsOf(bob, "?unread=1")[0]
	if entry["kind"] != "card_due_soon" || entry["reason"] != "due" || entry["actor"] != nil || objOf(t, entry, "card")["title"] != "soon" {
		t.Fatalf("due-soon entry: %v", entry)
	}
	// Only the card's members hear about it, not the owner who is merely watching.
	if got := e.notificationKindsInDB(f.owner.id); slices.Contains(got, "card_due_soon") {
		t.Fatalf("owner is no member of the card: %v", got)
	}

	// A new due date is a new reminder, a repeated run for the same date is not.
	before = len(kinds)
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+soon, obj{"due_at": dueIn(5 * time.Hour)})
	e.runJobs()
	e.runJobs()
	if got := e.notificationKindsInDB(bob.id)[before:]; !slices.Equal(got, []string{"card_due_changed", "card_due_soon"}) {
		t.Fatalf("after changing the due date: %v", got)
	}
}

func TestDueSoonSkipsMembersWhoCannotReadTheBoard(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	bob := e.register("bob")
	f.addBoardMember(bob, "editor")
	card := f.addCard(f.todo, "soon")
	f.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/members/"+bob.id, nil)
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"due_at": dueIn(time.Hour)})
	f.owner.expectStatus(http.StatusNoContent, "DELETE", "/api/boards/"+f.boardID+"/members/"+bob.id, nil)

	e.runJobs()
	if countKind(e.notificationKindsInDB(bob.id), "card_due_soon") != 0 {
		t.Fatal("a user without access was reminded")
	}
}

func TestCleanupDeletesNotificationsOlderThanNinetyDays(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	bob := e.register("bob")
	f.addBoardMember(bob, "editor") // one fresh notification for bob
	if _, err := e.pool.Exec(t.Context(),
		`INSERT INTO notifications (user_id, activity_id, created_at)
		 SELECT $1, id, now() - interval '89 days' FROM activity ORDER BY id LIMIT 1`, bob.id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(t.Context(),
		`INSERT INTO notifications (user_id, activity_id, created_at)
		 SELECT $1, id, now() - interval '91 days' FROM activity ORDER BY id OFFSET 1 LIMIT 1`, bob.id); err != nil {
		t.Fatal(err)
	}
	if got := len(e.notificationKindsInDB(bob.id)); got != 3 {
		t.Fatalf("setup: %d notifications", got)
	}
	e.runJobs()
	if got := len(e.notificationKindsInDB(bob.id)); got != 2 {
		t.Fatalf("after cleanup: %d notifications, want 2", got)
	}
}

func TestCleanupDeletesDeliveryLogRowsOlderThanNinetyDays(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	bob := e.register("bob")
	if _, err := e.pool.Exec(t.Context(),
		`INSERT INTO notification_deliveries (user_id, channel, outcome, created_at)
		 VALUES ($1, 'push', 'sent', now() - interval '89 days'), ($1, 'push', 'sent', now() - interval '91 days')`, bob.id); err != nil {
		t.Fatal(err)
	}

	e.runJobs()

	var left int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM notification_deliveries`).Scan(&left); err != nil || left != 1 {
		t.Fatalf("%d delivery rows left (%v), want 1", left, err)
	}
}

func TestDueSoonRemindsOncePerDueDateEvenWhenItComesBack(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	card := f.addCard(f.todo, "flipping")
	bob := e.register("bob")
	f.addBoardMember(bob, "editor")
	f.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/members/"+bob.id, nil)
	first, second := dueIn(2*time.Hour), dueIn(5*time.Hour)

	for _, due := range []string{first, second, first, second} {
		f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"due_at": due})
		e.runJobs()
	}
	if got := countKind(e.notificationKindsInDB(bob.id), "card_due_soon"); got != 2 {
		t.Fatalf("%d due-soon notifications for two due dates", got)
	}
}
