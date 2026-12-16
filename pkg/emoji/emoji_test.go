package emoji_test

import (
	"os"
	"strings"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/emoji"
)

func TestCanonical(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"simple", "👍", "👍"},
		{"skin tone", "👍🏽", "👍🏽"},
		{"zwj family", "👨‍👩‍👧‍👦", "👨‍👩‍👧‍👦"},
		{"flag", "🇩🇪", "🇩🇪"},
		{"keycap", "1️⃣", "1️⃣"},
		{"heart with selector", "❤️", "❤️"},
		{"heart without selector", "❤", "❤️"},
		{"text", "a", ""},
		{"digit", "1", ""},
		{"word", "ok", ""},
		{"empty", "", ""},
		{"two emoji", "👍👍", ""},
		{"emoji and text", "👍a", ""},
		{"space", "👍 ", ""},
		{"lone selector", "️", ""},
		{"lone zwj", "‍", ""},
		{"too long", strings.Repeat("👍", 100), ""},
	}
	for _, test := range tests {
		got, ok := emoji.Canonical(test.in)
		if got != test.want || ok != (test.want != "") {
			t.Errorf("%s: Canonical(%q) = %q, %v; want %q", test.name, test.in, got, ok, test.want)
		}
	}
}

// The picker in the app and the server must offer and accept the same emoji.
func TestListIsTheSameAsTheApps(t *testing.T) {
	server, err := os.ReadFile("emoji.json")
	if err != nil {
		t.Fatal(err)
	}
	app, err := os.ReadFile("../../web/src/emoji/emoji.json")
	if err != nil {
		t.Fatal(err)
	}
	if string(server) != string(app) {
		t.Error("pkg/emoji/emoji.json and web/src/emoji/emoji.json differ; run web/scripts/make-emoji.mjs")
	}
}
