package api_test

import (
	"net/http"
	"testing"
)

func TestUsersCanTurnLinkPreviewsOffForThemselves(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	bob, cleo := e.register("bob"), e.register("cleo")
	if got := bob.expect(http.StatusOK, "GET", "/api/me", nil)["show_link_previews"]; got != true {
		t.Fatalf("a new account shows previews: %v", got)
	}

	updated := bob.expect(http.StatusOK, "PATCH", "/api/me", obj{"show_link_previews": false})
	if updated["show_link_previews"] != false {
		t.Errorf("patched account: %v", updated)
	}
	if got := bob.expect(http.StatusOK, "GET", "/api/me", nil)["show_link_previews"]; got != false {
		t.Errorf("stored flag: %v", got)
	}
	// Other fields leave it alone, and it is the account's own: nobody else's changes.
	bob.expect(http.StatusOK, "PATCH", "/api/me", obj{"theme": "dark"})
	if got := bob.expect(http.StatusOK, "GET", "/api/me", nil)["show_link_previews"]; got != false {
		t.Errorf("flag after another change: %v", got)
	}
	if got := cleo.expect(http.StatusOK, "GET", "/api/me", nil)["show_link_previews"]; got != true {
		t.Errorf("another account's flag: %v", got)
	}
	bob.expect(http.StatusOK, "PATCH", "/api/me", obj{"show_link_previews": true})
}
