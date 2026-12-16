// Package emoji knows which emoji Lanes accepts as a reaction: those of the bundled list
// (emoji.json, made by web/scripts/make-emoji.mjs from the Unicode emoji-test.txt, the same file
// the picker in the app shows). Nothing is fetched at run time.
package emoji

import (
	_ "embed"
	"encoding/json"
	"strings"
	"sync"
)

//go:embed emoji.json
var listJSON []byte

// variationSelector turns the character before it into its emoji form. Keyboards and pickers
// leave it out or add it as they please, so the lookup ignores it.
const variationSelector = "️"

// maxBytes bounds the input before the lookup; the longest sequence in the list has 35 bytes.
const maxBytes = 64

var lookup = sync.OnceValue(func() map[string]string {
	var groups []struct {
		Emoji [][2]string `json:"emoji"`
	}
	if err := json.Unmarshal(listJSON, &groups); err != nil {
		panic("emoji.json is not valid: " + err.Error())
	}
	byKey := map[string]string{}
	for _, group := range groups {
		for _, entry := range group.Emoji {
			byKey[strings.ReplaceAll(entry[0], variationSelector, "")] = entry[0]
		}
	}
	return byKey
})

// Canonical returns the fully qualified form of s if s is exactly one emoji of the list, so
// that "❤" and "❤️" are the same reaction. Anything else (text, two emoji, an emoji with
// text around it) is not an emoji.
func Canonical(s string) (string, bool) {
	if s == "" || len(s) > maxBytes {
		return "", false
	}
	canonical, ok := lookup()[strings.ReplaceAll(s, variationSelector, "")]
	return canonical, ok
}
