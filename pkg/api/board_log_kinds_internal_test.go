package api

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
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

// The log must not show a row it cannot word: every kind has a case in the web's describers.
func TestEveryLogKindIsWordedByTheWebPage(t *testing.T) {
	t.Parallel()
	var describers strings.Builder
	for _, path := range []string{"../../web/src/board/card/describeChange.ts", "../../web/src/board/logEntries.ts"} {
		text, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		describers.Write(text)
	}
	for _, kind := range boardLogKinds {
		if !strings.Contains(describers.String(), `case "`+string(kind)+`":`) {
			t.Errorf("%s is in the log but web/src/board has no case for it: it would show as its raw name", kind)
		}
	}
}

var filesThatOnlyClassifyKinds = []string{"activity.go", "activity_kinds.go", "board_log_kinds.go", "notification_text.go"}

// A kind in the log that nothing writes is a filter that never shows anything. The files that only
// classify or word kinds (watcherKinds, the registry, the text of a notification) do not count as
// a writer.
func TestEveryLogKindHasAWriter(t *testing.T) {
	t.Parallel()
	constants, err := parser.ParseFile(token.NewFileSet(), "activity_kinds.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	constantOf := map[activityKind]string{}
	ast.Inspect(constants, func(n ast.Node) bool {
		if spec, ok := n.(*ast.ValueSpec); ok && len(spec.Values) == 1 {
			if value, err := strconv.Unquote(spec.Values[0].(*ast.BasicLit).Value); err == nil {
				constantOf[activityKind(value)] = spec.Names[0].Name
			}
		}
		return true
	})
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var code strings.Builder
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") || slices.Contains(filesThatOnlyClassifyKinds, file) {
			continue
		}
		text, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		code.Write(text)
	}
	spelledOutByTheImport := map[activityKind]bool{activityBoardImported: true} // pkg/trelloimport writes it
	for _, kind := range boardLogKinds {
		if !spelledOutByTheImport[kind] && !strings.Contains(code.String(), constantOf[kind]) {
			t.Errorf("%s is in the log but no code outside the files that only classify kinds mentions %s", kind, constantOf[kind])
		}
	}
}
