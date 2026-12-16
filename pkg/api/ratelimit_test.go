package api

import (
	"fmt"
	"testing"
	"time"
)

func TestRateLimiterAllowsTheLimitPerKey(t *testing.T) {
	t.Parallel()
	limiter := newRateLimiter(2, time.Hour)
	if !limiter.allow("a", 1) || !limiter.allow("a", 1) || limiter.allow("a", 1) {
		t.Error("key a should get exactly two events")
	}
	if limiter.allow("b", 3) || !limiter.allow("b", 2) {
		t.Error("a batch over the limit must be refused whole, one within it accepted")
	}
}

func TestRateLimiterEvictsWhenFull(t *testing.T) {
	t.Parallel()
	limiter := newRateLimiter(1, time.Hour)
	for i := range rateLimiterMaxKeys {
		if !limiter.allow(fmt.Sprint(i), 1) {
			t.Fatalf("key %d refused before the limiter was full", i)
		}
	}
	if !limiter.allow("newcomer", 1) {
		t.Error("a full limiter must still accept a new key")
	}
	if limiter.allow("newcomer", 1) {
		t.Error("the newcomer must be limited like any key")
	}
	if len(limiter.hits) > rateLimiterMaxKeys {
		t.Errorf("%d keys, want at most %d", len(limiter.hits), rateLimiterMaxKeys)
	}
}

func TestKeepingRateLimiterNeitherEvictsLiveKeysNorRefusesNewOnes(t *testing.T) {
	t.Parallel()
	limiter := newKeepingRateLimiter(1, time.Hour)
	for i := range rateLimiterMaxKeys {
		if !limiter.allow(fmt.Sprint(i), 1) {
			t.Fatalf("key %d refused before the limiter was full", i)
		}
	}
	newcomer, isAllowed, _ := limiter.reserve("newcomer")
	if !isAllowed || newcomer.isTracked() {
		t.Errorf("a new key in a full limiter: allowed %v, tracked %v, want allowed and untracked", isAllowed, newcomer.isTracked())
	}
	if limiter.allow("0", 1) {
		t.Error("the counter of a live key was evicted")
	}
	limiter.refund(newcomer)
	if len(limiter.hits) != rateLimiterMaxKeys {
		t.Errorf("%d keys, want %d", len(limiter.hits), rateLimiterMaxKeys)
	}
}

func TestKeepingRateLimiterEvictsExpiredKeys(t *testing.T) {
	t.Parallel()
	limiter := newKeepingRateLimiter(1, time.Millisecond)
	for i := range rateLimiterMaxKeys {
		limiter.allow(fmt.Sprint(i), 1)
	}
	time.Sleep(5 * time.Millisecond)
	limiter.lastSweep = time.Time{}
	if !limiter.allow("newcomer", 1) {
		t.Error("a limiter full of expired keys refused a new key")
	}
}

func TestRateLimiterRefundsExactlyTheReservation(t *testing.T) {
	t.Parallel()
	limiter := newRateLimiter(2, time.Hour)
	first, _, _ := limiter.reserve("a")
	second, _, _ := limiter.reserve("a")

	limiter.refund(first)
	limiter.refund(first)
	if got := len(limiter.hits["a"]); got != 1 || limiter.hits["a"][0].id != second.id {
		t.Errorf("hits %v, want only the second reservation", limiter.hits["a"])
	}
	limiter.refund(second)
	if _, isThere := limiter.hits["a"]; isThere {
		t.Error("an empty bucket stays in the limiter")
	}
}

func TestRateLimiterRefundAfterTheEventLeftIsANoOp(t *testing.T) {
	t.Parallel()
	limiter := newRateLimiter(1, time.Millisecond)
	old, _, _ := limiter.reserve("a")
	time.Sleep(5 * time.Millisecond)
	fresh, isAllowed, _ := limiter.reserve("a")
	if !isAllowed {
		t.Fatal("the old event still counts")
	}
	limiter.refund(old)
	if got := len(limiter.hits["a"]); got != 1 {
		t.Errorf("a late refund took back a newer event: %d left", got)
	}
	limiter.refund(fresh)
}

func TestRateLimiterClearForgetsAKey(t *testing.T) {
	t.Parallel()
	limiter := newRateLimiter(1, time.Hour)
	limiter.allow("a", 1)
	limiter.clear("a")
	if !limiter.allow("a", 1) {
		t.Error("a cleared key is still limited")
	}
}
