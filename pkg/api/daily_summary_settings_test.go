package api_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestSummarySettingsStartAtTheDefaults(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	got := bob.expect(http.StatusOK, "GET", mailSettingsPath, nil)
	want := obj{
		"daily_summary": false, "daily_summary_hour": float64(7), "daily_summary_frequency": "daily",
		"daily_summary_weekday": float64(7), "daily_summary_time_zone": nil,
		"daily_summary_available": false, "daily_summary_zone_valid": true,
	}
	for key, value := range want {
		if got[key] != value {
			t.Errorf("%s = %v, want %v", key, got[key], value)
		}
	}
}

func TestSummaryScheduleIsValidated(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	for _, body := range []obj{
		{"daily_summary_hour": 24},
		{"daily_summary_hour": -1},
		{"daily_summary_weekday": 0},
		{"daily_summary_weekday": 8},
		{"daily_summary_frequency": "monthly"},
		{"daily_summary_frequency": ""},
	} {
		bob.expectStatus(http.StatusBadRequest, "PATCH", mailSettingsPath, body)
	}
	for _, zone := range []string{
		"", "+02:00", "UTC+2", "CET-1CEST", "Etc/GMT+5", "Etc/GMT-5", "posix/Europe/Berlin", "right/UTC",
		"Factory", "posixrules", "Mars/Olympus", "europe/berlin", "Europe/Berlin\x00", strings.Repeat("a", 65),
	} {
		bob.expectStatus(http.StatusBadRequest, "PATCH", mailSettingsPath, obj{"daily_summary_time_zone": zone})
	}
	if got := bob.expect(http.StatusOK, "GET", mailSettingsPath, nil); got["daily_summary_time_zone"] != nil || got["daily_summary_hour"] != float64(7) {
		t.Fatalf("a refused patch changed the settings: %v", got)
	}

	for _, zone := range []string{"Europe/Berlin", "UTC", "Etc/UTC", "Asia/Kathmandu", "Pacific/Apia"} {
		got := bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"daily_summary_time_zone": zone})
		if got["daily_summary_time_zone"] != zone {
			t.Errorf("zone %q stored as %v", zone, got["daily_summary_time_zone"])
		}
	}
	got := bob.expect(http.StatusOK, "PATCH", mailSettingsPath,
		obj{"daily_summary_hour": 23, "daily_summary_weekday": 1, "daily_summary_frequency": "weekly"})
	if got["daily_summary_hour"] != float64(23) || got["daily_summary_weekday"] != float64(1) || got["daily_summary_frequency"] != "weekly" {
		t.Fatalf("schedule: %v", got)
	}
}

func TestSummaryCannotBeTurnedOnYet(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	bob.expectStatus(http.StatusBadRequest, "PATCH", mailSettingsPath, obj{"daily_summary": true, "daily_summary_time_zone": "UTC"})
	bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"daily_summary": false})
	if len(m.smtp.Messages()) != 0 {
		t.Error("a refused switch mailed a confirmation")
	}
}

func TestStoredSummaryZoneThatIsNoLongerKnownIsReported(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	m.exec(`UPDATE users SET daily_summary_time_zone = 'Mars/Olympus' WHERE id = $1`, bob.id)
	if got := bob.expect(http.StatusOK, "GET", mailSettingsPath, nil); got["daily_summary_zone_valid"] != false {
		t.Fatalf("an unknown zone is valid: %v", got)
	}
	got := bob.expect(http.StatusOK, "PATCH", mailSettingsPath, obj{"daily_summary_time_zone": "Europe/Berlin"})
	if got["daily_summary_zone_valid"] != true {
		t.Fatalf("saving a valid zone did not end it: %v", got)
	}
}

func TestTokensMayTurnTheSummaryOffAndNothingElse(t *testing.T) {
	t.Parallel()
	m := newMailEnv(t)
	bob := m.register("bob")
	token := createToken(t, bob, "script", nil)
	for _, body := range []obj{
		{"daily_summary": true},
		{"daily_summary_hour": 8},
		{"daily_summary_frequency": "weekly"},
		{"daily_summary_weekday": 2},
		{"daily_summary_time_zone": "UTC"},
		{"daily_summary_boards": []string{}},
		{"daily_summary_all_boards": false},
		{"daily_summary_soon_days": 3},
		{"daily_summary": false, "daily_summary_hour": 8},
	} {
		if status, _ := m.withToken(token, "PATCH", mailSettingsPath, body); status != http.StatusForbidden {
			t.Errorf("PATCH %v: %d, want 403", body, status)
		}
	}
	if status, got := m.withToken(token, "PATCH", mailSettingsPath, obj{"daily_summary": false}); status != http.StatusOK || got["daily_summary"] != false {
		t.Errorf("a token turns the summary off: %d %v", status, got)
	}
}
