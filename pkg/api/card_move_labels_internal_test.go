package api

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// TestMatchLabelsFollowsTheSharedCases checks matchLabels against the cases that
// web/src/board/card/labelMatching.test.ts checks its TypeScript twin against: the dialog's
// preview and the server must not drift apart.
func TestMatchLabelsFollowsTheSharedCases(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/label_matching.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			Name    string         `json:"name"`
			Source  []label        `json:"source"`
			Target  []label        `json:"target"`
			Limit   int            `json:"limit"`
			Keep    []string       `json:"keep"`
			Carried []string       `json:"carried"`
			Dropped []droppedLabel `json:"dropped"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range fixture.Cases {
		got := matchLabels(c.Source, c.Target, c.Limit)
		want := labelMapping{Keep: c.Keep, Carried: c.Carried, Dropped: c.Dropped}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got %+v\nwant %+v", c.Name, got, want)
		}
	}
}
