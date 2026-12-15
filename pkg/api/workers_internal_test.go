package api

import (
	"context"
	"slices"
	"testing"
	"time"
)

func TestWorkersWaitJoinsAllWorkers(t *testing.T) {
	w := newWorkers()
	release := make(chan struct{})
	for range 3 {
		w.start("job", func() { <-release })
	}
	close(release)
	if unfinished := w.wait(t.Context()); unfinished != nil {
		t.Fatalf("unfinished: %v", unfinished)
	}
}

func TestWorkersWaitNamesWhatIsStillRunningAtTheDeadline(t *testing.T) {
	w := newWorkers()
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	w.start("stuck", func() { <-release })
	w.start("quick", func() {})
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if got := w.wait(ctx); !slices.Equal(got, []string{"stuck"}) {
		t.Fatalf("unfinished: %v", got)
	}
}
