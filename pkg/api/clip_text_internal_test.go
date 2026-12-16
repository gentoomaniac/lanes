package api

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// A cut inside a multi-byte character would leave invalid UTF-8, which Postgres refuses.
func TestClipTextCutsAtCharacterBoundaries(t *testing.T) {
	t.Parallel()
	text := strings.Repeat("ä", 400)
	got := clipText(text, 300)
	if !utf8.ValidString(got) || utf8.RuneCountInString(got) != 300 {
		t.Fatalf("clipped to %d runes, valid %v", utf8.RuneCountInString(got), utf8.ValidString(got))
	}
	if clipText("short", 300) != "short" {
		t.Fatal("a short text changed")
	}
}
