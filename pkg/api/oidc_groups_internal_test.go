package api

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestReadGroupsClaim(t *testing.T) {
	t.Parallel()
	manyGroups := make([]string, maxClaimGroups+1)
	for i := range manyGroups {
		manyGroups[i] = fmt.Sprintf("group-%d", i)
	}
	tests := []struct {
		name       string
		claims     string
		want       []string
		unreadable string
	}{
		{name: "an array of names", claims: `{"groups": ["a", "b"]}`, want: []string{"a", "b"}},
		{name: "one string is one group and is not split", claims: `{"groups": "a,b"}`, want: []string{"a,b"}},
		{name: "an absent claim is no groups", claims: `{"sub": "x"}`},
		{name: "null is no groups", claims: `{"groups": null}`},
		{name: "an empty array is no groups", claims: `{"groups": []}`},
		{name: "names are exact: case and spaces count", claims: `{"groups": ["Admins", " admins"]}`, want: []string{"Admins", " admins"}},
		{name: "duplicates are one", claims: `{"groups": ["a", "a"]}`, want: []string{"a"}},
		{name: "empty names and control characters are dropped", claims: `{"groups": ["", "a\nb", "ok", "x\u0000"]}`, want: []string{"ok"}},
		{name: "a name over 255 bytes is dropped", claims: `{"groups": ["` + strings.Repeat("a", 256) + `", "` + strings.Repeat("b", 255) + `"]}`, want: []string{strings.Repeat("b", 255)}},
		{name: "a null entry makes the claim unreadable", claims: `{"groups": ["a", null]}`, unreadable: groupsUnreadableType},
		{name: "an array of nulls is unreadable", claims: `{"groups": [null]}`, unreadable: groupsUnreadableType},
		{name: "an object is unreadable", claims: `{"groups": {"a": 1}}`, unreadable: groupsUnreadableType},
		{name: "a number is unreadable", claims: `{"groups": 3}`, unreadable: groupsUnreadableType},
		{name: "an array with a non-string is unreadable", claims: `{"groups": ["a", 1]}`, unreadable: groupsUnreadableType},
		{name: "more than 1000 entries are unreadable", claims: mustJSON(t, map[string]any{"groups": manyGroups}), unreadable: groupsUnreadableTooMany},
		{name: "exactly 1000 entries are read", claims: mustJSON(t, map[string]any{"groups": manyGroups[:maxClaimGroups]}), want: manyGroups[:maxClaimGroups]},
		{name: "_claim_names naming the claim is an overage", claims: `{"_claim_names": {"groups": "src1"}}`, unreadable: groupsUnreadableOverage},
		{name: "_claim_names naming another claim is no overage", claims: `{"_claim_names": {"other": "src1"}, "groups": ["a"]}`, want: []string{"a"}},
		{name: "hasgroups true is an overage", claims: `{"hasgroups": true}`, unreadable: groupsUnreadableOverage},
		{name: "hasgroups as the string true is an overage", claims: `{"hasgroups": "true"}`, unreadable: groupsUnreadableOverage},
		{name: "hasgroups false is none", claims: `{"hasgroups": false, "groups": ["a"]}`, want: []string{"a"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var claims map[string]json.RawMessage
			if err := json.Unmarshal([]byte(test.claims), &claims); err != nil {
				t.Fatal(err)
			}
			got := readGroupsClaim(claims, "groups")
			if got.Unreadable != test.unreadable || !reflect.DeepEqual(got.Names, test.want) {
				t.Errorf("got names %v, unreadable %q; want %v, %q", got.Names, got.Unreadable, test.want, test.unreadable)
			}
		})
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
