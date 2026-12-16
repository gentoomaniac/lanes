package api_test

import (
	"net/http"
	"testing"
)

func TestColorThemeOfAUserAndTheInstanceDefault(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("ada")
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

	// The instance default: admins set it, everybody (even logged out) reads it.
	anonymous := e.newClient()
	if got := anonymous.expect(http.StatusOK, "GET", "/api/auth/registration", nil)["default_color_theme"]; got != "" {
		t.Fatalf("default without a setting: %q", got)
	}
	bob.expect(http.StatusForbidden, "PATCH", "/api/admin/settings", obj{"default_color_theme": "ocean"})
	admin.expect(http.StatusBadRequest, "PATCH", "/api/admin/settings", obj{"default_color_theme": "neon"})
	set := admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"default_color_theme": "Ocean"})
	if set["default_color_theme"] != "ocean" {
		t.Fatalf("settings: %v", set)
	}
	if got := anonymous.expect(http.StatusOK, "GET", "/api/auth/registration", nil)["default_color_theme"]; got != "ocean" {
		t.Fatalf("the public registration info carries the default: %q", got)
	}
	if got := admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{})["default_color_theme"]; got != "ocean" {
		t.Fatalf("an empty patch keeps the default: %q", got)
	}
}
