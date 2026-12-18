package api_test

import (
	"net/http"
	"testing"
)

func TestBoardColorThemeIsSetByEditorsValidatedAndRecorded(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f := newBoardFixture(e)
	editor, viewer := e.register("editor"), e.register("viewer")
	f.addBoardMember(editor, "editor")
	f.addBoardMember(viewer, "viewer")

	if got := objOf(t, f.owner.expect(http.StatusOK, "GET", f.boardViewPath, nil), "board")["color_theme"]; got != "" {
		t.Fatalf("a new board has no theme: %q", got)
	}
	viewer.expectStatus(http.StatusForbidden, "PATCH", f.boardViewPath, obj{"color_theme": "ocean"})
	for _, bad := range []string{"neon", "#12345,#ffffff", "#0079bf", "javascript:alert(1)"} {
		editor.expectStatus(http.StatusBadRequest, "PATCH", f.boardViewPath, obj{"color_theme": bad})
	}

	if got := editor.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"color_theme": " Ocean "})["color_theme"]; got != "ocean" {
		t.Fatalf("an editor sets the theme, stored canonical: %v", got)
	}
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"color_theme": "#0079BF,#026AA7"})
	if got := f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"title": "Renamed"})["color_theme"]; got != "#0079bf,#026aa7" {
		t.Fatalf("other changes keep the theme: %v", got)
	}
	viewerView := objOf(t, viewer.expect(http.StatusOK, "GET", f.boardViewPath, nil), "board")
	if viewerView["color_theme"] != "#0079bf,#026aa7" {
		t.Fatalf("everybody who reads the board gets the theme: %v", viewerView["color_theme"])
	}

	// Setting the theme it already has records nothing; removing it does.
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"color_theme": "#0079bf,#026aa7"})
	f.owner.expect(http.StatusOK, "PATCH", f.boardViewPath, obj{"color_theme": ""})
	var themeChanges []obj
	for _, item := range objsOf(t, f.owner.expect(http.StatusOK, "GET", f.boardViewPath+"/activity", nil), "items") {
		if item["kind"] == "board_theme_changed" {
			themeChanges = append(themeChanges, item)
		}
	}
	if len(themeChanges) != 3 {
		t.Fatalf("expected 3 recorded theme changes, got %v", themeChanges)
	}
	newest := objOf(t, themeChanges[0], "data")
	if newest["from"] != "#0079bf,#026aa7" || newest["to"] != "" {
		t.Fatalf("the newest change removes the theme: %v", newest)
	}
}

func TestBoardThemePreferencesOfAUser(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	bob := e.register("bob")

	me := bob.expect(http.StatusOK, "GET", "/api/me", nil)
	if me["use_board_themes"] != true || me["show_board_backgrounds"] != true {
		t.Fatalf("both default to on: %v", me)
	}
	updated := bob.expect(http.StatusOK, "PATCH", "/api/me", obj{"use_board_themes": false})
	if updated["use_board_themes"] != false || updated["show_board_backgrounds"] != true {
		t.Fatalf("only the given flag changes: %v", updated)
	}
	updated = bob.expect(http.StatusOK, "PATCH", "/api/me", obj{"show_board_backgrounds": false})
	if updated["use_board_themes"] != false || updated["show_board_backgrounds"] != false {
		t.Fatalf("the flags are independent: %v", updated)
	}
	if got := bob.expect(http.StatusOK, "PATCH", "/api/me", obj{"name": "Bob B."}); got["use_board_themes"] != false {
		t.Fatalf("other changes keep the flags: %v", got)
	}
}

func TestCardsTableLayoutIsAPersonalPreference(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, bob := e.register("ada"), e.register("bob")

	if me := ada.expect(http.StatusOK, "GET", "/api/me", nil); me["cards_table"] != "standard" {
		t.Errorf("the default layout is standard: %v", me["cards_table"])
	}
	if got := ada.expect(http.StatusOK, "PATCH", "/api/me", obj{"cards_table": "compact"}); got["cards_table"] != "compact" {
		t.Errorf("patched layout %v, want compact", got["cards_table"])
	}
	// It is kept, survives other changes and belongs to the one person.
	ada.expect(http.StatusOK, "PATCH", "/api/me", obj{"name": "Ada L."})
	if me := ada.expect(http.StatusOK, "GET", "/api/me", nil); me["cards_table"] != "compact" {
		t.Errorf("the layout was lost: %v", me["cards_table"])
	}
	if me := bob.expect(http.StatusOK, "GET", "/api/me", nil); me["cards_table"] != "standard" {
		t.Errorf("another person's layout changed: %v", me["cards_table"])
	}
	ada.expect(http.StatusBadRequest, "PATCH", "/api/me", obj{"cards_table": "wide"})
}
