package api_test

import (
	"net/http"
	"testing"
)

func TestColorThemeOfAUser(t *testing.T) {
	e := newEnv(t)
	bob := e.register("bob")

	if got := bob.expect(http.StatusOK, "GET", "/api/me", nil)["color_theme"]; got != "" {
		t.Fatalf("a new user has no colour theme of their own: %q", got)
	}
	updated := bob.expect(http.StatusOK, "PATCH", "/api/me", obj{"color_theme": " Olleet "})
	if updated["color_theme"] != "olleet" || updated["theme"] != "system" {
		t.Fatalf("the colour theme is stored canonical and the mode stays: %v", updated)
	}
	custom := bob.expect(http.StatusOK, "PATCH", "/api/me", obj{"color_theme": "#0079BF,#026AA7"})
	if custom["color_theme"] != "#0079bf,#026aa7" {
		t.Fatalf("custom theme: %v", custom)
	}
	for _, bad := range []string{"neon", "#12345,#ffffff", "#0079bf", "#0079bf,#026aa7,#e9eef4,#ffffff", "javascript:alert(1)"} {
		bob.expect(http.StatusBadRequest, "PATCH", "/api/me", obj{"color_theme": bad})
	}
	if got := bob.expect(http.StatusOK, "PATCH", "/api/me", obj{"name": "Bob B."})["color_theme"]; got != "#0079bf,#026aa7" {
		t.Fatalf("other changes keep the theme: %v", got)
	}
	if got := bob.expect(http.StatusOK, "PATCH", "/api/me", obj{"color_theme": ""})["color_theme"]; got != "" {
		t.Fatalf("an empty theme goes back to the instance default: %v", got)
	}
}
