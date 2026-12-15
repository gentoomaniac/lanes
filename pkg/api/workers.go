package api

import (
	"context"
	"slices"
	"sync"
)

// workers keeps track of the server's background goroutines by name, so that shutdown can wait
// for them and say which ones did not finish. Request handlers that outlive their request
// (mails) are workers too.
type workers struct {
	mu      sync.Mutex
	running map[string]int
	// changed is closed, and replaced, whenever a worker ends.
	changed chan struct{}
}

func newWorkers() *workers {
	return &workers{running: map[string]int{}, changed: make(chan struct{})}
}

// start runs fn in a goroutine that wait can see.
func (w *workers) start(name string, fn func()) {
	w.mu.Lock()
	w.running[name]++
	w.mu.Unlock()
	go func() {
		defer w.end(name)
		fn()
	}()
}

func (w *workers) end(name string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.running[name]--; w.running[name] == 0 {
		delete(w.running, name)
	}
	close(w.changed)
	w.changed = make(chan struct{})
}

// wait returns when every worker has ended, with nil, or when ctx ends, with the sorted names of
// those still running.
func (w *workers) wait(ctx context.Context) []string {
	for {
		w.mu.Lock()
		if len(w.running) == 0 {
			w.mu.Unlock()
			return nil
		}
		changed := w.changed
		unfinished := make([]string, 0, len(w.running))
		for name := range w.running {
			unfinished = append(unfinished, name)
		}
		w.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			slices.Sort(unfinished)
			return unfinished
		}
	}
}
