package api_test

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/gentoomaniac/lanes/pkg/config"
)

func TestAdminOverviewCountsLoginsNotificationsAndDeliveriesByWindow(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withConfig(config.Config{RegistrationMode: config.RegistrationOpen, MaxUploadMB: 1}))
	ada := e.register("ada")
	bob := e.register("bob")
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}

	// Real logins: one success and two failures, one of them for an address that does not exist.
	e.login("ada")
	anonymous := e.newClient()
	anonymous.expect(http.StatusUnauthorized, "POST", "/api/auth/login", obj{"email": "ada@example.com", "password": "wrong-password"})
	anonymous.expect(http.StatusUnauthorized, "POST", "/api/auth/login", obj{"email": "nobody@example.com", "password": "wrong-password"})
	// Older rows for the windows, a failed provider login that counts and a failed link that
	// does not.
	exec(`INSERT INTO audit_log (actor_kind, kind, at, details) VALUES
		('person', 'auth.login', now() - interval '3 days', '{"method":"oidc"}'),
		('person', 'auth.login', now() - interval '10 days', '{}'),
		('anonymous', 'auth.login_failed', now() - interval '3 days', '{}'),
		('anonymous', 'auth.login_failed', now() - interval '10 days', '{}'),
		('anonymous', 'auth.oidc_failed', now(), '{"purpose":"login"}'),
		('anonymous', 'auth.oidc_failed', now(), '{"purpose":"link"}')`)

	// Three boards add bob, which notifies him; the rows are made new, 3 and 10 days old.
	for _, title := range []string{"One", "Two", "Three"} {
		board := id(ada.expect(http.StatusCreated, "POST", "/api/boards", obj{"title": title}))
		ada.expect(http.StatusCreated, "POST", "/api/boards/"+board+"/members", obj{"user_id": bob.id, "role": "editor"})
	}
	exec(`UPDATE notifications SET created_at = now() - interval '3 days' WHERE id = (SELECT min(id) FROM notifications)`)
	exec(`UPDATE notifications SET created_at = now() - interval '10 days' WHERE id = (SELECT max(id) FROM notifications)`)

	exec(`INSERT INTO notification_deliveries (user_id, channel, outcome, created_at) VALUES
		($1, 'push', 'sent', now()), ($1, 'push', 'sent', now() - interval '3 days'), ($1, 'push', 'sent', now() - interval '10 days'),
		($1, 'push', 'failed', now()), ($1, 'mail', 'sent', now() - interval '3 days'), ($1, 'mail', 'dropped', now()),
		($1, 'summary', 'sent', now()), ($1, 'summary', 'sent', now() - interval '3 days'), ($1, 'summary', 'failed', now())`, bob.id)

	overview := ada.expect(http.StatusOK, "GET", "/api/admin/overview", nil)
	window := func(day, week float64) map[string]any { return map[string]any{"last_24h": day, "last_7d": week} }
	want := map[string]any{
		"logins_succeeded":      window(1, 2),
		"logins_failed":         window(3, 4),
		"notifications_created": window(1, 2),
		"push":                  map[string]any{"sent": window(1, 2), "failed": window(1, 1), "dropped": window(0, 0)},
		"mail":                  map[string]any{"sent": window(0, 1), "failed": window(0, 0), "dropped": window(1, 1)},
		"summary":               map[string]any{"sent": window(1, 2), "failed": window(1, 1), "dropped": window(0, 0)},
	}
	for key, value := range want {
		if !reflect.DeepEqual(overview[key], value) {
			t.Errorf("%s: got %v, want %v", key, overview[key], value)
		}
	}
}

func TestAdminOverviewFailedLoginsKeepNothingTyped(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withConfig(config.Config{RegistrationMode: config.RegistrationOpen, MaxUploadMB: 1}))
	ada := e.register("ada")
	e.newClient().expect(http.StatusUnauthorized, "POST", "/api/auth/login", obj{"email": "typed-by-mistake@example.com", "password": "typed-secret-password"})

	var stored string
	err := e.pool.QueryRow(t.Context(), `SELECT coalesce(string_agg(l::text, ' '), '') FROM audit_log l WHERE kind = 'auth.login_failed'`).Scan(&stored)
	if err != nil {
		t.Fatal(err)
	}
	if stored == "" || strings.Contains(stored, "typed-by-mistake") || strings.Contains(stored, "typed-secret-password") {
		t.Errorf("failed login rows: %q", stored)
	}
	overview := ada.expect(http.StatusOK, "GET", "/api/admin/overview", nil)
	if got := overview["logins_failed"]; !reflect.DeepEqual(got, map[string]any{"last_24h": 1.0, "last_7d": 1.0}) {
		t.Errorf("logins_failed: %v", got)
	}
}
