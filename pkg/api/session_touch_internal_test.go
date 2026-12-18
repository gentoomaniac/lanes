package api

import (
	"fmt"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/dbtest"
)

func TestTouchTrackerAllowsOneWritePerKeyAndInterval(t *testing.T) {
	t.Parallel()
	now := time.Now()
	tracker := newTouchTracker(5*time.Minute, func() time.Time { return now })

	if _, due := tracker.due("a"); !due {
		t.Fatal("the first touch of a key must write")
	}
	now = now.Add(4 * time.Minute)
	if _, due := tracker.due("a"); due {
		t.Error("a second touch within the interval must not write")
	}
	if _, due := tracker.due("b"); !due {
		t.Error("another key has its own interval")
	}
	now = now.Add(time.Minute)
	if _, due := tracker.due("a"); !due {
		t.Error("a touch after the interval must write again")
	}
}

func TestTouchTrackerStaysWithinItsCapacity(t *testing.T) {
	t.Parallel()
	now := time.Now()
	tracker := newTouchTracker(5*time.Minute, func() time.Time { return now })

	for i := range touchTrackerCapacity + 100 {
		tracker.due(fmt.Sprint("fresh-", i))
		if len(tracker.writtenAt) > touchTrackerCapacity {
			t.Fatalf("%d entries after %d keys, capacity %d", len(tracker.writtenAt), i+1, touchTrackerCapacity)
		}
	}

	now = now.Add(time.Hour)
	tracker.due("late")
	if len(tracker.writtenAt) != 1 {
		t.Errorf("%d entries, want only the new one: the old ones are past the interval", len(tracker.writtenAt))
	}
}

func TestSweepDeletesSessionsExpiredForADayAndKeepsTheRest(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	s := &Server{db: pool}
	userID := insertReturningID(t, pool, `INSERT INTO users (email, name, password_hash) VALUES ('a@example.com', 'a', 'x') RETURNING id`)
	mustExec(t, pool, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES
		(sha256('live'::bytea), $1, now() + interval '1 hour'),
		(sha256('just expired'::bytea), $1, now() - interval '1 hour')`, userID)
	mustExec(t, pool, `INSERT INTO sessions (token_hash, user_id, expires_at)
		SELECT sha256(i::text::bytea), $1, now() - interval '2 days' FROM generate_series(1, $2::int) i`, userID, sessionSweepBatch+5)

	deleted, err := s.deleteExpiredSessions(t.Context())
	if err != nil || deleted != sessionSweepBatch+5 {
		t.Fatalf("deleted %d (%v), want %d, more than one batch", deleted, err, sessionSweepBatch+5)
	}
	var left int
	mustScan(t, pool, `SELECT count(*) FROM sessions`, &left)
	if left != 2 {
		t.Errorf("%d sessions left, want the live one and the one expired for less than a day", left)
	}
}
