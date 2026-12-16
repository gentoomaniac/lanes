package safeimage

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAbandonedDecodeKeepsItsSlotUntilTheWorkEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	started, finish := make(chan struct{}), make(chan struct{})
	result := make(chan error, 1)
	go func() {
		_, err := Run(ctx, func() (int, error) {
			close(started)
			<-finish
			return 0, nil
		})
		result <- err
	}()
	<-started
	slotsBefore := len(decodeSlots)

	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("the caller should give up: %v", err)
	}
	if len(decodeSlots) != slotsBefore {
		t.Fatal("the slot was released while the decode still runs")
	}

	close(finish)
	deadline := time.Now().Add(5 * time.Second)
	for len(decodeSlots) == slotsBefore && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if len(decodeSlots) >= slotsBefore {
		t.Fatal("the slot was not released after the work ended")
	}
}

func TestDecodesGiveUpAtTheDeadlineWhenNoSlotIsFree(t *testing.T) {
	for range maxDecodes {
		decodeSlots <- struct{}{}
	}
	defer func() {
		for range maxDecodes {
			<-decodeSlots
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := Run(ctx, func() (int, error) { return 0, nil }); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("decode without a free slot: %v", err)
	}
}
