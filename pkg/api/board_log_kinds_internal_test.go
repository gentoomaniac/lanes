package api

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestEveryActivityKindIsInTheLogOrSaysWhyNot(t *testing.T) {
	t.Parallel()
	for kind := range constValues(t, "activity_kinds.go", "activityKind") {
		_, isOut := kindsOutOfTheLog[activityKind(kind)]
		isIn := slices.Contains(boardLogKinds, activityKind(kind))
		switch {
		case isIn && isOut:
			t.Errorf("%s is in a log group and in kindsOutOfTheLog", kind)
		case !isIn && !isOut:
			t.Errorf("%s is in no log group and not in kindsOutOfTheLog: choose, and say why when it stays out", kind)
		}
	}
}

func TestLogKindsAreDeclaredAndInOneGroup(t *testing.T) {
	t.Parallel()
	declared := constValues(t, "activity_kinds.go", "activityKind")
	seen := map[activityKind]string{}
	for group, kinds := range boardLogGroups {
		for _, kind := range kinds {
			if !declared[string(kind)] {
				t.Errorf("group %s has %q, which is not a declared activityKind", group, kind)
			}
			if other, isTwice := seen[kind]; isTwice {
				t.Errorf("%s is in the groups %s and %s", kind, other, group)
			}
			seen[kind] = group
		}
	}
	if len(seen) != len(boardLogKinds) {
		t.Errorf("boardLogKinds has %d kinds, the groups %d", len(boardLogKinds), len(seen))
	}
	for kind, reason := range kindsOutOfTheLog {
		if !declared[string(kind)] || reason == "" {
			t.Errorf("kindsOutOfTheLog: %q is not declared or has no reason", kind)
		}
	}
}

func TestMemberOnlyKindsAreLogKinds(t *testing.T) {
	t.Parallel()
	for _, kind := range boardMemberOnlyKinds {
		if !slices.Contains(boardLogKinds, kind) {
			t.Errorf("%s is member-only but not a log kind", kind)
		}
	}
}

func TestTheLogIndexCoversExactlyTheLogKinds(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("../db/migrations/*board_log_index*.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("want one migration with board_log_index in its name, got %v (%v)", files, err)
	}
	text, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	list := regexp.MustCompile(`(?s)WHERE kind IN \((.*?)\)`).FindStringSubmatch(string(text))
	if list == nil {
		t.Fatal("the migration has no WHERE kind IN (...)")
	}
	var indexed, logged []string
	for _, literal := range strings.Split(list[1], ",") {
		indexed = append(indexed, strings.Trim(strings.TrimSpace(literal), "'"))
	}
	for _, kind := range boardLogKinds {
		logged = append(logged, string(kind))
	}
	slices.Sort(indexed)
	slices.Sort(logged)
	if !slices.Equal(indexed, logged) {
		t.Errorf("the partial index lists %v, boardLogKinds is %v", indexed, logged)
	}
}

// board_member_added and board_transferred reach the person they are about whatever the setting
// says (see board_activity_test.go); every other log kind follows the setting.
func TestTheSettingHidesEveryLogKindButThoseAddressedToAPerson(t *testing.T) {
	t.Parallel()
	for _, kind := range kindsAddressedToAPerson {
		if strings.Contains(settingGatedKindsSQL, kind.sql()) {
			t.Errorf("%s must not be hidden by the setting: %s", kind, settingGatedKindsSQL)
		}
	}
	for _, kind := range boardLogKinds {
		if !slices.Contains(kindsAddressedToAPerson, kind) && !strings.Contains(settingGatedKindsSQL, kind.sql()) {
			t.Errorf("%s is a log kind that the setting does not hide", kind)
		}
	}
	for _, kind := range []activityKind{activityCardMovedBoard, activityCardLeftBoard, activityCardCreated} {
		if !strings.Contains(settingGatedKindsSQL, kind.sql()) {
			t.Errorf("%s dropped out of the kinds the setting hides", kind)
		}
	}
}
