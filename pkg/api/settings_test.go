package api_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/config"
)

func TestServerSettingsAreAdminOnly(t *testing.T) {
	t.Parallel()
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

func TestServerSettingsShowTheBuildToAdminsOnly(t *testing.T) {
	e := newEnv(t, withConfig(config.Config{RegistrationMode: config.RegistrationOpen, BuildVersion: "1.2.3", BuildCommit: "abc1234"}))
	admin := e.register("ada")
	bob := e.register("bob")

	settings := admin.expect(http.StatusOK, "GET", "/api/admin/settings", nil)
	if settings["version"] != "1.2.3" || settings["commit"] != "abc1234" {
		t.Fatalf("build info: %v %v", settings["version"], settings["commit"])
	}
	bob.expect(http.StatusForbidden, "GET", "/api/admin/settings", nil)
	if body := e.newClient().expect(http.StatusOK, "GET", "/api/healthz", nil); strings.Contains(fmt.Sprint(body), "1.2.3") {
		t.Fatalf("the health check must not show the version: %v", body)
	}
}

func TestServerSettingsPatchOverridesConfig(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withConfig(config.Config{RegistrationMode: config.RegistrationInvite}))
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

func TestUploadLimitSettingApplies(t *testing.T) {
	t.Parallel()
	f := newAttachmentFixture(t)
	admin, bob := f.owner, f.bob
	uploadPath := path("/api/cards/%s/attachments", f.cardID)
	oneAndAHalfMB := make([]byte, 3<<19)

	if mb := admin.expect(http.StatusOK, "GET", "/api/admin/settings", nil)["max_upload_mb"]; mb != float64(1) {
		t.Fatalf("initial limit should come from the config: %v", mb)
	}
	if status, _ := admin.upload(uploadPath, "big.bin", oneAndAHalfMB); status != http.StatusRequestEntityTooLarge {
		t.Fatalf("upload over the configured limit: %d, want 413", status)
	}
	admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"max_upload_mb": 2})
	admin.uploadOK(uploadPath, "fits.bin", oneAndAHalfMB)

	bob.expect(http.StatusForbidden, "PATCH", "/api/admin/settings", obj{"max_upload_mb": 100})
	for _, invalid := range []int{0, -5, 1025} {
		admin.expect(http.StatusBadRequest, "PATCH", "/api/admin/settings", obj{"max_upload_mb": invalid})
	}

	admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"max_upload_mb": 1})
	if status, _ := admin.upload(uploadPath, "big.bin", oneAndAHalfMB); status != http.StatusRequestEntityTooLarge {
		t.Errorf("upload over the new limit: %d, want 413", status)
	}

	admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"max_upload_mb": 1024})
	admin.uploadOK(uploadPath, "fits-again.bin", oneAndAHalfMB)
}

func TestTrelloAPIKeySettingOverridesConfig(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withConfig(config.Config{TrelloAPIKey: "env-key"}))
	admin := e.register("ada")

	if key := admin.expect(http.StatusOK, "GET", "/api/admin/settings", nil)["trello_api_key"]; key != "env-key" {
		t.Fatalf("initial key should come from the config: %v", key)
	}
	admin.expect(http.StatusBadRequest, "PATCH", "/api/admin/settings", obj{"trello_api_key": "a\"b"})
	patched := admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"trello_api_key": "  stored-key "})
	if patched["trello_api_key"] != "stored-key" {
		t.Fatalf("patched key: %v", patched["trello_api_key"])
	}
}
