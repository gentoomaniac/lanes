package api_test

import (
	"net/http"
	"testing"

	"github.com/gentoomaniac/trello/pkg/config"
)

func TestServerSettingsAreAdminOnly(t *testing.T) {
	e := newEnv(t)
	admin := e.register("ada")
	bob := e.register("bob")

	bob.expect(http.StatusForbidden, "GET", "/api/admin/settings", nil)
	bob.expect(http.StatusForbidden, "PATCH", "/api/admin/settings", obj{"registration_mode": "admin"})
	e.newClient().expect(http.StatusUnauthorized, "GET", "/api/admin/settings", nil)

	if mode := admin.expect(http.StatusOK, "GET", "/api/admin/settings", nil)["registration_mode"]; mode != "open" {
		t.Fatalf("default mode should come from the config: %v", mode)
	}
}

func TestServerSettingsPatchOverridesConfig(t *testing.T) {
	e := newEnvWithConfig(t, config.Config{RegistrationMode: config.RegistrationInvite})
	admin := e.register("ada")

	if mode := admin.expect(http.StatusOK, "GET", "/api/admin/settings", nil)["registration_mode"]; mode != "invite" {
		t.Fatalf("initial mode: %v", mode)
	}
	admin.expect(http.StatusBadRequest, "PATCH", "/api/admin/settings", obj{"registration_mode": "everyone"})
	patched := admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"registration_mode": "open"})
	if patched["registration_mode"] != "open" {
		t.Fatalf("patched settings: %v", patched)
	}
	if mode := admin.expect(http.StatusOK, "GET", "/api/admin/settings", nil)["registration_mode"]; mode != "open" {
		t.Fatalf("stored mode must win over the config: %v", mode)
	}
	// An empty patch keeps everything.
	admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{})
}
