package api

import (
	"context"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/config"
	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

func TestRecordDeliveryWritesTheRowAndCountsIt(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool, metrics: newMetrics(config.Config{})}
	var userID string
	if err := pool.QueryRow(t.Context(),
		`INSERT INTO users (email, name, password_hash) VALUES ('ada@example.com', 'ada', 'x') RETURNING id`).Scan(&userID); err != nil {
		t.Fatal(err)
	}

	s.recordDelivery(t.Context(), userID, channelPush, outcomeSent)
	s.recordDelivery(t.Context(), userID, channelPush, outcomeDropped)

	var rows int
	if err := pool.QueryRow(t.Context(),
		`SELECT count(*) FROM notification_deliveries WHERE user_id = $1 AND channel = 'push'`, userID).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	families, err := s.metrics.registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	var sent float64
	for _, family := range families {
		for _, metric := range family.GetMetric() {
			if family.GetName() == "lanes_notification_deliveries_total" && metric.GetLabel()[1].GetValue() == "sent" {
				sent = metric.GetCounter().GetValue()
			}
		}
	}
	if rows != 2 || sent != 1 {
		t.Errorf("%d rows and %v sent, want 2 and 1", rows, sent)
	}
}

// TestNotificationEventsReachTheHubCallbackOnlyAfterCommit pins the hook the senders use to the
// transaction of the notification: a rollback sends nothing.
func TestNotificationEventsReachTheHubCallbackOnlyAfterCommit(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	events := make(chan notificationEvent, 4)
	h := newHub()
	h.onNotification = func(e notificationEvent) { events <- e }
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	go h.listen(ctx, pool)
	<-h.listening

	const user = "11111111-1111-1111-1111-111111111111"
	notify := func(commit bool, id int) {
		t.Helper()
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, err = tx.Exec(ctx, `WITH inserted AS (SELECT $1::uuid AS user_id, $2::bigint AS id) `+notifyOnCommitSQL, user, id)
		if err != nil {
			t.Fatal(err)
		}
		if commit {
			err = tx.Commit(ctx)
		} else {
			err = tx.Rollback(ctx)
		}
		if err != nil {
			t.Fatal(err)
		}
	}

	notify(false, 1)
	notify(true, 2)

	select {
	case got := <-events:
		if got != (notificationEvent{UserID: user, NotificationID: 2}) {
			t.Fatalf("got %+v, want the committed notification 2", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the committed event did not arrive")
	}
	select {
	case got := <-events:
		t.Fatalf("a second event arrived: %+v", got)
	case <-time.After(200 * time.Millisecond):
	}
}
