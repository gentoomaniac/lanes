package api

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The web code spells the activity kinds, event types and notification reasons out as string
// literals (they are plain strings in its types), so a rename here would silently stop a
// description or a live update there. These tests read the web sources for the spellings.

const webSource = "../../web/src"

// webStrings returns every match of the pattern (its first group) in the web sources whose path
// is selected by the filter, with the file, for the failure message.
func webStrings(t *testing.T, pattern *regexp.Regexp, isWanted func(path string) bool) map[string]string {
	t.Helper()
	found := map[string]string{}
	err := filepath.WalkDir(webSource, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !isWanted(path) {
			return err
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, match := range pattern.FindAllStringSubmatch(string(source), -1) {
			found[match[1]] = path
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) == 0 {
		t.Fatalf("no match of %s in %s", pattern, webSource)
	}
	return found
}

func isWebCode(path string) bool {
	return (strings.HasSuffix(path, ".ts") || strings.HasSuffix(path, ".tsx")) && !strings.Contains(path, ".test.")
}

func TestWebKnowsOnlyDeclaredActivityKinds(t *testing.T) {
	t.Parallel()
	declared := constValues(t, "activity_kinds.go", "activityKind")
	describers := func(path string) bool {
		return strings.HasSuffix(path, "notifications/describe.ts") || strings.HasSuffix(path, "card/describeChange.ts")
	}
	cases := regexp.MustCompile(`case "([a-z_]+)":`)
	for kind, path := range webStrings(t, cases, describers) {
		if !declared[kind] {
			t.Errorf("%s describes the activity kind %q, which the server does not declare", path, kind)
		}
	}
	comparisons := regexp.MustCompile(`\b(?:entry|item)\.kind === "([a-z_]+)"`)
	for kind, path := range webStrings(t, comparisons, isWebCode) {
		if !declared[kind] {
			t.Errorf("%s compares with the kind %q, which the server does not declare", path, kind)
		}
	}
}

func TestWebKnowsOnlyDeclaredEventTypes(t *testing.T) {
	t.Parallel()
	declared := constValues(t, "event_types.go", "eventType")
	comparisons := regexp.MustCompile(`\.type === "([a-z.]+)"`)
	for eventType, path := range webStrings(t, comparisons, isWebCode) {
		// resync is made up by the browser when its stream was down (liveEvents.ts).
		if !declared[eventType] && eventType != "resync" {
			t.Errorf("%s compares with the event type %q, which the server does not declare", path, eventType)
		}
	}
}

func TestWebNotificationReasonsAreTheDeclaredOnes(t *testing.T) {
	t.Parallel()
	source, err := os.ReadFile(webSource + "/notifications/types.ts")
	if err != nil {
		t.Fatal(err)
	}
	union := regexp.MustCompile(`reason: ((?:"[a-z]+"(?: \| )?)+);`).FindSubmatch(source)
	if union == nil {
		t.Fatal("no reason union in notifications/types.ts")
	}
	var inWeb, inServer []string
	for _, literal := range regexp.MustCompile(`"([a-z]+)"`).FindAllSubmatch(union[1], -1) {
		inWeb = append(inWeb, string(literal[1]))
	}
	for _, reason := range notificationReasons {
		inServer = append(inServer, string(reason))
	}
	slices.Sort(inWeb)
	slices.Sort(inServer)
	if !slices.Equal(inWeb, inServer) {
		t.Errorf("web/src/notifications/types.ts has the reasons %v, the server %v", inWeb, inServer)
	}
}
