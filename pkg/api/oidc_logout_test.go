package api_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/config"
	"github.com/gentoomaniac/lanes/pkg/storage"
)

// sessionOIDCRow is a row of session_oidc as the tests read it.
type sessionOIDCRow struct {
	issuer, subject string
	sid, idToken    *string
}

func (e *oidcEnv) sessionOIDCRows(t *testing.T) []sessionOIDCRow {
	t.Helper()
	rows, err := e.pool.Query(t.Context(), `SELECT issuer, subject, sid, id_token FROM session_oidc ORDER BY subject`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var found []sessionOIDCRow
	for rows.Next() {
		var row sessionOIDCRow
		if err := rows.Scan(&row.issuer, &row.subject, &row.sid, &row.idToken); err != nil {
			t.Fatal(err)
		}
		found = append(found, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return found
}

// switchOnRPLogout lets the admin turn on the sign-out at the provider.
func (e *oidcEnv) switchOnRPLogout(t *testing.T, admin *client) {
	t.Helper()
	admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"oidc_rp_logout": true})
}

// logOut logs the client out and returns the status and the end_session_url of the answer
// ("" for the 204); the session must be gone either way.
func logOut(t *testing.T, b *client) (status int, endSessionURL string) {
	t.Helper()
	var answer struct {
		EndSessionURL string `json:"end_session_url"`
	}
	status, _ = b.send("POST", "/api/auth/logout", nil, true, &answer)
	b.expectStatus(http.StatusUnauthorized, "GET", "/api/me", nil)
	return status, answer.EndSessionURL
}

func TestOIDCLogoutSignsOutAtTheProvider(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	e.idp.endSessionEndpoint = e.idp.server.URL + "/logout?ui_locales=en"
	admin := e.register("admin")
	e.switchOnRPLogout(t, admin)

	b := e.browser()
	e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{claims: map[string]any{"sid": "provider-session-1"}}))
	rows := e.sessionOIDCRows(t)
	if len(rows) != 1 || rows[0].issuer != e.idp.server.URL || rows[0].subject != "subject-1" || rows[0].sid == nil || *rows[0].sid != "provider-session-1" || rows[0].idToken == nil {
		t.Fatalf("the login of the session: %+v", rows)
	}

	status, endSessionURL := logOut(t, b)
	if status != http.StatusOK {
		t.Fatalf("logout answered %d", status)
	}
	target, err := url.Parse(endSessionURL)
	if err != nil {
		t.Fatal(err)
	}
	query := target.Query()
	if target.Scheme+"://"+target.Host+target.Path != e.idp.server.URL+"/logout" || query.Get("ui_locales") != "en" ||
		query.Get("id_token_hint") != *rows[0].idToken || query.Get("client_id") != fakeClientID ||
		query.Get("post_logout_redirect_uri") != "http://lanes.test/login" {
		t.Fatalf("end session address %q", endSessionURL)
	}
	if left := e.sessionOIDCRows(t); len(left) != 0 {
		t.Fatalf("the login outlived its session: %+v", left)
	}
}

func TestOIDCLogoutStaysAtLanesWithoutAnythingToSignOutOf(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	e.idp.endSessionEndpoint = e.idp.server.URL + "/logout"
	admin := e.register("admin")

	// The switch is off: nothing is stored and the logout stays at Lanes.
	b := e.browser()
	e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{}))
	if rows := e.sessionOIDCRows(t); len(rows) != 0 {
		t.Fatalf("stored while the switch is off: %+v", rows)
	}
	if status, _ := logOut(t, b); status != http.StatusNoContent {
		t.Fatalf("logout with the switch off answered %d", status)
	}

	e.switchOnRPLogout(t, admin)

	// A session made by password has no login at the provider.
	if status, _ := logOut(t, admin); status != http.StatusNoContent {
		t.Fatalf("logout of a password session answered %d", status)
	}

	// The provider the session came from is no longer the configured one.
	b = e.browser()
	e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{}))
	if _, err := e.pool.Exec(t.Context(), `UPDATE session_oidc SET issuer = 'https://old.example'`); err != nil {
		t.Fatal(err)
	}
	if status, _ := logOut(t, b); status != http.StatusNoContent {
		t.Fatalf("logout after an issuer change answered %d", status)
	}
}

func TestOIDCLogoutStaysAtLanesWhenTheProviderHasNoEndSessionEndpoint(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	admin := e.register("admin")
	e.switchOnRPLogout(t, admin)

	b := e.browser()
	e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{}))
	if status, _ := logOut(t, b); status != http.StatusNoContent {
		t.Fatalf("logout answered %d", status)
	}
}

func TestOIDCLogoutOfATokenTooBigToKeepGoesWithoutAHint(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	e.idp.endSessionEndpoint = e.idp.server.URL + "/logout"
	admin := e.register("admin")
	e.switchOnRPLogout(t, admin)

	b := e.browser()
	e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{claims: map[string]any{"padding": strings.Repeat("x", 9<<10)}}))
	if rows := e.sessionOIDCRows(t); len(rows) != 1 || rows[0].idToken != nil {
		t.Fatalf("the login of the session: %+v", rows)
	}
	status, endSessionURL := logOut(t, b)
	if status != http.StatusOK || strings.Contains(endSessionURL, "id_token_hint") || !strings.Contains(endSessionURL, "client_id="+fakeClientID) {
		t.Fatalf("logout answered %d %q", status, endSessionURL)
	}
}

func TestOIDCReauthenticationRefreshesTheLoginOfItsSession(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	admin := e.register("admin")
	e.switchOnRPLogout(t, admin)

	b := e.browser()
	e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{claims: map[string]any{"sid": "provider-session-1"}}))
	before := e.sessionOIDCRows(t)

	e.endSudo()
	authURL, _ := e.startBound(t, b, "/api/me/sudo/oidc")
	e.callback(t, b, e.authorize(t, b, authURL, loginOptions{claims: map[string]any{"sid": "provider-session-2"}}))
	after := e.sessionOIDCRows(t)
	if len(after) != 1 || after[0].sid == nil || *after[0].sid != "provider-session-2" || after[0].idToken == nil || *after[0].idToken == *before[0].idToken {
		t.Fatalf("the login of the session before %+v and after %+v", before, after)
	}
}

func TestOIDCSwitchingTheLogoutOffForgetsTheStoredIDTokens(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	admin := e.register("admin")
	e.switchOnRPLogout(t, admin)
	if got := admin.expect(http.StatusOK, "GET", "/api/admin/settings", nil); got["oidc_rp_logout"] != true || got["oidc_post_logout_url"] != "http://lanes.test/login" {
		t.Fatalf("settings: %v %v", got["oidc_rp_logout"], got["oidc_post_logout_url"])
	}

	b := e.browser()
	e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{}))
	admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"oidc_rp_logout": false})
	rows := e.sessionOIDCRows(t)
	if len(rows) != 1 || rows[0].idToken != nil {
		t.Fatalf("the login of the session: %+v", rows)
	}
}

func TestOIDCLogoutSwitchFixedByTheEnvironmentCannotBeChanged(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t, func(s *envSetup) { s.cfg.OIDCRPLogout = "true" })
	e.idp.endSessionEndpoint = e.idp.server.URL + "/logout"
	admin := e.register("admin")
	admin.expectStatus(http.StatusBadRequest, "PATCH", "/api/admin/settings", obj{"oidc_rp_logout": false})

	b := e.browser()
	e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{}))
	if status, _ := logOut(t, b); status != http.StatusOK {
		t.Fatalf("logout answered %d", status)
	}
}

func TestOIDCSwitchingTheLogoutOffDoesNotWaitForARowThatIsBeingDeleted(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	admin := e.register("admin")
	e.switchOnRPLogout(t, admin)
	b := e.browser()
	e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{}))

	// A login that deletes the expired sessions holds their login rows like this until it commits,
	// and it then waits for the provider lock that the settings change holds.
	tx, err := e.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context()) //nolint:errcheck // no-op after commit
	if _, err := tx.Exec(t.Context(), `SELECT 1 FROM session_oidc FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"oidc_rp_logout": false})
	if rows := e.sessionOIDCRows(t); len(rows) != 1 || rows[0].idToken == nil {
		t.Fatalf("the locked row was not skipped: %+v", rows)
	}

	// Once nobody holds the row, the next sweep (here: the start of a server) erases the token.
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.startAnotherServer(t.Context(), t, config.Config{})
	if rows := e.sessionOIDCRows(t); len(rows) != 1 || rows[0].idToken != nil {
		t.Fatalf("the skipped row was not erased: %+v", rows)
	}
}

// startAnotherServer starts a second server on the same database, as a restart or another
// instance would; its start reconciles the stored ID tokens with the setting.
func (e *oidcEnv) startAnotherServer(ctx context.Context, t *testing.T, cfg config.Config) {
	t.Helper()
	store, err := storage.NewFilesystem(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	api.NewWithOptions(ctx, e.pool, cfg, store, api.Options{NoWorkers: true})
}

func TestOIDCAnIDTokenOfAnOlderEpochIsNeverUsed(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	e.idp.endSessionEndpoint = e.idp.server.URL + "/logout"
	admin := e.register("admin")
	e.switchOnRPLogout(t, admin)
	b := e.browser()
	e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{}))

	// The switch is turned off and on again while something holds the row, so the token is not erased.
	tx, err := e.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context()) //nolint:errcheck // no-op after commit
	if _, err := tx.Exec(t.Context(), `SELECT 1 FROM session_oidc FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"oidc_rp_logout": false})
	e.switchOnRPLogout(t, admin)
	if rows := e.sessionOIDCRows(t); len(rows) != 1 || rows[0].idToken == nil {
		t.Fatalf("the locked row was not skipped: %+v", rows)
	}

	// The logout deletes the row with its session, so whatever held it lets go first.
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	status, endSessionURL := logOut(t, b)
	if status != http.StatusOK || strings.Contains(endSessionURL, "id_token_hint") {
		t.Fatalf("logout answered %d %q", status, endSessionURL)
	}
}

func TestOIDCARestartNeverUsesATokenStoredBeforeIt(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	e.idp.endSessionEndpoint = e.idp.server.URL + "/logout"
	admin := e.register("admin")
	e.switchOnRPLogout(t, admin)
	old := e.browser()
	e.expectSignedIn(t, old, e.signIn(t, old, loginOptions{}))

	// A start that was meant to switch the sign-out off fails to reconcile and stops again, then a
	// start with the sign-out on follows: it cannot know about the first one.
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	e.startAnotherServer(gone, t, config.Config{OIDCRPLogout: "false"})
	e.startAnotherServer(t.Context(), t, config.Config{OIDCRPLogout: "true"})

	status, endSessionURL := logOut(t, old)
	if status != http.StatusOK || strings.Contains(endSessionURL, "id_token_hint") {
		t.Fatalf("logout of a session from before the restart answered %d %q", status, endSessionURL)
	}
	fresh := e.browser()
	e.expectSignedIn(t, fresh, e.signIn(t, fresh, loginOptions{}))
	if status, endSessionURL := logOut(t, fresh); status != http.StatusOK || !strings.Contains(endSessionURL, "id_token_hint=") {
		t.Fatalf("logout of a session from after the restart answered %d %q", status, endSessionURL)
	}
}

func TestOIDCStartingWithTheLogoutSwitchedOffByTheEnvironmentForgetsTheStoredIDTokens(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	admin := e.register("admin")
	e.switchOnRPLogout(t, admin)
	b := e.browser()
	e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{}))
	if rows := e.sessionOIDCRows(t); len(rows) != 1 || rows[0].idToken == nil {
		t.Fatalf("the login of the session: %+v", rows)
	}

	// The next start of the server finds the environment switching the setting off.
	e.startAnotherServer(t.Context(), t, config.Config{OIDCRPLogout: "false"})
	if rows := e.sessionOIDCRows(t); len(rows) != 1 || rows[0].idToken != nil {
		t.Fatalf("the login of the session: %+v", rows)
	}
}

func TestOIDCLogoutUsesTheLoginAReauthenticationJustStored(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	e.idp.endSessionEndpoint = e.idp.server.URL + "/logout"
	admin := e.register("admin")
	e.switchOnRPLogout(t, admin)
	b := e.browser()
	e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{}))

	// A re-authentication that holds the session row and has stored its new token, not committed yet.
	tx, err := e.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context()) //nolint:errcheck // no-op after commit
	if _, err := tx.Exec(t.Context(), `SELECT 1 FROM sessions WHERE id IN (SELECT session_id FROM session_oidc) FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), `UPDATE session_oidc SET id_token = 'fresh-token'`); err != nil {
		t.Fatal(err)
	}

	type answer struct {
		status int
		url    string
	}
	done := make(chan answer, 1)
	go func() {
		status, endSessionURL := logOut(t, b)
		done <- answer{status, endSessionURL}
	}()
	// The logout waits for the session row, which shows as a lock wait in the database.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var waiting int
		if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the logout did not wait for the session row")
		}
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := <-done
	if got.status != http.StatusOK || !strings.Contains(got.url, "id_token_hint=fresh-token") {
		t.Fatalf("logout answered %d %q", got.status, got.url)
	}
}

func TestOIDCLogoutLeavesOutATokenThatASwitchMadeUnusableAfterTheLogoutCommitted(t *testing.T) {
	t.Parallel()
	var admin *client
	var e *oidcEnv
	switchOffAndOn := func() {
		admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"oidc_rp_logout": false})
		e.switchOnRPLogout(t, admin)
	}
	hook := func() {}
	e = newOIDCEnv(t, withOptions(func(o *api.Options) { o.AfterLogoutCommit = func() { hook() } }))
	e.idp.endSessionEndpoint = e.idp.server.URL + "/logout"
	admin = e.register("admin")
	e.switchOnRPLogout(t, admin)
	b := e.browser()
	e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{}))

	hook = switchOffAndOn
	status, endSessionURL := logOut(t, b)
	if status != http.StatusOK || strings.Contains(endSessionURL, "id_token_hint") || !strings.Contains(endSessionURL, "client_id=") {
		t.Fatalf("logout answered %d %q", status, endSessionURL)
	}
}
