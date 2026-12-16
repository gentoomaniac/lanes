package api

import (
	"context"
	"regexp"
	"slices"
	"strings"
)

// A colour theme is a string: the id of a preset, or two or three comma-separated #rrggbb
// colours (primary, top bar and optionally the page background), like the sidebar theme strings
// people share in other chat apps. The browser turns it into CSS variables
// (web/src/theme/engine.ts); the server only stores it, so it validates strictly and keeps one
// canonical spelling. The empty string means "no choice": the instance default applies.

// colorThemePresets are the ids in web/src/theme/presets.ts; a test keeps both lists equal.
var colorThemePresets = []string{"lanes", "violet", "ollert", "ocean", "forest", "ember", "contrast"}

const maxColorThemeBytes = 40

var customColorTheme = regexp.MustCompile(`^#[0-9a-f]{6}(,#[0-9a-f]{6}){1,2}$`)

// normalizeColorTheme returns the canonical (trimmed, lower case) theme string, or a 400.
func normalizeColorTheme(raw string) (string, error) {
	theme := strings.ToLower(strings.TrimSpace(raw))
	if theme == "" {
		return "", nil
	}
	if len(theme) <= maxColorThemeBytes && (slices.Contains(colorThemePresets, theme) || customColorTheme.MatchString(theme)) {
		return theme, nil
	}
	return "", badRequest("color_theme must be a preset id (" + strings.Join(colorThemePresets, ", ") + ") or two or three #rrggbb colours separated by commas")
}

// defaultColorTheme is the instance's theme for people who picked none ("" is the built-in one).
func (s *Server) defaultColorTheme(ctx context.Context, q querier) (string, error) {
	return readSetting[string](ctx, s, q, settingColorTheme)
}
