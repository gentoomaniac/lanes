package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// productionSources returns the text of every non-test Go file of the package by file name.
func productionSources(t *testing.T) map[string]string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	sources := map[string]string{}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		text, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		sources[file] = string(text)
	}
	return sources
}

// TestNotificationsAreReadThroughTheOneLoader: what a recipient sees of a card (its title, its
// reference, the boards of a move) is decided by loadNotifications, so no other file may run the
// query or scan its rows.
func TestNotificationsAreReadThroughTheOneLoader(t *testing.T) {
	t.Parallel()
	for file, text := range productionSources(t) {
		for _, name := range []string{"notificationQuery", "scanNotification"} {
			if file != "notifications.go" && strings.Contains(text, name) {
				t.Errorf("%s uses %s: read notifications with loadNotifications", file, name)
			}
		}
	}
}

// readersOfActivityData are the files that select an activity row's data, with what they do about
// the history of a card move (redactMoveData, see card_move_history.go). A new reader fails the
// test below until it is added here and, if it can show the data of a card, redacts it.
var readersOfActivityData = map[string]bool{
	"archive.go":        false, // reads only automation_list_id of the clean-up of a list
	"board_activity.go": true,
	"card_activity.go":  true,
	"my_feeds.go":       true,
	"notifications.go":  true,
}

func TestEveryReaderOfActivityDataRedactsTheHistoryOfAMove(t *testing.T) {
	t.Parallel()
	for file, text := range productionSources(t) {
		if !strings.Contains(text, "a.data") {
			continue
		}
		redacts, isListed := readersOfActivityData[file]
		switch {
		case !isListed:
			t.Errorf("%s reads activity data: list it in readersOfActivityData and redact the data of a card move with redactMoveData", file)
		case redacts && !strings.Contains(text, "redactMoveData("):
			t.Errorf("%s is listed as redacting the data of a card move but does not call redactMoveData", file)
		}
	}
}
