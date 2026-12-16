package api

import "testing"

func TestEventTypesAreNotSpelledOutOutsideTheirConstants(t *testing.T) {
	t.Parallel()
	declared := constValues(t, "event_types.go", "eventType")
	for _, place := range spelledOut(t, declared, "event_types.go",
		// The audit kinds token.revoked and board.deleted are not events.
		"audit.go", "audit_boards.go") {
		t.Errorf("use the eventType constant: %s", place)
	}
}
