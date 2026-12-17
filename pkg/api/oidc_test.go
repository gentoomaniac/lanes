package api_test

import (
	"cmp"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/gentoomaniac/lanes/pkg/config"
)

const (
	fakeClientID     = "lanes-client"
	fakeClientSecret = "super-secret-value"
)

// fakeIdP is a small OIDC provider: discovery, keys and a token endpoint that signs ID tokens
// with a test key. The test plays the browser at the authorize step.
type fakeIdP struct {
	server *httptest.Server
	key    *rsa.PrivateKey

	// beforeToken, when set, runs when the token endpoint is called, before it answers: a test
	// holds the callback there while it changes the settings.
	beforeToken func()

	// endSessionEndpoint and backchannelLogoutSupported are what discovery says about logout;
	// a test sets them before the first request that reads the discovery document. An empty
	// endSessionEndpoint leaves the field out, as providers without logout support do.
	endSessionEndpoint         string
	backchannelLogoutSupported bool
	// jwksFetches counts the requests of the key endpoint.
	jwksFetches atomic.Int64

	mu    sync.Mutex
	codes map[string]fakeCode
}

// fakeCode is what the token endpoint needs to answer a code: the login it belongs to and how
// the test wants the ID token to look.
type fakeCode struct {
	nonce, challenge string
	claims           map[string]any
	key              *rsa.PrivateKey
}

func newFakeIdP(t *testing.T) *fakeIdP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	idp := &fakeIdP{key: key, codes: map[string]fakeCode{}}
	mux := http.NewServeMux()
	idp.server = httptest.NewServer(mux)
	t.Cleanup(idp.server.Close)
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		document := map[string]any{
			"issuer":                                idp.server.URL,
			"authorization_endpoint":                idp.server.URL + "/authorize",
			"token_endpoint":                        idp.server.URL + "/token",
			"jwks_uri":                              idp.server.URL + "/jwks",
			"id_token_signing_alg_values_supported": []string{"RS256"},
			"response_types_supported":              []string{"code"},
			"subject_types_supported":               []string{"public"},
		}
		if idp.endSessionEndpoint != "" {
			document["end_session_endpoint"] = idp.endSessionEndpoint
		}
		if idp.backchannelLogoutSupported {
			document["backchannel_logout_supported"] = true
		}
		_ = json.NewEncoder(w).Encode(document)
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		idp.jwksFetches.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]any{
			"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "test",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("/token", idp.token)
	return idp
}

func (idp *fakeIdP) token(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	// The client is checked before the code is used up: oauth2 retries with the other way of
	// sending the credentials when the first is refused.
	clientID, secret, hasBasic := r.BasicAuth()
	if !hasBasic {
		clientID, secret = r.Form.Get("client_id"), r.Form.Get("client_secret")
	}
	if clientID != fakeClientID || secret != fakeClientSecret {
		http.Error(w, `{"error":"invalid_client"}`, http.StatusUnauthorized)
		return
	}
	if idp.beforeToken != nil {
		idp.beforeToken()
	}
	idp.mu.Lock()
	code, ok := idp.codes[r.Form.Get("code")]
	delete(idp.codes, r.Form.Get("code"))
	idp.mu.Unlock()
	sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
	if !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != code.challenge {
		http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
		return
	}
	claims := map[string]any{
		"iss": idp.server.URL, "aud": fakeClientID, "sub": "subject-1", "nonce": code.nonce,
		"iat": time.Now().Unix(), "auth_time": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
		"email": "person@example.com", "email_verified": true, "name": "Pat Person",
	}
	for name, value := range code.claims {
		if value == nil {
			delete(claims, name)
		} else {
			claims[name] = value
		}
	}
	signer := idp.key
	if code.key != nil {
		signer = code.key
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "unused", "token_type": "Bearer", "id_token": signToken(signer, claims)})
}

// backchannelLogoutEvent is the member of a logout token's events claim that names its kind.
const backchannelLogoutEvent = "http://schemas.openid.net/event/backchannel-logout"

// logoutToken signs a valid back-channel logout token for the provider's client; claims override
// or, as nil, remove its claims, and key signs it instead of the provider's key.
func (idp *fakeIdP) logoutToken(claims map[string]any, key *rsa.PrivateKey) string {
	jti := make([]byte, 16)
	_, _ = rand.Read(jti)
	token := map[string]any{
		"iss": idp.server.URL, "aud": fakeClientID, "sub": "subject-1",
		"iat": time.Now().Unix(), "exp": time.Now().Add(2 * time.Minute).Unix(),
		"jti":    base64.RawURLEncoding.EncodeToString(jti),
		"events": map[string]any{backchannelLogoutEvent: map[string]any{}},
	}
	for name, value := range claims {
		if value == nil {
			delete(token, name)
		} else {
			token[name] = value
		}
	}
	return signToken(cmp.Or(key, idp.key), token)
}

func signToken(key *rsa.PrivateKey, claims map[string]any) string {
	encode := func(v any) string {
		raw, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	signingInput := encode(map[string]any{"alg": "RS256", "typ": "JWT", "kid": "test"}) + "." + encode(claims)
	sum := sha256.Sum256([]byte(signingInput))
	signature, _ := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature)
}

// oidcEnv is a Lanes server that trusts a fake provider.
type oidcEnv struct {
	*env
	idp *fakeIdP
	// github plays GitHub instead of idp when the provider is "github".
	github *fakeGitHub
	// provider is the provider the helpers log in with; empty is the generic one.
	provider string
}

// newOIDCEnv starts a server for a fake provider; options change how it is set up.
func newOIDCEnv(t *testing.T, options ...envOption) *oidcEnv {
	t.Helper()
	idp := newFakeIdP(t)
	cfg := config.Config{
		RegistrationMode: config.RegistrationOpen, PublicURL: "http://lanes.test", OIDCIssuer: idp.server.URL, OIDCClientID: fakeClientID,
		OIDCClientSecret: fakeClientSecret, OIDCName: "Test ID", MetricsToken: "s3cret",
	}
	return &oidcEnv{env: newEnv(t, append([]envOption{withConfig(cfg)}, options...)...), idp: idp}
}

// loginOptions say what the test changes about a login.
type loginOptions struct {
	// query is added to the start request (next, invite).
	query url.Values
	// claims override or, as nil, remove claims of the ID token.
	claims map[string]any
	// key signs the ID token instead of the provider's key.
	key *rsa.PrivateKey
	// state replaces the state the callback is called with.
	state string
	// githubUser is who GitHub says is signing in; nil is the default user.
	githubUser *githubUser
}

// startLogin calls the start endpoint and plays the provider's authorize step: it takes the
// parameters of the redirect and returns a code for them with the callback's address.
func (e *oidcEnv) startLogin(t *testing.T, b *client, opts loginOptions) (callback string) {
	t.Helper()
	query := url.Values{"provider": {cmp.Or(e.provider, "oidc")}}
	for name, values := range opts.query {
		query[name] = values
	}
	resp, err := b.http.Get(b.url + "/api/auth/oidc/start?" + query.Encode())
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("start: status %d", resp.StatusCode)
	}
	authorizeURL := ""
	if e.github != nil {
		authorizeURL = e.github.server.URL
	} else {
		authorizeURL = e.idp.server.URL
	}
	if !strings.HasPrefix(resp.Header.Get("Location"), authorizeURL+"/authorize?") {
		return b.url + resp.Header.Get("Location") // refused before the provider: the login page
	}
	return e.authorize(t, b, resp.Header.Get("Location"), opts)
}

// authorize plays the provider's authorize step for the address Lanes sent the browser to: it
// remembers the login's parameters and returns the callback address with a code for them.
func (e *oidcEnv) authorize(t *testing.T, b *client, authURL string, opts loginOptions) string {
	t.Helper()
	location, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	params := location.Query()
	if e.github != nil {
		return b.url + "/api/auth/oidc/callback?" + e.github.authorize(t, params, opts)
	}
	if params.Get("code_challenge_method") != "S256" || params.Get("redirect_uri") != "http://lanes.test/api/auth/oidc/callback" ||
		params.Get("client_id") != fakeClientID || params.Get("response_type") != "code" || !strings.Contains(params.Get("scope"), "openid") {
		t.Fatalf("authorize request: %v", params)
	}
	codeBytes := make([]byte, 16)
	_, _ = rand.Read(codeBytes)
	code := base64.RawURLEncoding.EncodeToString(codeBytes)
	e.idp.mu.Lock()
	e.idp.codes[code] = fakeCode{nonce: params.Get("nonce"), challenge: params.Get("code_challenge"), claims: opts.claims, key: opts.key}
	e.idp.mu.Unlock()
	state := params.Get("state")
	if opts.state != "" {
		state = opts.state
	}
	return b.url + "/api/auth/oidc/callback?" + url.Values{"code": {code}, "state": {state}}.Encode()
}

// callback follows the callback address in the browser and returns where it was sent.
func (e *oidcEnv) callback(t *testing.T, b *client, callback string) string {
	t.Helper()
	resp, err := b.http.Get(callback)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("callback: status %d", resp.StatusCode)
	}
	return resp.Header.Get("Location")
}

// startBound starts a link or a re-authentication of the logged-in client c and returns the
// provider's address, or the status when Lanes refuses.
func (e *oidcEnv) startBound(t *testing.T, c *client, path string) (authURL string, status int) {
	t.Helper()
	var out obj
	status = c.do("POST", path, obj{"next": "/b/1"}, &out)
	if status != http.StatusOK {
		return "", status
	}
	return strOf(t, out, "url"), status
}

// signIn runs a whole login in the browser and returns where it was sent.
func (e *oidcEnv) signIn(t *testing.T, b *client, opts loginOptions) string {
	t.Helper()
	callback := e.startLogin(t, b, opts)
	if !strings.Contains(callback, "/api/auth/oidc/callback") {
		return strings.TrimPrefix(callback, b.url)
	}
	return e.callback(t, b, callback)
}

func (e *oidcEnv) expectSignedIn(t *testing.T, b *client, location string) obj {
	t.Helper()
	if strings.Contains(location, "oidc_error") {
		t.Fatalf("login failed: %s", location)
	}
	return b.expect(http.StatusOK, "GET", "/api/me", nil)
}

func (e *oidcEnv) expectRefused(t *testing.T, b *client, location, reason string) {
	t.Helper()
	provider := cmp.Or(e.provider, "oidc")
	want := "/login?oidc_error=" + reason
	if reason == "link_required" {
		// The page needs to know which provider to offer linking after the password login.
		want += "&oidc_provider=" + provider
	}
	if location != want {
		t.Fatalf("redirected to %q, want %q", location, want)
	}
	b.expectStatus(http.StatusUnauthorized, "GET", "/api/me", nil)
}

func TestOIDCLoginCreatesAnAccountOnce(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	e.register("admin")

	b := e.browser()
	location := e.signIn(t, b, loginOptions{})
	me := e.expectSignedIn(t, b, location)
	if location != "/" || me["email"] != "person@example.com" || me["name"] != "Pat Person" || me["is_admin"] != false {
		t.Fatalf("location %q, user %v", location, me)
	}

	again := e.browser()
	secondLocation := e.signIn(t, again, loginOptions{claims: map[string]any{"email": "changed@example.com"}})
	if got := e.expectSignedIn(t, again, secondLocation); got["id"] != me["id"] || got["email"] != "person@example.com" {
		t.Fatalf("the subject, not the email, names the account: %v", got)
	}

	// The account has no password: the password login cannot match it, and it cannot unlink its only way in.
	e.newClient().expectStatus(http.StatusUnauthorized, "POST", "/api/auth/login", obj{"email": "person@example.com", "password": "!"})
	identities := b.expect(http.StatusOK, "GET", "/api/me/identities", nil)
	if identities["has_password"] != false || len(listOf(t, identities, "identities")) != 1 {
		t.Fatalf("identities: %v", identities)
	}
	b.expectStatus(http.StatusConflict, "DELETE", "/api/me/identities/oidc", nil)

	// The sign-in opened the sudo window. Once it is over, the first password needs a fresh
	// sign-in at the provider (re-authentication), not just the session.
	e.endSudo()
	b.expectStatus(http.StatusForbidden, "PATCH", "/api/me", obj{"password": "my-new-password"})
	staleAuth := map[string]any{"auth_time": time.Now().Add(-time.Hour).Unix()}
	authURL, _ := e.startBound(t, b, "/api/me/sudo/oidc")
	if location := e.callback(t, b, e.authorize(t, b, authURL, loginOptions{claims: staleAuth})); location != "/b/1?oidc_error=failed" {
		t.Fatalf("a stale sign-in redirected to %q", location)
	}
	// A session that ended while the person was at the provider cannot be confirmed: the pending re-authentication ended with it.
	// The session is restored by logging in again, so the rest of the test goes on.
	authURL, _ = e.startBound(t, b, "/api/me/sudo/oidc")
	authorized := e.authorize(t, b, authURL, loginOptions{})
	if _, err := e.pool.Exec(t.Context(), `DELETE FROM sessions`); err != nil {
		t.Fatal(err)
	}
	if location := e.callback(t, b, authorized); location != "/login?oidc_error=failed" {
		t.Fatalf("re-authentication after the session ended redirected to %q", location)
	}
	b = e.browser()
	e.signIn(t, b, loginOptions{})
	e.endSudo()

	authURL, _ = e.startBound(t, b, "/api/me/sudo/oidc")
	params, _ := url.Parse(authURL)
	if params.Query().Get("prompt") != "login" || params.Query().Get("max_age") != "0" {
		t.Fatalf("the re-authentication must ask for a fresh sign-in: %v", params.Query())
	}
	if location := e.callback(t, b, e.authorize(t, b, authURL, loginOptions{})); location != "/b/1" {
		t.Fatalf("re-authentication redirected to %q", location)
	}
	b.expect(http.StatusOK, "PATCH", "/api/me", obj{"password": "my-new-password"})
	e.newClient().expect(http.StatusOK, "POST", "/api/auth/login", obj{"email": "person@example.com", "password": "my-new-password"})
	b.expectStatus(http.StatusNoContent, "DELETE", "/api/me/identities/oidc", nil)
}

func TestOIDCNewAccountsFollowTheRegistrationMode(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	admin := e.register("admin")
	team := admin.expect(http.StatusCreated, "POST", "/api/teams", obj{"name": "Crew"})
	invite := admin.expect(http.StatusCreated, "POST", "/api/invites", obj{"team_id": id(team)})

	admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"registration_mode": "admin"})
	b := e.browser()
	e.expectRefused(t, b, e.signIn(t, b, loginOptions{}), "closed")

	admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"registration_mode": "invite"})
	b = e.browser()
	e.expectRefused(t, b, e.signIn(t, b, loginOptions{}), "closed")
	b = e.browser()
	e.expectRefused(t, b, e.signIn(t, b, loginOptions{query: url.Values{"invite": {"not-a-token"}}}), "closed")

	b = e.browser()
	location := e.signIn(t, b, loginOptions{query: url.Values{"invite": {strOf(t, invite, "token")}}})
	me := e.expectSignedIn(t, b, location)
	members := listOf(t, admin.expect(http.StatusOK, "GET", "/api/teams/"+id(team), nil), "members")
	if len(members) != 2 || me["email"] != "person@example.com" {
		t.Fatalf("the invite adds the new account to its team: %v", members)
	}

	admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"registration_mode": "open"})
	b = e.browser()
	e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{claims: map[string]any{"sub": "subject-2", "email": "second@example.com"}}))
}

func TestOIDCNeverMakesTheFirstAccount(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	b := e.browser()
	e.expectRefused(t, b, e.signIn(t, b, loginOptions{}), "first_account")
}

func TestOIDCNeverLinksIntoAnAccountWithAPassword(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	e.register("admin")
	e.register("alice")

	// Anybody can register an address first, so the verified email of the real owner must not
	// hand them the account and its password.
	b := e.browser()
	e.expectRefused(t, b, e.signIn(t, b, loginOptions{claims: map[string]any{"email": "ALICE@example.com"}}), "link_required")
	var identities, users int
	_ = e.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM external_identities), (SELECT count(*) FROM users)`).Scan(&identities, &users)
	if identities != 0 || users != 2 {
		t.Fatalf("%d identities and %d users after the refused login", identities, users)
	}
	e.login("alice") // the password still works

	for _, unverified := range []map[string]any{
		{"email": "alice@example.com", "email_verified": false},
		{"email": "alice@example.com", "email_verified": nil},
		{"email": "alice@example.com", "email_verified": "false"},
		{"email": nil},
	} {
		b := e.browser()
		e.expectRefused(t, b, e.signIn(t, b, loginOptions{claims: unverified}), "unverified")
	}
}

func TestOIDCLinksByVerifiedEmailIntoAnAccountWithoutAPassword(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	e.register("admin")
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO users (id, email, name, password_hash) VALUES (gen_random_uuid(), 'nopass@example.com', 'No Pass', '!')`); err != nil {
		t.Fatal(err)
	}
	b := e.browser()
	me := e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{claims: map[string]any{"email": "nopass@example.com"}}))
	if me["name"] != "No Pass" {
		t.Fatalf("expected the existing account, got %v", me)
	}
	// Another subject with the same verified email is a different person at the provider.
	b = e.browser()
	e.expectRefused(t, b, e.signIn(t, b, loginOptions{claims: map[string]any{"sub": "subject-2", "email": "nopass@example.com"}}), "failed")
}

func TestOIDCLinkFromTheProfile(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	e.register("admin")
	alice := e.register("alice")
	alice.noRedirects()
	bob := e.register("bob")
	bob.noRedirects()

	// Linking needs the password confirmed, and starts only for the session's own user.
	e.endSudo()
	if _, status := e.startBound(t, alice, "/api/me/identities/oidc/link"); status != http.StatusForbidden {
		t.Fatalf("link without sudo: status %d", status)
	}
	alice.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": alice.password})
	bob.expect(http.StatusOK, "POST", "/api/me/sudo", obj{"password": bob.password})
	authURL, status := e.startBound(t, alice, "/api/me/identities/oidc/link")
	if status != http.StatusOK {
		t.Fatalf("link start: status %d", status)
	}
	if params, _ := url.Parse(authURL); params.Query().Get("prompt") != "" {
		t.Fatalf("linking does not need a fresh sign-in: %v", params.Query())
	}
	callback := e.authorize(t, alice, authURL, loginOptions{claims: map[string]any{"email": "someone-else@example.org"}})

	// Another browser cannot finish alice's link: the cookie that binds it is alice's.
	if got := e.callback(t, e.browser(), callback); got != "/login?oidc_error=failed" {
		t.Fatalf("callback in another browser: %q", got)
	}
	authURL, _ = e.startBound(t, alice, "/api/me/identities/oidc/link")
	callback = e.authorize(t, alice, authURL, loginOptions{claims: map[string]any{"email": "someone-else@example.org"}})
	if got := e.callback(t, alice, callback); got != "/b/1?oidc_notice=linked" {
		t.Fatalf("link redirected to %q", got)
	}
	identities := alice.expect(http.StatusOK, "GET", "/api/me/identities", nil)
	if len(listOf(t, identities, "identities")) != 1 || identities["has_password"] != true {
		t.Fatalf("identities: %v", identities)
	}

	// The link works whatever the email says: signing in now gives alice's account.
	b := e.browser()
	if me := e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{claims: map[string]any{"email": "someone-else@example.org"}})); me["id"] != alice.id {
		t.Fatalf("signed in as %v", me)
	}

	// A subject linked to alice cannot be linked to bob.
	authURL, _ = e.startBound(t, bob, "/api/me/identities/oidc/link")
	if got := e.callback(t, bob, e.authorize(t, bob, authURL, loginOptions{})); got != "/b/1?oidc_error=already_linked" {
		t.Fatalf("linking a taken subject redirected to %q", got)
	}

	// A link whose session ended meanwhile does nothing: the pending link ended with the session.
	carol := e.register("carol")
	carol.noRedirects()
	authURL, _ = e.startBound(t, carol, "/api/me/identities/oidc/link")
	callback = e.authorize(t, carol, authURL, loginOptions{claims: map[string]any{"sub": "subject-carol"}})
	carol.expectStatus(http.StatusNoContent, "POST", "/api/auth/logout", nil)
	if got := e.callback(t, carol, callback); got != "/login?oidc_error=failed" {
		t.Fatalf("link after logout redirected to %q", got)
	}
	var linked int
	_ = e.pool.QueryRow(t.Context(), `SELECT count(*) FROM external_identities WHERE subject = 'subject-carol'`).Scan(&linked)
	if linked != 0 {
		t.Fatal("an identity was linked to a logged-out session")
	}
}

func TestOIDCUnlinkWithAPassword(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	e.register("admin")
	alice := e.register("alice")
	alice.noRedirects()
	authURL, _ := e.startBound(t, alice, "/api/me/identities/oidc/link")
	e.callback(t, alice, e.authorize(t, alice, authURL, loginOptions{}))

	alice.expectStatus(http.StatusNotFound, "DELETE", "/api/me/identities/other", nil)
	alice.expectStatus(http.StatusNoContent, "DELETE", "/api/me/identities/oidc", nil)
	if got := alice.expect(http.StatusOK, "GET", "/api/me/identities", nil); len(listOf(t, got, "identities")) != 0 {
		t.Fatalf("identities after unlinking: %v", got)
	}
}

func TestOIDCIdentitiesBelongToTheirIssuer(t *testing.T) {
	t.Parallel()
	first, second := newFakeIdP(t), newFakeIdP(t)
	e := &oidcEnv{env: newEnv(t, withConfig(config.Config{RegistrationMode: config.RegistrationOpen, PublicURL: "http://lanes.test"})), idp: first}
	admin := e.register("admin")
	setIssuer := func(idp *fakeIdP) {
		admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"oidc_issuer": idp.server.URL, "oidc_client_id": fakeClientID, "oidc_client_secret": fakeClientSecret})
		e.idp = idp
	}

	setIssuer(first)
	b := e.browser()
	me := e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{}))

	// The same subject at another issuer is another person, not the same account.
	setIssuer(second)
	b = e.browser()
	other := e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{claims: map[string]any{"email": "other@example.com"}}))
	if other["id"] == me["id"] {
		t.Fatal("the subject of another issuer logged in as the account of the first")
	}

	setIssuer(first)
	b = e.browser()
	if again := e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{})); again["id"] != me["id"] {
		t.Fatalf("back at the first issuer: %v", again)
	}
}

func TestOIDCRefusesInvalidLogins(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	e.register("admin")
	otherKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}

	for name, opts := range map[string]loginOptions{
		"wrong state":    {state: "made-up"},
		"wrong nonce":    {claims: map[string]any{"nonce": "another"}},
		"missing nonce":  {claims: map[string]any{"nonce": nil}},
		"wrong audience": {claims: map[string]any{"aud": "someone-else"}},
		"wrong issuer":   {claims: map[string]any{"iss": "https://evil.example"}},
		"expired":        {claims: map[string]any{"exp": time.Now().Add(-time.Hour).Unix()}},
		"no subject":     {claims: map[string]any{"sub": nil}},
		"foreign key":    {key: otherKey},
	} {
		t.Run(name, func(t *testing.T) {
			b := e.browser()
			e.expectRefused(t, b, e.signIn(t, b, opts), "failed")
		})
	}

	t.Run("callback without a login", func(t *testing.T) {
		b := e.browser()
		callback := e.startLogin(t, e.browser(), loginOptions{})
		resp, err := b.http.Get(callback) // another browser: it has no cookie
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if got := resp.Header.Get("Location"); got != "/login?oidc_error=failed" {
			t.Fatalf("redirected to %q", got)
		}
	})

	t.Run("a login works once", func(t *testing.T) {
		b := e.browser()
		callback := e.startLogin(t, b, loginOptions{})
		for i, want := range []string{"/", "/login?oidc_error=failed"} {
			resp, err := b.http.Get(callback)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if got := resp.Header.Get("Location"); got != want {
				t.Fatalf("attempt %d redirected to %q, want %q", i, got, want)
			}
		}
	})

	t.Run("the provider reports an error", func(t *testing.T) {
		b := e.browser()
		e.startLogin(t, b, loginOptions{})
		resp, err := b.http.Get(b.url + "/api/auth/oidc/callback?error=access_denied&state=x")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if got := resp.Header.Get("Location"); got != "/login?oidc_error=failed" {
			t.Fatalf("redirected to %q", got)
		}
	})
}

func TestOIDCRefusesDeactivatedAccounts(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	admin := e.register("admin")

	b := e.browser()
	e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{claims: map[string]any{"email": "alice@example.com"}}))
	var aliceID string
	_ = e.pool.QueryRow(t.Context(), `SELECT id FROM users WHERE email = 'alice@example.com'`).Scan(&aliceID)
	admin.expect(http.StatusOK, "PATCH", "/api/admin/users/"+aliceID, obj{"deactivated": true})

	b = e.browser()
	e.expectRefused(t, b, e.signIn(t, b, loginOptions{claims: map[string]any{"email": "alice@example.com"}}), "deactivated")

	// Not by a new identity with the same verified email either.
	b = e.browser()
	e.expectRefused(t, b, e.signIn(t, b, loginOptions{claims: map[string]any{"sub": "subject-2", "email": "alice@example.com"}}), "deactivated")
}

func TestOIDCNextIsASamePath(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	e.register("admin")
	for next, want := range map[string]string{
		"/b/123?x=1":         "/b/123?x=1",
		"//evil.example":     "/",
		"https://evil.test/": "/",
		`/\evil.example`:     "/",
		"b/123":              "/",
		"":                   "/",
	} {
		b := e.browser()
		location := e.signIn(t, b, loginOptions{query: url.Values{"next": {next}}})
		if location != want {
			t.Errorf("next %q: redirected to %q, want %q", next, location, want)
		}
	}
}

func TestOIDCSettingsNeverShowTheSecret(t *testing.T) {
	t.Parallel()
	idp := newFakeIdP(t)
	e := newEnv(t, withConfig(config.Config{RegistrationMode: config.RegistrationOpen, PublicURL: "http://lanes.test"}))
	admin := e.register("admin")

	secret := "stored-" + fakeClientSecret
	patched := admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{
		"oidc_issuer": idp.server.URL, "oidc_client_id": fakeClientID, "oidc_client_secret": secret, "oidc_name": "Corp",
	})
	if patched["oidc_client_secret_set"] != true || patched["oidc_enabled"] != true || patched["oidc_name"] != "Corp" ||
		patched["oidc_redirect_url"] != "http://lanes.test/api/auth/oidc/callback" || patched["oidc_scopes"] != "openid email profile" {
		t.Fatalf("settings: %v", patched)
	}
	var raw strings.Builder
	for _, body := range []obj{patched, admin.expect(http.StatusOK, "GET", "/api/admin/settings", nil), e.newClient().expect(http.StatusOK, "GET", "/api/auth/registration", nil)} {
		encoded, _ := json.Marshal(body)
		raw.Write(encoded)
	}
	if strings.Contains(raw.String(), secret) {
		t.Fatal("the client secret was sent back")
	}
	providers := listOf(t, e.newClient().expect(http.StatusOK, "GET", "/api/auth/registration", nil), "login_providers")
	if len(providers) != 1 || providers[0].(obj)["name"] != "Corp" {
		t.Fatalf("login providers: %v", providers)
	}

	cleared := admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"oidc_client_secret": ""})
	if cleared["oidc_client_secret_set"] != false {
		t.Fatalf("settings: %v", cleared)
	}
	admin.expectStatus(http.StatusBadRequest, "PATCH", "/api/admin/settings", obj{"oidc_scopes": "email"})
	admin.expectStatus(http.StatusBadRequest, "PATCH", "/api/admin/settings", obj{"oidc_issuer": "ftp://id.example"})
	e.endSudo()
	admin.expectStatus(http.StatusForbidden, "PATCH", "/api/admin/settings", obj{"oidc_name": "Other"})
}

func TestOIDCEnvironmentWinsOverStoredSettings(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	admin := e.register("admin")

	settings := admin.expect(http.StatusOK, "GET", "/api/admin/settings", nil)
	if settings["oidc_client_secret_set"] != true || settings["oidc_name"] != "Test ID" || len(listOf(t, settings, "oidc_env_fields")) != 4 {
		t.Fatalf("settings: %v", settings)
	}
	admin.expectStatus(http.StatusBadRequest, "PATCH", "/api/admin/settings", obj{"oidc_issuer": "https://other.example"})
	admin.expectStatus(http.StatusBadRequest, "PATCH", "/api/admin/settings", obj{"oidc_client_secret": "x"})
	admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"oidc_scopes": "openid email"})
}

func TestOIDCIsOffWithoutAPublicURL(t *testing.T) {
	t.Parallel()
	idp := newFakeIdP(t)
	e := newEnv(t, withConfig(config.Config{OIDCIssuer: idp.server.URL, OIDCClientID: fakeClientID}))
	e.register("admin")
	anyone := e.browser()
	if providers := listOf(t, anyone.expect(http.StatusOK, "GET", "/api/auth/registration", nil), "login_providers"); len(providers) != 0 {
		t.Fatalf("login providers: %v", providers)
	}
	resp, err := anyone.http.Get(anyone.url + "/api/auth/oidc/start?provider=oidc")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := resp.Header.Get("Location"); got != "/login?oidc_error=unavailable" {
		t.Fatalf("redirected to %q", got)
	}
}

// browser is a client that does not follow redirects, so that a test sees each of them.
func (e *env) browser() *client {
	c := e.newClient()
	c.noRedirects()
	return c
}

func (c *client) noRedirects() {
	c.http.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
}

func TestOIDCRequestsAreLimitedPerAddress(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	b := e.browser()
	var last string
	for range 61 {
		resp, err := b.http.Get(b.url + "/api/auth/oidc/start?provider=oidc")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		last = resp.Header.Get("Location")
	}
	if last != "/login?oidc_error=limited" {
		t.Fatalf("the 61st request was sent to %q", last)
	}
}

func TestOIDCLoginOpensSudoOnlyAfterAFreshSignIn(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	e.register("admin")
	mintToken := func(b *client) int {
		return b.do("POST", "/api/me/tokens", obj{"name": "test"}, nil)
	}

	b := e.browser()
	e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{}))
	if status := mintToken(b); status != http.StatusCreated {
		t.Fatalf("a fresh sign-in gives sudo mode: status %d", status)
	}

	for name, authTime := range map[string]any{
		"old":     time.Now().Add(-time.Hour).Unix(),
		"missing": nil,
		"future":  time.Now().Add(time.Hour).Unix(),
	} {
		b := e.browser()
		e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{claims: map[string]any{"auth_time": authTime}}))
		if status := mintToken(b); status != http.StatusForbidden {
			t.Errorf("%s auth_time: status %d, want 403 password_required", name, status)
		}
		// Neither does a re-authentication accept it.
		authURL, _ := e.startBound(t, b, "/api/me/sudo/oidc")
		if got := e.callback(t, b, e.authorize(t, b, authURL, loginOptions{claims: map[string]any{"auth_time": authTime}})); got != "/b/1?oidc_error=failed" {
			t.Errorf("%s auth_time: re-authentication redirected to %q", name, got)
		}
	}
}

func TestOIDCRefusesALoginStartedUnderOtherSettings(t *testing.T) {
	t.Parallel()
	first, second := newFakeIdP(t), newFakeIdP(t)
	e := &oidcEnv{env: newEnv(t, withConfig(config.Config{RegistrationMode: config.RegistrationOpen, PublicURL: "http://lanes.test"})), idp: first}
	admin := e.register("admin")
	configure := func(idp *fakeIdP, clientID string) {
		admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"oidc_issuer": idp.server.URL, "oidc_client_id": clientID, "oidc_client_secret": fakeClientSecret})
	}
	configure(first, fakeClientID)

	// The row says which issuer and client the login started with.
	b := e.browser()
	callback := e.startLogin(t, b, loginOptions{})
	if _, err := e.pool.Exec(t.Context(), `UPDATE oidc_logins SET issuer = 'https://old-provider.example'`); err != nil {
		t.Fatal(err)
	}
	e.expectRefused(t, b, e.callback(t, b, callback), "unavailable")
	b = e.browser()
	callback = e.startLogin(t, b, loginOptions{})
	if _, err := e.pool.Exec(t.Context(), `UPDATE oidc_logins SET client_id = 'another-client'`); err != nil {
		t.Fatal(err)
	}
	e.expectRefused(t, b, e.callback(t, b, callback), "unavailable")

	// Changing the settings drops the logins on their way.
	b = e.browser()
	callback = e.startLogin(t, b, loginOptions{})
	configure(second, fakeClientID)
	var pending int
	_ = e.pool.QueryRow(t.Context(), `SELECT count(*) FROM oidc_logins`).Scan(&pending)
	if pending != 0 {
		t.Fatalf("%d logins left after the settings changed", pending)
	}
	e.expectRefused(t, b, e.callback(t, b, callback), "failed")
}

// callbackAsync calls the callback in the background and returns where it redirects; only the
// test goroutine fails the test.
func callbackAsync(b *client, callback string) <-chan string {
	location := make(chan string, 1)
	go func() {
		resp, err := b.http.Get(callback)
		if err != nil {
			location <- "error: " + err.Error()
			return
		}
		resp.Body.Close()
		location <- resp.Header.Get("Location")
	}()
	return location
}

// holdTokenExchange makes the next token request of the provider wait: reached is closed when
// the callback is inside the exchange, and release lets the provider answer.
func (idp *fakeIdP) holdTokenExchange() (reached <-chan struct{}, release func()) {
	entered, gate := make(chan struct{}), make(chan struct{})
	idp.beforeToken = func() {
		close(entered)
		<-gate
	}
	return entered, func() { close(gate) }
}

// configureOIDC stores the fake provider and the public URL through the settings API: the
// environment would fix them and refuse the changes of these tests.
func (e *oidcEnv) configureOIDC(admin *client) {
	admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{
		"public_url": "http://lanes.test", "oidc_issuer": e.idp.server.URL, "oidc_client_id": fakeClientID, "oidc_client_secret": fakeClientSecret,
	})
}

func TestOIDCCallbackThatWaitedForTheProviderIsRefusedAfterTheSettingsChanged(t *testing.T) {
	t.Parallel()
	changes := map[string]obj{
		"the provider is disabled":  {"oidc_issuer": ""},
		"the client id changes":     {"oidc_client_id": "another-client"},
		"the client secret changes": {"oidc_client_secret": "another-secret"},
		"the public url is cleared": {"public_url": ""},
		"the public url changes":    {"public_url": "https://other.example"},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			idp := newFakeIdP(t)
			e := &oidcEnv{env: newEnv(t, withConfig(config.Config{RegistrationMode: config.RegistrationOpen})), idp: idp}
			admin := e.register("admin")
			e.configureOIDC(admin)
			b := e.browser()
			callback := e.startLogin(t, b, loginOptions{})
			reached, release := idp.holdTokenExchange()
			location := callbackAsync(b, callback)
			// The callback read the enabled provider and is in the token exchange; the change
			// commits before the provider answers.
			<-reached
			admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", change)
			release()
			e.expectRefused(t, b, <-location, "unavailable")
			var accounts, identities, sessions int
			err := e.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM users), (SELECT count(*) FROM external_identities), (SELECT count(*) FROM sessions)`).Scan(&accounts, &identities, &sessions)
			if err != nil || accounts != 1 || identities != 0 || sessions != 1 {
				t.Fatalf("accounts %d, identities %d, sessions %d (%v): want only the admin and their session", accounts, identities, sessions, err)
			}
		})
	}
}

// TestReauthenticationAndSettingsChangeOfOneSessionDoNotDeadlock: a change of the settings holds
// its admin's session FOR SHARE and then the provider lock; the callback of a re-authentication
// takes the session and then the provider lock. The test plays the change by hand: it holds the
// session, waits until the callback waits for it, and takes the provider lock.
func TestReauthenticationAndSettingsChangeOfOneSessionDoNotDeadlock(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	admin := e.register("admin")
	admin.noRedirects()
	authURL, _ := e.startBound(t, admin, "/api/me/identities/oidc/link")
	if got := e.callback(t, admin, e.authorize(t, admin, authURL, loginOptions{})); got != "/b/1?oidc_notice=linked" {
		t.Fatalf("link redirected to %q", got)
	}
	authURL, _ = e.startBound(t, admin, "/api/me/sudo/oidc")
	callback := e.authorize(t, admin, authURL, loginOptions{})

	ctx := t.Context()
	change, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer change.Rollback(ctx) //nolint:errcheck // no-op after commit
	if _, err := change.Exec(ctx, `SELECT 1 FROM sessions WHERE user_id = $1 FOR SHARE`, admin.id); err != nil {
		t.Fatal(err)
	}
	location := callbackAsync(admin, callback)
	waitForLockWaits(t, e.env, 1)
	lockCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if _, err := change.Exec(lockCtx, `SELECT pg_advisory_xact_lock(hashtextextended('provider_settings:oidc', 0))`); err != nil {
		t.Fatalf("the change waits for a callback that waits for the session: %v", err)
	}
	if err := change.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if got := <-location; got != "/b/1" {
		t.Errorf("re-authentication redirected to %q", got)
	}
}

// TestSettingsChangesTakeProviderLocksBeforeSettingLocks: a change of the public URL and the SMTP
// host locks all providers and then needs the SMTP setting, which a change of the SMTP host and
// the OIDC name would hold while it waits for the OIDC provider. Both wait for a lock the test
// holds, the first one queued first; when it is released they must both finish.
func TestSettingsChangesTakeProviderLocksBeforeSettingLocks(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withConfig(config.Config{RegistrationMode: config.RegistrationOpen}))
	admin := e.register("admin")
	ctx := t.Context()
	held, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Rollback(ctx) //nolint:errcheck // no-op after commit
	if _, err := held.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('provider_settings:oidc', 0))`); err != nil {
		t.Fatal(err)
	}
	statuses := make(chan int, 2)
	go func() {
		statuses <- admin.do("PATCH", "/api/admin/settings", obj{"public_url": "http://lanes.test", "smtp_host": "smtp.example.com"}, nil)
	}()
	waitForLockWaits(t, e, 1)
	go func() {
		statuses <- admin.do("PATCH", "/api/admin/settings", obj{"smtp_host": "smtp.example.org", "oidc_name": "Corp"}, nil)
	}()
	waitForLockWaits(t, e, 2)
	if err := held.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if status := <-statuses; status != http.StatusOK {
			t.Errorf("a settings change answered %d, want 200", status)
		}
	}
	// A deadlock is retried by the transaction helper and would hide behind the 200.
	var deadlocks int
	if err := e.pool.QueryRow(ctx, `SELECT deadlocks FROM pg_stat_database WHERE datname = current_database()`).Scan(&deadlocks); err != nil || deadlocks != 0 {
		t.Errorf("the database detected %d deadlocks (%v)", deadlocks, err)
	}
}

func TestOIDCLoginsAreCounted(t *testing.T) {
	t.Parallel()
	e := newOIDCEnv(t)
	e.register("admin")
	b := e.browser()
	e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{}))
	other := e.browser()
	e.expectRefused(t, other, e.signIn(t, other, loginOptions{claims: map[string]any{"aud": "someone-else"}}), "failed")

	_, body := scrape(t, e.env, "Bearer s3cret")
	for _, series := range []string{`lanes_logins_total{method="oidc",outcome="success"} 1`, `lanes_logins_total{method="oidc",outcome="failure"} 1`} {
		if !strings.Contains(body, series) {
			t.Errorf("no %q in the exposition", series)
		}
	}
}

// TestFakeIdPServesLogoutSupport keeps the fake honest for the logout tests: its discovery says
// what the test set, its logout token passes go-oidc's check and the key endpoint is counted.
func TestFakeIdPServesLogoutSupport(t *testing.T) {
	t.Parallel()
	idp := newFakeIdP(t)
	idp.endSessionEndpoint = idp.server.URL + "/logout"
	idp.backchannelLogoutSupported = true
	provider, err := oidc.NewProvider(t.Context(), idp.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	var discovered struct {
		EndSession           string `json:"end_session_endpoint"`
		BackchannelSupported bool   `json:"backchannel_logout_supported"`
	}
	if err := provider.Claims(&discovered); err != nil || discovered.EndSession != idp.endSessionEndpoint || !discovered.BackchannelSupported {
		t.Fatalf("discovery says %+v (%v)", discovered, err)
	}

	verifier := provider.Verifier(&oidc.Config{ClientID: fakeClientID})
	if _, err := verifier.VerifyLogout(t.Context(), idp.logoutToken(map[string]any{"sid": "session-1"}, nil)); err != nil {
		t.Fatalf("the logout token is refused: %v", err)
	}
	if idp.jwksFetches.Load() != 1 {
		t.Fatalf("keys fetched %d times, want 1", idp.jwksFetches.Load())
	}
	if _, err := verifier.VerifyLogout(t.Context(), idp.logoutToken(map[string]any{"events": nil}, nil)); err == nil {
		t.Fatal("a logout token without events is accepted")
	}
}
