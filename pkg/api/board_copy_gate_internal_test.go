package api

import (
	"errors"
	"net/http/httptest"
	"testing"
	"time"
)

func TestBoardCopiesAreOnePerUserWithADeadlineAndAnHourlyLimitOfAdmittedStarts(t *testing.T) {
	t.Parallel()
	lim := defaultLimits()
	lim.BoardCopiesPerUserPerHour, lim.BoardCopyDeadline = 2, time.Hour
	s := &Server{
		boardCopies:       newUserGate(lim.BoardCopySlots, lim.BoardCopyQueue, lim.BoardCopyWait, errBoardCopyRunning),
		boardCopyStarts:   newRateLimiter(lim.BoardCopiesPerUserPerHour, rateWindow),
		boardCopyDeadline: lim.BoardCopyDeadline,
	}
	me := &user{ID: "ada"}
	admit := func() (func(error), error) {
		admitted, finish, err := s.admitBoardCopy(httptest.NewRequest("POST", "/", nil), me)
		if err == nil {
			if _, hasDeadline := admitted.Context().Deadline(); !hasDeadline {
				t.Fatal("the copy has no deadline")
			}
		}
		return finish, err
	}

	finish, err := admit()
	if err != nil {
		t.Fatal(err)
	}
	// Turned away by the gate: not counted.
	for range 3 {
		if _, err := admit(); !errors.Is(err, errBoardCopyRunning) {
			t.Fatalf("a second copy at the same time: %v", err)
		}
	}
	finish(nil)

	// A request the server refused itself (400 here) is given back; one that timed out is not.
	finish, err = admit()
	if err != nil {
		t.Fatal(err)
	}
	finish(badRequest("not a template"))
	finish, err = admit()
	if err != nil {
		t.Fatalf("the refused start used up the hour: %v", err)
	}
	// A template over the copy budget keeps its start: measuring it locks the template.
	finish(errors.Join(errTemplateTooBig, badRequest("the template is too big to copy")))
	if _, err := admit(); !errors.Is(err, errTooManyBoardCopies) {
		t.Fatalf("a start beyond the hourly limit: %v", err)
	}
}
