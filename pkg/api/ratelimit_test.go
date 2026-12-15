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

func TestRateLimiterEvictsWhenFull(t *testing.T) {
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
