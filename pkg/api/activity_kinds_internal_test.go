package api

import "testing"

func TestWatcherKindsAreDeclaredActivityKinds(t *testing.T) {
	t.Parallel()
	declared := constValues(t, "activity_kinds.go", "activityKind")
	for kind := range watcherKinds {
		if !declared[string(kind)] {
			t.Errorf("watcherKinds has %q, which is not a declared activityKind", kind)
		}
	}
}

func TestActivityKindsAreNotSpelledOutOutsideTheirConstants(t *testing.T) {
	t.Parallel()
	declared := constValues(t, "activity_kinds.go", "activityKind")
	for _, place := range spelledOut(t, declared, "activity_kinds.go") {
		t.Errorf("use the activityKind constant: %s", place)
	}
}
