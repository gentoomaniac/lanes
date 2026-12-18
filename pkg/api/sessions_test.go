package api_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/config"
)

// sessionRow is what a session stores about where it started.
type sessionRow struct{ device, ip, method string }

// sessionsOf returns the stored origin of the user's sessions, oldest first.
func (e *env) sessionsOf(userID string) []sessionRow {
	e.t.Helper()
	rows, err := e.pool.Query(e.t.Context(),
		`SELECT device, created_ip, auth_method FROM sessions WHERE user_id = $1 ORDER BY created_at, token_hash`, userID)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var sessions []sessionRow
	for rows.Next() {
		var row sessionRow
		if err := rows.Scan(&row.device, &row.ip, &row.method); err != nil {
			e.t.Fatal(err)
		}
		sessions = append(sessions, row)
	}
	if err := rows.Err(); err != nil {
		e.t.Fatal(err)
	}
	return sessions
}

// userAgentTransport sends a User-Agent with the requests that the provider helpers make
// through the client's http.Client directly, which skip client.userAgent.
type userAgentTransport struct{ userAgent string }

func (t userAgentTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("User-Agent", t.userAgent)
	return http.DefaultTransport.RoundTrip(r)
}

func TestSignUpAndPasswordLoginStoreDeviceAddressAndMethod(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	signUp := e.newClient()
	signUp.userAgent = firefoxOnLinux
	user := signUp.expect(http.StatusCreated, "POST", "/api/auth/register",
		obj{"email": "ada@example.com", "name": "ada", "password": "password-ada"})
	userID := strOf(t, user, "id")

	login := e.newClient()
	login.userAgent = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 Safari/604.1"
	login.expect(http.StatusOK, "POST", "/api/auth/login", obj{"email": "ada@example.com", "password": "password-ada"})

	got := e.sessionsOf(userID)
	if len(got) != 2 || got[0].device != "Firefox on Linux" || got[0].method != "password" || got[1].device != "Safari on iPhone" || got[1].method != "password" {
		t.Fatalf("sessions: %+v", got)
	}
	if got[0].ip == "" || got[1].ip == "" {
		t.Errorf("addresses are empty: %+v", got)
	}
	for _, row := range got {
		if row.device == signUp.userAgent || row.device == login.userAgent {
			t.Errorf("the raw User-Agent is stored: %+v", row)
		}
	}
}

// A sign-up and its first session are one transaction: when the session cannot be stored, the
// account is not either, so the account never exists without a session.
func TestSignUpStoresTheAccountAndItsFirstSessionTogether(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if _, err := e.pool.Exec(t.Context(), `
		CREATE FUNCTION refuse_session() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no sessions'; END $$;
		CREATE TRIGGER refuse_session BEFORE INSERT ON sessions FOR EACH ROW EXECUTE FUNCTION refuse_session()`); err != nil {
		t.Fatal(err)
	}
	c := e.newClient()
	body := obj{"email": "ada@example.com", "name": "ada", "password": "password-ada"}
	if status := c.do("POST", "/api/auth/register", body, nil); status != http.StatusInternalServerError {
		t.Fatalf("sign-up with a failing session: status %d", status)
	}
	var accounts int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM users`).Scan(&accounts); err != nil || accounts != 0 {
		t.Fatalf("%d accounts after the failed sign-up (%v), want none", accounts, err)
	}

	if _, err := e.pool.Exec(t.Context(), `DROP TRIGGER refuse_session ON sessions`); err != nil {
		t.Fatal(err)
	}
	user := c.expect(http.StatusCreated, "POST", "/api/auth/register", body)
	c.expect(http.StatusOK, "GET", "/api/me", nil)
	if sessions := e.sessionsOf(strOf(t, user, "id")); len(sessions) != 1 {
		t.Fatalf("sessions after sign-up: %+v", sessions)
	}
}

func TestProviderLoginsStoreTheProviderAsMethod(t *testing.T) {
	t.Parallel()
	cases := map[string]func(t *testing.T) *oidcEnv{
		"oidc":   func(t *testing.T) *oidcEnv { return newOIDCEnv(t) },
		"google": func(t *testing.T) *oidcEnv { return newGoogleEnv(t, config.Config{}) },
		"github": func(t *testing.T) *oidcEnv { return newGitHubEnv(t, config.Config{}) },
	}
	for provider, start := range cases {
		t.Run(provider, func(t *testing.T) {
			t.Parallel()
			e := start(t)
			e.register("admin")
			b := e.browser()
			b.http.Transport = userAgentTransport{firefoxOnLinux}
			me := e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{}))

			got := e.sessionsOf(strOf(t, me, "id"))
			if len(got) != 1 || got[0].method != provider || got[0].device != "Firefox on Linux" || got[0].ip == "" {
				t.Fatalf("sessions: %+v", got)
			}
		})
	}
}

// lastUsed is when the user's one session was last written as used.
func (e *env) lastUsed(userID string) (usedAt *time.Time, ip string) {
	e.t.Helper()
	err := e.pool.QueryRow(e.t.Context(), `SELECT last_used_at, last_ip FROM sessions WHERE user_id = $1`, userID).Scan(&usedAt, &ip)
	if err != nil {
		e.t.Fatal(err)
	}
	return usedAt, ip
}

func TestSessionLastUsedIsWrittenOncePerIntervalAndSession(t *testing.T) {
	t.Parallel()
	clock := &fakeClock{now: time.Now().Truncate(time.Second)}
	e := newEnv(t, withOptions(func(o *api.Options) { o.Now = clock.Now }))
	ada := e.register("ada") // its sudo request is the first touch
	start := clock.Now()

	assertLastUsed := func(want time.Time, why string) {
		t.Helper()
		got, ip := e.lastUsed(ada.id)
		if got == nil || !got.Equal(want) || ip == "" {
			t.Fatalf("%s: last_used_at = %v, last_ip = %q, want %v", why, got, ip, want)
		}
	}
	assertLastUsed(start, "first request")

	clock.advance(time.Minute)
	ada.expect(http.StatusOK, "GET", "/api/me", nil)
	assertLastUsed(start, "a request within the interval")

	// A sudo rotation changes the secret, not the session: the key is the session id.
	ada.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": ada.password})
	ada.expect(http.StatusOK, "GET", "/api/me", nil)
	assertLastUsed(start, "a rotation of the secret")

	clock.advance(5 * time.Minute)
	ada.expect(http.StatusOK, "GET", "/api/me", nil)
	assertLastUsed(clock.Now(), "a request after the interval")
}

func TestSessionTouchDoesNotWaitForALockedSession(t *testing.T) {
	t.Parallel()
	clock := &fakeClock{now: time.Now().Truncate(time.Second)}
	e := newEnv(t, withOptions(func(o *api.Options) { o.Now = clock.Now }))
	ada := e.register("ada")
	start := clock.Now()

	holder, err := e.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback(t.Context()) //nolint:errcheck // no-op after commit
	if _, err := holder.Exec(t.Context(), `SELECT 1 FROM sessions WHERE user_id = $1 FOR UPDATE`, ada.id); err != nil {
		t.Fatal(err)
	}
	clock.advance(10 * time.Minute)
	ada.http.Timeout = 10 * time.Second
	ada.expect(http.StatusOK, "GET", "/api/me", nil)
	if got, _ := e.lastUsed(ada.id); got == nil || !got.Equal(start) {
		t.Fatalf("the touch of a locked session wrote last_used_at = %v, want it skipped (%v)", got, start)
	}
}

func TestAnAPITokenDoesNotTouchASession(t *testing.T) {
	t.Parallel()
	clock := &fakeClock{now: time.Now().Truncate(time.Second)}
	e := newEnv(t, withOptions(func(o *api.Options) { o.Now = clock.Now }))
	ada := e.register("ada")
	token := createToken(t, ada, "ci", nil)
	start := clock.Now()
	clock.advance(time.Hour)

	if status, _ := e.withToken(token, "GET", "/api/me", nil); status != http.StatusOK {
		t.Fatalf("token request: status %d", status)
	}
	if got, _ := e.lastUsed(ada.id); got == nil || !got.Equal(start) {
		t.Fatalf("a token request wrote the session's last_used_at: %v, want %v", got, start)
	}
}
