package api

import (
	"fmt"
	"testing"
	"time"
)

func TestIdlePushBucketsAreForgotten(t *testing.T) {
	t.Parallel()
	now := time.Unix(1_800_000_000, 0)
	d := &pushDeliverer{
		buckets: map[string]*pushBucket{},
		now:     func() time.Time { return now },
		after:   func(time.Duration, func()) {},
	}
	for i := range 3 * pushSweepAbove {
		d.takeToken(fmt.Sprint("subscription-", i), "user", 1)
	}
	if len(d.buckets) != 3*pushSweepAbove {
		t.Fatalf("%d buckets: busy ones must be kept", len(d.buckets))
	}

	now = now.Add(pushBucketBurst*pushBucketRefill + time.Second) // every bucket is full again
	d.takeToken("a-new-subscription", "user", 1)

	if len(d.buckets) != 1 {
		t.Errorf("%d buckets after they all were idle, want only the new one", len(d.buckets))
	}
}

func TestAPushBucketWithASummaryWaitingIsKept(t *testing.T) {
	t.Parallel()
	now := time.Unix(1_800_000_000, 0)
	d := &pushDeliverer{
		buckets: map[string]*pushBucket{},
		now:     func() time.Time { return now },
		after:   func(time.Duration, func()) {},
	}
	for range pushBucketBurst + 1 {
		d.takeToken("busy", "user", 1)
	}
	for i := range pushSweepAbove {
		d.takeToken(fmt.Sprint("subscription-", i), "user", 1)
	}
	now = now.Add(time.Hour)
	d.takeToken("a-new-subscription", "user", 1)

	if d.buckets["busy"] == nil {
		t.Error("the bucket that waits to send a summary was swept")
	}
}
