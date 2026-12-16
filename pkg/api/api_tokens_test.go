package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// createToken makes a token for the client's user and returns its secret.
func createToken(t *testing.T, c *client, name string, expiresInDays any) string {
	t.Helper()
	return strOf(t, c.expect(http.StatusCreated, "POST", "/api/me/tokens",
		obj{"name": name, "expires_in_days": expiresInDays}), "token")
}

// withToken sends a request that authenticates with the bearer token only: no cookies, no CSRF
// header. It returns the status and decoded body.
func (e *env) withToken(token, method, path string, body any) (int, obj) {
	e.t.Helper()
	return e.withTokenAndClient(e.newClient(), token, method, path, body)
}

// withTokenAndClient is withToken for a client that also sends its cookies.
func (e *env) withTokenAndClient(c *client, token, method, path string, body any) (int, obj) {
	e.t.Helper()
	var payload bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&payload).Encode(body); err != nil {
			e.t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, e.url+path, &payload)
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.http.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out obj
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestTokenAuthenticatesAsItsUser(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	token := createToken(t, ada, "ci", nil)
	if !strings.HasPrefix(token, "lanes_") {
		t.Fatalf("token format: %q", token)
	}

	status, me := e.withToken(token, "GET", "/api/me", nil)
	if status != http.StatusOK || me["id"] != ada.id {
		t.Fatalf("GET /api/me with token: %d %v", status, me)
	}
	// Mutations need no CSRF header with a token...
	status, board := e.withToken(token, "POST", "/api/boards", obj{"title": "From a token"})
	if status != http.StatusCreated {
		t.Fatalf("POST /api/boards with token: %d %v", status, board)
	}
	// ...but a cookie session still needs it.
	if status, _ := ada.send("POST", "/api/boards", obj{"title": "x"}, false, nil); status != http.StatusForbidden {
		t.Fatalf("cookie without CSRF header: %d", status)
	}
}

func TestBearerTokenWinsOverCookies(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	bob := e.register("bob")
	adaToken := createToken(t, ada, "ada's", nil)

	// Bob's cookies plus Ada's token: the request is Ada's.
	_, me := e.withTokenAndClient(bob, adaToken, "GET", "/api/me", nil)
	if me["id"] != ada.id {
		t.Fatalf("cookie and token: %v", me)
	}
	// A bad token is no fallback to the cookie.
	if status, _ := e.withTokenAndClient(bob, "lanes_nope", "GET", "/api/me", nil); status != http.StatusUnauthorized {
		t.Fatalf("bad token with a valid cookie: %d", status)
	}
	for _, header := range []string{"not-ours", "Bearer", "Bearer ", "Bearer lanes_", "Basic abc", "Bearer " + adaToken + ", Bearer " + adaToken} {
		req, _ := http.NewRequest("GET", e.url+"/api/me", nil)
		req.Header.Set("Authorization", header)
		resp, err := bob.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("Authorization %q with a valid cookie: %d, want 401", header, resp.StatusCode)
		}
	}
	req, _ := http.NewRequest("GET", e.url+"/api/me", nil)
	req.Header.Add("Authorization", "Bearer "+adaToken)
	req.Header.Add("Authorization", "Bearer "+adaToken)
	if resp, err := bob.http.Do(req); err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("two Authorization headers: %v %v", resp, err)
	}
}

func TestRevokedExpiredAndDeactivatedTokensAreRejected(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("admin")
	bob := e.register("bob")

	revoked := createToken(t, bob, "revoked", nil)
	list := bob.expectList(http.StatusOK, "GET", "/api/me/tokens", nil)
	bob.expectStatus(http.StatusNoContent, "DELETE", "/api/me/tokens/"+id(list[0]), nil)
	if status, _ := e.withToken(revoked, "GET", "/api/me", nil); status != http.StatusUnauthorized {
		t.Fatalf("revoked token: %d", status)
	}
	bob.expectStatus(http.StatusNotFound, "DELETE", "/api/me/tokens/"+id(list[0]), nil)

	expired := createToken(t, bob, "expired", 30)
	if _, err := e.pool.Exec(context.Background(), `UPDATE api_tokens SET expires_at = now() - interval '1 second' WHERE name = 'expired'`); err != nil {
		t.Fatal(err)
	}
	if status, _ := e.withToken(expired, "GET", "/api/me", nil); status != http.StatusUnauthorized {
		t.Fatalf("expired token: %d", status)
	}

	live := createToken(t, bob, "live", nil)
	admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+bob.id, obj{"deactivated": true})
	if status, _ := e.withToken(live, "GET", "/api/me", nil); status != http.StatusUnauthorized {
		t.Fatalf("token of a deactivated user: %d", status)
	}
	admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+bob.id, obj{"deactivated": false})
	if status, _ := e.withToken(live, "GET", "/api/me", nil); status != http.StatusUnauthorized {
		t.Fatalf("token must stay dead after reactivation: %d", status)
	}
}

func TestPasswordResetRevokesTokens(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("admin")
	bob := e.register("bob")
	token := createToken(t, bob, "ci", nil)
	admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+bob.id, obj{"password": "reset-password"})
	if status, _ := e.withToken(token, "GET", "/api/me", nil); status != http.StatusUnauthorized {
		t.Fatalf("token after a password reset: %d", status)
	}
}

func TestNoTokenCanBeCreatedAfterAPasswordReset(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("admin")
	bob := e.register("bob")
	admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+bob.id, obj{"password": "reset-password"})
	bob.expect(http.StatusUnauthorized, "POST", "/api/me/tokens", obj{"name": "late"})
}

func TestTokensCannotManageAccountSecurity(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.register("admin")
	token := createToken(t, admin, "admin's", nil)
	tokenID := id(admin.expectList(http.StatusOK, "GET", "/api/me/tokens", nil)[0])

	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/api/me/tokens", nil},
		{"POST", "/api/me/tokens", obj{"name": "more"}},
		{"DELETE", "/api/me/tokens/" + tokenID, nil},
		{"PATCH", "/api/me", obj{"password": "another-password", "current_password": "password-admin"}},
		{"GET", "/api/admin/users", nil},
		{"PATCH", "/api/admin/settings", obj{}},
		{"POST", "/api/auth/logout", nil},
	} {
		if status, _ := e.withToken(token, tc.method, tc.path, tc.body); status != http.StatusForbidden {
			t.Errorf("%s %s with token: %d, want 403", tc.method, tc.path, status)
		}
	}
	// A token has no instance admin rights anywhere, also outside /api/admin.
	if status, _ := e.withToken(token, "POST", "/api/link-types", obj{"outward_name": "global"}); status != http.StatusForbidden {
		t.Errorf("global link type with an admin's token: %d, want 403", status)
	}
	if _, me := e.withToken(token, "GET", "/api/me", nil); me["is_admin"] != false {
		t.Errorf("token user must not be admin: %v", me)
	}
	// The same calls with the session keep working.
	admin.expectList(http.StatusOK, "GET", "/api/admin/users", nil)
	if len(admin.expectList(http.StatusOK, "GET", "/api/me/tokens", nil)) != 1 {
		t.Fatal("the token must still exist")
	}
}

func TestTokenLastUsedIsWrittenOncePerMinute(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	token := createToken(t, ada, "ci", nil)
	lastUsed := func() time.Time {
		var at *time.Time
		if err := e.pool.QueryRow(context.Background(), `SELECT last_used_at FROM api_tokens`).Scan(&at); err != nil {
			t.Fatal(err)
		}
		if at == nil {
			return time.Time{}
		}
		return *at
	}
	if !lastUsed().IsZero() {
		t.Fatal("a new token has not been used")
	}
	e.withToken(token, "GET", "/api/me", nil)
	first := lastUsed()
	if first.IsZero() {
		t.Fatal("the first use must be recorded")
	}
	e.withToken(token, "GET", "/api/me", nil)
	if !lastUsed().Equal(first) {
		t.Fatal("a second use within a minute must not write again")
	}
	if _, err := e.pool.Exec(context.Background(), `UPDATE api_tokens SET last_used_at = now() - interval '2 minutes'`); err != nil {
		t.Fatal(err)
	}
	e.withToken(token, "GET", "/api/me", nil)
	if !lastUsed().After(first.Add(-time.Minute)) {
		t.Fatal("a use after a minute must be recorded")
	}
}

func TestTokenRateLimit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	token := createToken(t, ada, "ci", nil)
	other := createToken(t, ada, "other", nil)
	c := e.newClient()
	var last *http.Response
	for range 601 {
		req, _ := http.NewRequest("GET", e.url+"/api/me", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := c.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		last = resp
	}
	if last.StatusCode != http.StatusTooManyRequests || last.Header.Get("Retry-After") == "" {
		t.Fatalf("request 601: %d, Retry-After %q", last.StatusCode, last.Header.Get("Retry-After"))
	}
	if status, _ := e.withToken(other, "GET", "/api/me", nil); status != http.StatusOK {
		t.Fatalf("another token must have its own budget: %d", status)
	}
}

func TestTokenSecretIsShownOnceAndStoredHashed(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	created := ada.expect(http.StatusCreated, "POST", "/api/me/tokens", obj{"name": " ci ", "expires_in_days": 30})
	secret := strOf(t, created, "token")
	if created["name"] != "ci" || created["prefix"] != secret[:10] || created["expires_at"] == nil {
		t.Fatalf("created token: %v", created)
	}

	for _, listed := range ada.expectList(http.StatusOK, "GET", "/api/me/tokens", nil) {
		if _, hasSecret := listed["token"]; hasSecret {
			t.Fatalf("the list must not reveal the secret: %v", listed)
		}
	}
	var rowsWithSecret int
	err := e.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM api_tokens WHERE position($1 in name || prefix) > 0`, secret).Scan(&rowsWithSecret)
	if err != nil || rowsWithSecret != 0 {
		t.Fatalf("secret stored in clear: %d rows (err %v)", rowsWithSecret, err)
	}
	var hashMatches bool
	err = e.pool.QueryRow(context.Background(),
		`SELECT token_hash = sha256(convert_to($1, 'UTF8')) FROM api_tokens`, secret).Scan(&hashMatches)
	if err != nil || !hashMatches {
		t.Fatalf("token_hash must be the SHA-256 of the secret (err %v)", err)
	}
}

func TestTokenValidationAndCap(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	ada.expect(http.StatusBadRequest, "POST", "/api/me/tokens", obj{"name": "  "})
	ada.expect(http.StatusBadRequest, "POST", "/api/me/tokens", obj{"name": "x", "expires_in_days": 0})
	ada.expect(http.StatusBadRequest, "POST", "/api/me/tokens", obj{"name": "x", "expires_in_days": 100000})
	for range 50 {
		ada.expect(http.StatusCreated, "POST", "/api/me/tokens", obj{"name": "t"})
	}
	ada.expect(http.StatusConflict, "POST", "/api/me/tokens", obj{"name": "one too many"})

	bob := e.register("bob")
	bob.expect(http.StatusCreated, "POST", "/api/me/tokens", obj{"name": "bob's"})
	adaTokenID := id(ada.expectList(http.StatusOK, "GET", "/api/me/tokens", nil)[0])
	bob.expectStatus(http.StatusNotFound, "DELETE", "/api/me/tokens/"+adaTokenID, nil)
}

func TestTokenCanOpenTheEventStream(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.register("ada")
	token := createToken(t, ada, "agent", nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", e.url+"/api/me/events", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("event stream with token: %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}

	// Revoking the token ends the open stream at once, not at the next ping.
	ada.expectStatus(http.StatusNoContent, "DELETE", "/api/me/tokens/"+strings.ToUpper(id(ada.expectList(http.StatusOK, "GET", "/api/me/tokens", nil)[0])), nil)
	ended := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		close(ended)
	}()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream of a revoked token is still open")
	}
}
