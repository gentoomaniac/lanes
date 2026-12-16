package api

import (
	"errors"
	"net/http/httptest"
	"testing"
	"time"
)

func TestFileImportGateAdmitsOnePerUserAndBoundsTheQueue(t *testing.T) {
	t.Parallel()
	lim := defaultLimits()
	lim.FileImportSlots, lim.FileImportQueue, lim.FileImportWait = 1, 1, time.Minute
	gate := newFileImportGate(lim)
	ctx := t.Context()

	leaveAda, err := gate.enter(ctx, "ada")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gate.enter(ctx, "ada"); !errors.Is(err, errFileImportRunning) {
		t.Fatalf("a second import of the same user: %v", err)
	}

	waiting := make(chan error)
	go func() {
		leave, err := gate.enter(ctx, "bob")
		if err == nil {
			leave()
		}
		waiting <- err
	}()
	// Bob waits for Ada's slot; with him in the queue, Cy is turned away at once.
	for len(gate.admitted) < 2 {
		time.Sleep(time.Millisecond)
	}
	if _, err := gate.enter(ctx, "cy"); !errors.Is(err, errHashingBusy) {
		t.Fatalf("an import beyond the queue: %v", err)
	}

	leaveAda()
	if err := <-waiting; err != nil {
		t.Fatalf("the waiting import should run once the slot is free: %v", err)
	}
	leave, err := gate.enter(ctx, "ada")
	if err != nil {
		t.Fatalf("a user may start again after the first import ended: %v", err)
	}
	leave()
}

func TestFileImportGiveUpWaitingAfterTheWaitTime(t *testing.T) {
	t.Parallel()
	lim := defaultLimits()
	lim.FileImportSlots, lim.FileImportQueue, lim.FileImportWait = 1, 1, 10*time.Millisecond
	gate := newFileImportGate(lim)
	leave, err := gate.enter(t.Context(), "ada")
	if err != nil {
		t.Fatal(err)
	}
	defer leave()
	if _, err := gate.enter(t.Context(), "bob"); !errors.Is(err, errHashingBusy) {
		t.Fatalf("waiting past the wait time: %v", err)
	}
	// Bob's place in the queue and his user entry are free again.
	if _, err := gate.enter(t.Context(), "bob"); !errors.Is(err, errHashingBusy) {
		t.Fatalf("second try: %v", err)
	}
}

func TestAdmittedFileImportsHaveADeadlineAndAnHourlyLimit(t *testing.T) {
	t.Parallel()
	lim := defaultLimits()
	lim.FileImportsPerUserPerHour, lim.FileImportDeadline = 1, time.Hour
	s := &Server{fileImports: newFileImportGate(lim), fileImportStarts: newRateLimiter(lim.FileImportsPerUserPerHour, rateWindow), fileImportDeadline: lim.FileImportDeadline}
	me := &user{ID: "ada"}

	admitted, leave, err := s.admitFileImport(httptest.NewRecorder(), httptest.NewRequest("POST", "/", nil), me)
	if err != nil {
		t.Fatal(err)
	}
	if _, hasDeadline := admitted.Context().Deadline(); !hasDeadline {
		t.Fatal("the import has no deadline")
	}
	leave()
	if _, _, err := s.admitFileImport(httptest.NewRecorder(), httptest.NewRequest("POST", "/", nil), me); !errors.Is(err, errTooManyTrelloImports) {
		t.Fatalf("second start within the hour: %v", err)
	}
}
