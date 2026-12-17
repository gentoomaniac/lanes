package api

import (
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/config"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
	"github.com/gentoomaniac/lanes/pkg/webpush"
)

// staleResultFixture is a subscription of a user and the target a sender loaded for an attempt.
type staleResultFixture struct {
	t      *testing.T
	d      *pushDeliverer
	userID string
	send   *pushSend
	target pushTarget
}

func newStaleResultFixture(t *testing.T, name string) staleResultFixture {
	t.Helper()
	pool := dbtest.New(t)
	userID, secret, _ := newUserWithTwoSessions(t, pool, name)
	tx, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	id, err := savePushSubscription(t.Context(), tx, userID, secret, newPushDevice(t, "https://fcm.googleapis.com/"+name))
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	d := &pushDeliverer{
		s: &Server{db: pool, metrics: newMetrics(config.Config{})}, buckets: map[string]*pushBucket{},
		now: time.Now, after: func(time.Duration, func()) {},
	}
	f := staleResultFixture{t: t, d: d, userID: userID, send: &pushSend{userID: userID, subscriptionID: id}}
	f.target = f.loadTarget()
	return f
}

// loadTarget is what a sender sees now.
func (f staleResultFixture) loadTarget() pushTarget {
	f.t.Helper()
	target, _, err := f.d.loadTarget(f.t.Context(), f.send)
	if err != nil || target == nil {
		f.t.Fatalf("loadTarget: %v, %v", target, err)
	}
	return *target
}

func (f staleResultFixture) row() (failures int, hasSucceeded, exists bool) {
	f.t.Helper()
	rows, err := f.d.s.db.Query(f.t.Context(), `SELECT failures, last_success_at IS NOT NULL FROM push_subscriptions WHERE id = $1`, f.send.subscriptionID)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	if rows.Next() {
		exists = true
		if err := rows.Scan(&failures, &hasSucceeded); err != nil {
			f.t.Fatal(err)
		}
	}
	return failures, hasSucceeded, exists
}

func (f staleResultFixture) answerAsAttempted() {
	f.t.Helper()
	ctx := f.t.Context()
	f.d.markFailed(ctx, f.send, f.target, webpush.Result{Outcome: webpush.Rejected, Status: 400})
	f.d.markDelivered(ctx, f.send, f.target)
	f.d.deleteSubscription(ctx, f.target)
}

// TestAnAnswerAboutARetiredEndpointDoesNotTouchTheRenewedDevice: a send that was under way while the
// device was renewed gets its answer for the old endpoint; the row now has the new one.
func TestAnAnswerAboutARetiredEndpointDoesNotTouchTheRenewedDevice(t *testing.T) {
	t.Parallel()
	f := newStaleResultFixture(t, "stale-endpoint")
	tx, err := f.d.s.db.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := renewPushSubscription(t.Context(), tx, f.userID, renewalOf("https://fcm.googleapis.com/stale-endpoint", "https://fcm.googleapis.com/stale-endpoint-new", t)); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}

	f.answerAsAttempted()

	failures, hasSucceeded, exists := f.row()
	if !exists || failures != 0 || hasSucceeded {
		t.Errorf("exists %v, failures %d, succeeded %v: answers about the old endpoint changed the renewed row", exists, failures, hasSucceeded)
	}
}

// TestAnAnswerAboutAnEarlierOwnerDoesNotTouchTheNewOwnersRow: a move keeps the row id and the
// endpoint, so only the generation tells that the answer is about another account's browser.
func TestAnAnswerAboutAnEarlierOwnerDoesNotTouchTheNewOwnersRow(t *testing.T) {
	t.Parallel()
	f := newStaleResultFixture(t, "stale-owner")
	ctx := t.Context()
	if _, err := f.d.s.db.Exec(ctx, `UPDATE push_subscriptions SET failures = 9 WHERE id = $1`, f.send.subscriptionID); err != nil {
		t.Fatal(err)
	}
	f.target = f.loadTarget() // the attempt of the first owner
	newOwnerID, newSecret, _ := newUserWithTwoSessions(t, f.d.s.db, "stale-owner-new")
	tx, err := f.d.s.db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	device := newPushDevice(t, "https://fcm.googleapis.com/stale-owner")
	device.canMove = true
	movedID, err := savePushSubscription(ctx, tx, newOwnerID, newSecret, device)
	if err != nil || movedID != f.send.subscriptionID {
		t.Fatalf("the move: %q, %v", movedID, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	// The result of the first owner's attempt comes in: a failure that would be the tenth.
	f.d.markFailed(ctx, f.send, f.target, webpush.Result{Outcome: webpush.Rejected, Status: 400})
	f.d.markDelivered(ctx, f.send, f.target)
	f.d.deleteSubscription(ctx, f.target)

	var owner string
	var failures int
	var hasSucceeded bool
	if err := f.d.s.db.QueryRow(ctx, `SELECT user_id, failures, last_success_at IS NOT NULL FROM push_subscriptions WHERE id = $1`, movedID).Scan(&owner, &failures, &hasSucceeded); err != nil {
		t.Fatalf("the new owner's row is gone: %v", err)
	}
	if owner != newOwnerID || failures != 0 || hasSucceeded {
		t.Errorf("owner %s, failures %d, succeeded %v: the answer about the earlier owner changed the row", owner, failures, hasSucceeded)
	}
}

func TestTheTenthFailureDeletesTheRowAsAttempted(t *testing.T) {
	t.Parallel()
	f := newStaleResultFixture(t, "tenth")
	if _, err := f.d.s.db.Exec(t.Context(), `UPDATE push_subscriptions SET failures = $2 WHERE id = $1`, f.send.subscriptionID, pushMaxFailures-1); err != nil {
		t.Fatal(err)
	}

	f.d.markFailed(t.Context(), f.send, f.target, webpush.Result{Outcome: webpush.Rejected, Status: 400})

	if _, _, exists := f.row(); exists {
		t.Error("the subscription survived its tenth failure in a row")
	}
}

func TestAnAnswerAboutARetiredEndpointKeepsTheRateLimitOfTheRenewedDevice(t *testing.T) {
	t.Parallel()
	f := newStaleResultFixture(t, "stale-bucket")
	f.d.buckets[f.target.id] = &pushBucket{}
	stale := f.target
	stale.endpoint = "https://fcm.googleapis.com/old"

	f.d.deleteSubscription(t.Context(), stale)
	if f.d.buckets[f.target.id] == nil {
		t.Fatal("an answer about the old endpoint evicted the bucket of the renewed device")
	}
	f.d.deleteSubscription(t.Context(), f.target)
	if f.d.buckets[f.target.id] != nil {
		t.Error("the bucket of a deleted subscription was kept")
	}
}
