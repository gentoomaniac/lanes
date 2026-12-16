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
	before := len(e.notificationKinds(bob.id))

	e.runJobs()
	e.runJobs()
	kinds := e.notificationKinds(bob.id)
	if got := kinds[before:]; !slices.Equal(got, []string{"card_due_soon"}) {
		t.Fatalf("new notifications after two runs: %v", got)
	}
	entry := notificationsOf(bob, "?unread=1")[0]
	if entry["kind"] != "card_due_soon" || entry["reason"] != "due" || entry["actor"] != nil || entry["card"].(obj)["title"] != "soon" {
		t.Fatalf("due-soon entry: %v", entry)
	}
	// Only the card's members hear about it, not the owner who is merely watching.
	if got := e.notificationKinds(f.owner.id); slices.Contains(got, "card_due_soon") {
		t.Fatalf("owner is no member of the card: %v", got)
	}

	// A new due date is a new reminder, a repeated run for the same date is not.
	before = len(kinds)
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+soon, obj{"due_at": dueIn(5 * time.Hour)})
	e.runJobs()
	e.runJobs()
	if got := e.notificationKinds(bob.id)[before:]; !slices.Equal(got, []string{"card_due_changed", "card_due_soon"}) {
		t.Fatalf("after changing the due date: %v", got)
	}
}

func countKind(kinds []string, kind string) int {
	count := 0
	for _, k := range kinds {
		if k == kind {
			count++
		}
	}
	return count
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
	if countKind(e.notificationKinds(bob.id), "card_due_soon") != 0 {
		t.Fatal("a user without access was reminded")
	}
}

func TestNotificationJobsRunOnOneProcessAtATime(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	card := f.addCard(f.todo, "soon")
	f.owner.expectStatus(http.StatusNoContent, "PUT", "/api/cards/"+card+"/members/"+f.owner.id, nil)
	f.owner.expect(http.StatusOK, "PATCH", "/api/cards/"+card, obj{"due_at": dueIn(time.Hour)})
	// An old notification that the cleanup would delete.
	if _, err := e.pool.Exec(t.Context(),
		`INSERT INTO notifications (user_id, activity_id, created_at)
		 SELECT $1, min(id), now() - interval '91 days' FROM activity`, f.owner.id); err != nil {
		t.Fatal(err)
	}
	other, err := e.pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer other.Release()
	if _, err := other.Exec(t.Context(), `SELECT pg_advisory_lock($1)`, api.NotificationJobsLockID); err != nil {
		t.Fatal(err)
	}

	e.runJobs()
	if got := e.notificationKinds(f.owner.id); slices.Contains(got, "card_due_soon") || len(got) != 1 {
		t.Fatalf("a second process must not run the jobs: %v", got)
	}

	if _, err := other.Exec(t.Context(), `SELECT pg_advisory_unlock($1)`, api.NotificationJobsLockID); err != nil {
		t.Fatal(err)
	}
	e.runJobs()
	if got := e.notificationKinds(f.owner.id); !slices.Equal(got, []string{"card_due_soon"}) {
		t.Fatalf("after the lock is free: %v", got)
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
	if got := len(e.notificationKinds(bob.id)); got != 3 {
		t.Fatalf("setup: %d notifications", got)
	}
	e.runJobs()
	if got := len(e.notificationKinds(bob.id)); got != 2 {
		t.Fatalf("after cleanup: %d notifications, want 2", got)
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
	if got := countKind(e.notificationKinds(bob.id), "card_due_soon"); got != 2 {
		t.Fatalf("%d due-soon notifications for two due dates", got)
	}
}
