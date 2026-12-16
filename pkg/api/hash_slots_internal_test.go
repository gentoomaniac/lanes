package api

import (
	"errors"
	"testing"
	"time"
)

func TestHashSlotsRunOutQuickly(t *testing.T) {
	t.Parallel()
	s := &Server{hashSlots: make(chan struct{}, 1), hashSlotWait: 20 * time.Millisecond}
	release, err := s.acquireHashSlot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := s.hashPassword(t.Context(), "a password"); !errors.Is(err, errHashingBusy) {
		t.Errorf("error %v, want busy", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("took %v", elapsed)
	}
	release()
	// A freed slot is taken again at once; no hash has to run for that.
	release, err = s.acquireHashSlot(t.Context())
	if err != nil {
		t.Errorf("after release: %v", err)
	}
	release()
}
