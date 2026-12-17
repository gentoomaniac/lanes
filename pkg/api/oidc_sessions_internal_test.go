package api

import (
	"net/url"
	"testing"
)

func TestBuildEndSessionURL(t *testing.T) {
	t.Parallel()
	got := buildEndSessionURL("https://id.example.com/logout?ui_locales=de", "hint.jwt.token", "lanes", "https://lanes.example.com/login")
	target, err := url.Parse(got)
	if err != nil {
		t.Fatal(err)
	}
	query := target.Query()
	if target.Host != "id.example.com" || target.Path != "/logout" || query.Get("ui_locales") != "de" || query.Get("id_token_hint") != "hint.jwt.token" ||
		query.Get("client_id") != "lanes" || query.Get("post_logout_redirect_uri") != "https://lanes.example.com/login" {
		t.Fatalf("got %q", got)
	}

	withoutToken, err := url.Parse(buildEndSessionURL("https://id.example.com/logout", "", "lanes", "https://lanes.example.com/login"))
	if err != nil {
		t.Fatal(err)
	}
	if withoutToken.Query().Has("id_token_hint") {
		t.Fatalf("a hint without a token: %q", withoutToken)
	}
}

func TestBuildEndSessionURLRefusesAddressesThatAreNoWebPage(t *testing.T) {
	t.Parallel()
	for _, endpoint := range []string{"", "javascript:alert(1)", "//id.example.com/logout", "/logout", "ftp://id.example.com/logout", "https:///logout", "https://id.example.com/%zz"} {
		if got := buildEndSessionURL(endpoint, "token", "lanes", "https://lanes.example.com/login"); got != "" {
			t.Errorf("buildEndSessionURL(%q) = %q, want nothing", endpoint, got)
		}
	}
}
