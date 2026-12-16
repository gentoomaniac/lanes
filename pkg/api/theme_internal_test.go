package api

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestNormalizeColorTheme(t *testing.T) {
	t.Parallel()
	valid := map[string]string{
		"":                        "",
		"  ":                      "",
		"Ollert":                  "ollert",
		" lanes ":                 "lanes",
		"#5C5878,#FFFFFF":         "#5c5878,#ffffff",
		"#5c5878,#ffffff,#f3f4f6": "#5c5878,#ffffff,#f3f4f6",
		"#0079BF,#026AA7,#E9EEF4": "#0079bf,#026aa7,#e9eef4",
	}
	for input, want := range valid {
		if got, err := normalizeColorTheme(input); err != nil || got != want {
			t.Errorf("normalizeColorTheme(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	invalid := []string{
		"nonsense", "javascript:alert(1)", "#12345", "#1234567,#ffffff", "#5c5878", "#5c5878;#ffffff",
		"#5c5878, #ffffff", "#5c5878,#ffffff,#f3f4f6,#000000", "rgb(0,0,0),#ffffff", "#gggggg,#ffffff",
		"ollert,ollert", "olleet", strings.Repeat("a", 100), "<script>", "#5c5878,#ffffff,",
	}
	for _, input := range invalid {
		if got, err := normalizeColorTheme(input); err == nil {
			t.Errorf("normalizeColorTheme(%q) = %q, want an error", input, got)
		}
	}
}

// The browser knows the presets, the server must accept exactly those ids.
func TestPresetIDsMatchTheFrontend(t *testing.T) {
	t.Parallel()
	source, err := os.ReadFile("../../web/src/theme/presets.ts")
	if err != nil {
		t.Fatal(err)
	}
	var frontend []string
	for _, match := range regexp.MustCompile(`(?m)^    id: "([a-z-]+)",$`).FindAllStringSubmatch(string(source), -1) {
		frontend = append(frontend, match[1])
	}
	if !slices.Equal(frontend, colorThemePresets) {
		t.Errorf("web/src/theme/presets.ts has %v, pkg/api/theme.go has %v", frontend, colorThemePresets)
	}
}
