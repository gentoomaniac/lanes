package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/config"
)

func TestAdminOverviewIsForInstanceAdmins(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withConfig(config.Config{RegistrationMode: config.RegistrationOpen, MaxUploadMB: 1, BuildVersion: "1.2.3", BuildCommit: "abc1234"}))
	ada := e.register("ada")
	bob := e.register("bob")
	e.register("eve")
	if _, err := e.pool.Exec(t.Context(), `UPDATE users SET deactivated = true WHERE email = 'eve@example.com'`); err != nil {
		t.Fatal(err)
	}
	ada.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": "Plan"})
	// Bots are users rows but not people: neither an active nor a disabled one is counted.
	ada.expect(http.StatusCreated, "POST", "/api/bots", obj{"name": "Triage"})
	sorter := id(ada.expect(http.StatusCreated, "POST", "/api/bots", obj{"name": "Sorter"}))
	ada.expect(http.StatusOK, "PATCH", "/api/bots/"+sorter, obj{"disabled": true})

	bob.expect(http.StatusForbidden, "GET", "/api/admin/overview", nil)
	e.newClient().expect(http.StatusUnauthorized, "GET", "/api/admin/overview", nil)

	overview := ada.expect(http.StatusOK, "GET", "/api/admin/overview", nil)
	want := obj{"active_users": 2.0, "deactivated_users": 1.0, "boards": 1.0, "cards": 0.0, "file_bytes": 0.0, "version": "1.2.3", "commit": "abc1234"}
	for key, value := range want {
		if overview[key] != value {
			t.Errorf("%s: got %v, want %v", key, overview[key], value)
		}
	}
	if size, _ := overview["database_bytes"].(float64); size <= 0 {
		t.Errorf("database_bytes: %v", overview["database_bytes"])
	}
	if _, ok := overview["uptime_seconds"].(float64); !ok {
		t.Errorf("uptime_seconds: %v", overview["uptime_seconds"])
	}
}

func TestAdminOverviewCountsPeopleSeenInTheWindows(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withConfig(config.Config{RegistrationMode: config.RegistrationOpen, MaxUploadMB: 1, MetricsToken: "s3cret"}))
	ada := e.register("ada")
	for _, name := range []string{"bob", "carol", "dave", "eve"} {
		e.register(name)
	}
	ada.expect(http.StatusCreated, "POST", "/api/bots", obj{"name": "Triage"})
	// ada is seen just now; bob 10 days ago; carol 40 days ago; dave never; eve and the bot are
	// recent but do not count (deactivated, not a person).
	_, err := e.pool.Exec(t.Context(), `
		UPDATE users SET deactivated = (email = 'eve@example.com'), last_active_at = CASE
			WHEN is_bot OR email IN ('ada@example.com', 'eve@example.com') THEN now()
			WHEN email = 'bob@example.com' THEN now() - interval '10 days'
			WHEN email = 'carol@example.com' THEN now() - interval '40 days'
		END`)
	if err != nil {
		t.Fatal(err)
	}

	overview := ada.expect(http.StatusOK, "GET", "/api/admin/overview", nil)
	if overview["users_seen_7d"] != 1.0 || overview["users_seen_30d"] != 2.0 {
		t.Errorf("seen in 7 / 30 days: %v / %v, want 1 / 2", overview["users_seen_7d"], overview["users_seen_30d"])
	}

	_, body := scrape(t, e, "Bearer s3cret")
	for _, series := range []string{`lanes_users_seen{window="7d"} 1`, `lanes_users_seen{window="30d"} 2`} {
		if !strings.Contains(body, series) {
			t.Errorf("no %q in the exposition", series)
		}
	}
}
