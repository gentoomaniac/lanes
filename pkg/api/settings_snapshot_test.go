package api_test

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/config"
)

const settingsSnapshotFile = "testdata/settings_snapshot.json"

// TestSettingsResponsesAndAuditEntriesStayAsRecorded pins what the settings endpoints answer and
// what the audit log keeps for every kind of setting, so that changing how settings are defined
// cannot change the API. UPDATE_SNAPSHOTS=1 rewrites the recorded file; read its diff.
func TestSettingsResponsesAndAuditEntriesStayAsRecorded(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withConfig(config.Config{RegistrationMode: config.RegistrationInvite, MaxUploadMB: 3, TrelloAPIKey: "env-key"}))
	admin := e.register("ada")
	const path = "/api/admin/settings"

	snapshot := obj{"initial": admin.expect(http.StatusOK, "GET", path, nil)}

	refused := obj{}
	for name, body := range map[string]obj{
		"registration_mode":    {"registration_mode": "everyone"},
		"max_upload_mb":        {"max_upload_mb": 0},
		"storage_limit_mb":     {"storage_limit_mb": -1},
		"link_preview_cache":   {"link_preview_cache_mb": 2000000},
		"link_preview_image":   {"link_preview_image_max_kb": 15},
		"automation_actions":   {"automation_actions_per_rule": 51},
		"automation_rules":     {"automation_rules_per_list": 11},
		"audit_retention_days": {"audit_retention_days": 100000},
		"default_color_theme":  {"default_color_theme": "no-such-theme"},
		"trello_api_key":       {"trello_api_key": "a\"b"},
		"smtp_host":            {"smtp_host": "mail/example.com"},
		"smtp_port":            {"smtp_port": 70000},
		"smtp_from_address":    {"smtp_from_address": "nobody"},
		"smtp_reply_to":        {"smtp_reply_to": "nobody"},
		"smtp_tls":             {"smtp_tls": "sometimes"},
		"public_url":           {"public_url": "ftp://lanes.example.com"},
		"oidc_issuer":          {"oidc_issuer": "id.example.com"},
		"oidc_name":            {"oidc_name": "a name that is much longer than the forty characters allowed"},
		"oidc_scopes":          {"oidc_scopes": "email"},
		"google_client_id":     {"google_client_id": "a\nb"},
		"github_client_secret": {"github_client_secret": "a\tb"},
	} {
		refused[name] = admin.expect(http.StatusBadRequest, "PATCH", path, body)
	}
	snapshot["refused"] = refused

	snapshot["patched"] = admin.expect(http.StatusOK, "PATCH", path, obj{
		"registration_mode": "open", "max_upload_mb": 7, "storage_limit_mb": 50, "trello_api_key": "  stored-key ",
		"link_previews_enabled": false, "link_preview_cache_mb": 64, "link_preview_image_max_kb": 256, "default_color_theme": "",
		"audit_retention_days": 30, "notification_mail_enabled": false, "automation_actions_per_rule": 12, "automation_rules_per_list": 3,
		"smtp_host": " mail.example.com ", "smtp_port": 2525, "smtp_username": "mailer", "smtp_password": "smtp-secret-value",
		"smtp_from_address": "lanes@example.com", "smtp_from_name": "Lanes", "smtp_reply_to": "admin@example.com", "smtp_tls": "tls", "public_url": "https://lanes.example.com/",
		"oidc_issuer": "https://id.example.com/", "oidc_client_id": "lanes", "oidc_client_secret": "oidc-secret-value",
		"oidc_name": "Our SSO", "oidc_scopes": "openid email", "oidc_rp_logout": true, "oidc_groups_claim": "groups",
		"google_client_id": "google-id", "google_client_secret": "google-secret-value",
		"github_client_id": "github-id", "github_client_secret": "github-secret-value",
	})
	snapshot["after_patch"] = admin.expect(http.StatusOK, "GET", path, nil)
	snapshot["unchanged_patch"] = admin.expect(http.StatusOK, "PATCH", path, obj{"max_upload_mb": 7, "smtp_password": "smtp-secret-value", "audit_retention_days": 31})
	snapshot["emptied"] = admin.expect(http.StatusOK, "PATCH", path, obj{"smtp_host": "", "oidc_client_secret": "", "github_client_id": ""})

	var audit []obj
	for _, row := range e.auditRows("setting.changed") {
		audit = append(audit, obj{"target": row.TargetID, "details": row.Details})
	}
	snapshot["audit"] = audit

	got, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	if os.Getenv("UPDATE_SNAPSHOTS") != "" {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(settingsSnapshotFile, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(settingsSnapshotFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("the settings API or its audit entries changed; compare with %s (UPDATE_SNAPSHOTS=1 rewrites it):\n%s", settingsSnapshotFile, got)
	}
}
