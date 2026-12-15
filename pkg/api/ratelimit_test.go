package api

import (
	"fmt"
	"testing"
	"time"
)

func TestRateLimiterAllowsTheLimitPerKey(t *testing.T) {
	limiter := newRateLimiter(2, time.Hour)
	if !limiter.allow("a", 1) || !limiter.allow("a", 1) || limiter.allow("a", 1) {
		t.Error("key a should get exactly two events")
	}
	if limiter.allow("b", 3) || !limiter.allow("b", 2) {
		t.Error("a batch over the limit must be refused whole, one within it accepted")
	}
}

func TestRateLimiterRefusesNewKeysWhenFull(t *testing.T) {
	limiter := newRateLimiter(1, time.Hour)
	for i := range rateLimiterMaxKeys {
		if !limiter.allow(fmt.Sprint(i), 1) {
			t.Fatalf("key %d refused before the limiter was full", i)
		}
	}
	if limiter.allow("one too many", 1) {
		t.Error("a new key was accepted into a full limiter")
	}

	// Once the events expire, the sweep makes room again.
	limiter.window = time.Nanosecond
	limiter.lastSweep = time.Time{}
	if !limiter.allow("fresh", 1) {
		t.Error("expired keys were not swept")
	}
}
