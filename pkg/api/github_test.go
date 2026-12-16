package api_test

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"golang.org/x/crypto/bcrypt"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/config"
)

// githubUser is what the fake GitHub says about whoever signs in.
type githubUser struct {
	ID     int64
	Login  string
	Name   string
	Emails []githubEmail
	// failEmails makes GET /user/emails fail.
	failEmails bool
}

type githubEmail struct {
	Email    string `json:"email"`
	Primary  bool   `json:"primary"`
	Verified bool   `json:"verified"`
}

func defaultGitHubUser() *githubUser {
	return &githubUser{ID: 4242, Login: "octocat", Name: "Octo Cat", Emails: []githubEmail{
		{Email: "secondary@example.com", Verified: true},
		{Email: "person@example.com", Primary: true, Verified: true},
	}}
}

// fakeGitHub plays GitHub's authorize, token and API endpoints. The test plays the browser at
// the authorize step, like with fakeIdP.
type fakeGitHub struct {
	server *httptest.Server

	mu     sync.Mutex
	grants map[string]githubGrant // by code, then by access token
	// tokenFailure, when set, is the body of a 400 answer of the token endpoint.
	tokenFailure string
}

type githubGrant struct {
	challenge string
	user      *githubUser
}

func newFakeGitHub(t *testing.T) *fakeGitHub {
	t.Helper()
	gh := &fakeGitHub{grants: map[string]githubGrant{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/token", gh.token)
	mux.HandleFunc("/api/user", gh.user)
	mux.HandleFunc("/api/user/emails", gh.emails)
	gh.server = httptest.NewServer(mux)
	t.Cleanup(gh.server.Close)
	return gh
}

func (gh *fakeGitHub) endpoints() api.GitHubEndpoints {
	return api.GitHubEndpoints{AuthorizeURL: gh.server.URL + "/authorize", TokenURL: gh.server.URL + "/token", APIURL: gh.server.URL + "/api"}
}

// authorize checks the authorize request and returns the callback's query for a code of the user.
func (gh *fakeGitHub) authorize(t *testing.T, params url.Values, opts loginOptions) string {
	t.Helper()
	if params.Get("code_challenge_method") != "S256" || params.Get("redirect_uri") != "http://lanes.test/api/auth/oidc/callback" ||
		params.Get("client_id") != fakeClientID || params.Get("response_type") != "code" || params.Get("scope") != "user:email" ||
		params.Get("nonce") != "" || params.Get("prompt") != "" || params.Get("max_age") != "" {
		t.Fatalf("authorize request: %v", params)
	}
	codeBytes := make([]byte, 16)
	_, _ = rand.Read(codeBytes)
	code := base64.RawURLEncoding.EncodeToString(codeBytes)
	user := opts.githubUser
	if user == nil {
		user = defaultGitHubUser()
	}
	gh.mu.Lock()
	gh.grants[code] = githubGrant{challenge: params.Get("code_challenge"), user: user}
	gh.mu.Unlock()
	state := params.Get("state")
	if opts.state != "" {
		state = opts.state
	}
	return url.Values{"code": {code}, "state": {state}}.Encode()
}

func (gh *fakeGitHub) token(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	clientID, secret, hasBasic := r.BasicAuth()
	if !hasBasic {
		clientID, secret = r.Form.Get("client_id"), r.Form.Get("client_secret")
	}
	if clientID != fakeClientID || secret != fakeClientSecret {
		http.Error(w, `{"error":"bad_client_credentials"}`, http.StatusUnauthorized)
		return
	}
	gh.mu.Lock()
	defer gh.mu.Unlock()
	if gh.tokenFailure != "" {
		http.Error(w, gh.tokenFailure, http.StatusBadRequest)
		return
	}
	grant, ok := gh.grants[r.Form.Get("code")]
	delete(gh.grants, r.Form.Get("code"))
	sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
	if !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != grant.challenge {
		http.Error(w, `{"error":"bad_verification_code"}`, http.StatusBadRequest)
		return
	}
	accessToken := "gho_" + r.Form.Get("code")
	gh.grants[accessToken] = grant
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"access_token": accessToken, "token_type": "bearer", "scope": "user:email"})
}

func (gh *fakeGitHub) userOf(r *http.Request) *githubUser {
	gh.mu.Lock()
	defer gh.mu.Unlock()
	return gh.grants[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")].user
}

func (gh *fakeGitHub) user(w http.ResponseWriter, r *http.Request) {
	user := gh.userOf(r)
	if user == nil {
		http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"id": user.ID, "login": user.Login, "name": user.Name, "email": "public@example.com"})
}

func (gh *fakeGitHub) emails(w http.ResponseWriter, r *http.Request) {
	user := gh.userOf(r)
	if user == nil || user.failEmails {
		http.Error(w, `{"message":"no"}`, http.StatusForbidden)
		return
	}
	_ = json.NewEncoder(w).Encode(user.Emails)
}

func newGitHubEnv(t *testing.T, cfg config.Config) *oidcEnv {
	t.Helper()
	gh := newFakeGitHub(t)
	cfg.RegistrationMode, cfg.PublicURL = config.RegistrationOpen, "http://lanes.test"
	cfg.GitHubClientID, cfg.GitHubClientSecret = fakeClientID, fakeClientSecret
	e := newEnvWithOptions(t, cfg, api.Options{PasswordCost: bcrypt.MinCost, NoWorkers: true, GitHubEndpoints: gh.endpoints()})
	return &oidcEnv{env: e, github: gh, provider: "github"}
}

func TestGitHubLoginIsKeyedByTheNumericIDAndNeverOpensSudo(t *testing.T) {
	t.Parallel()
	e := newGitHubEnv(t, config.Config{})
	e.register("admin")

	providers := e.newClient().expect(http.StatusOK, "GET", "/api/auth/registration", nil)["login_providers"].([]any)
	if len(providers) != 1 || providers[0].(obj)["id"] != "github" || providers[0].(obj)["name"] != "GitHub" {
		t.Fatalf("login providers: %v", providers)
	}

	b := e.browser()
	me := e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{}))
	if me["email"] != "person@example.com" || me["name"] != "Octo Cat" {
		t.Fatalf("user %v", me)
	}
	var provider, issuer, subject string
	if err := e.pool.QueryRow(t.Context(), `SELECT provider, issuer, subject FROM external_identities`).Scan(&provider, &issuer, &subject); err != nil ||
		provider != "github" || issuer != "https://github.com" || subject != "4242" {
		t.Fatalf("identity %q %q %q: %v", provider, issuer, subject, err)
	}
	if details := e.auditDetails(t, "auth.login"); details["provider"] != "github" {
		t.Fatalf("login audit: %v", details)
	}

	// GitHub cannot prove the person is there now: no sudo mode after the login, and no re-authentication.
	if status := b.do("POST", "/api/me/tokens", obj{"name": "test"}, nil); status != http.StatusForbidden {
		t.Fatalf("a GitHub login must not open sudo mode: status %d", status)
	}
	if status := b.do("POST", "/api/me/sudo/oidc", obj{"next": "/b/1", "provider": "github"}, nil); status != http.StatusConflict {
		t.Fatalf("re-authentication with GitHub: status %d", status)
	}
	identities := b.expect(http.StatusOK, "GET", "/api/me/identities", nil)["identities"].([]any)
	if identities[0].(obj)["can_confirm_identity"] != false || identities[0].(obj)["name"] != "GitHub" {
		t.Fatalf("identities: %v", identities)
	}

	// The login name and the email can change; the id names the account.
	renamed := &githubUser{ID: 4242, Login: "someone-else", Name: "Renamed", Emails: []githubEmail{{Email: "new@example.com", Primary: true, Verified: true}}}
	again := e.browser()
	if got := e.expectSignedIn(t, again, e.signIn(t, again, loginOptions{githubUser: renamed})); got["id"] != me["id"] {
		t.Fatalf("signed in as %v", got)
	}
	// Another id with the old login name is another person.
	stranger := e.browser()
	other := e.expectSignedIn(t, stranger, e.signIn(t, stranger, loginOptions{githubUser: &githubUser{
		ID: 7, Login: "octocat", Name: "Impostor", Emails: []githubEmail{{Email: "impostor@example.com", Primary: true, Verified: true}},
	}}))
	if other["id"] == me["id"] {
		t.Fatal("the login name identified the account")
	}
}

func TestGitHubRefusesAnUnverifiedOrMissingEmail(t *testing.T) {
	t.Parallel()
	e := newGitHubEnv(t, config.Config{})
	e.register("admin")
	e.register("alice")

	for name, user := range map[string]*githubUser{
		"unverified primary": {ID: 1, Login: "a", Emails: []githubEmail{{Email: "x@example.com", Primary: true}}},
		"verified secondary": {ID: 2, Login: "b", Emails: []githubEmail{{Email: "x@example.com", Verified: true}}},
		"no emails":          {ID: 3, Login: "c"},
	} {
		b := e.browser()
		if got := e.signIn(t, b, loginOptions{githubUser: user}); got != "/login?oidc_error=unverified" {
			t.Errorf("%s: redirected to %q", name, got)
		}
	}
	var users int
	_ = e.pool.QueryRow(t.Context(), `SELECT count(*) FROM users`).Scan(&users)
	if users != 2 {
		t.Fatalf("%d users: an unverified email created an account", users)
	}

	// A verified email of an account with a password is never linked silently.
	b := e.browser()
	user := &githubUser{ID: 9, Login: "d", Emails: []githubEmail{{Email: "ALICE@example.com", Primary: true, Verified: true}}}
	e.expectRefused(t, b, e.signIn(t, b, loginOptions{githubUser: user}), "link_required")
}

func TestGitHubRefusesBrokenAnswers(t *testing.T) {
	t.Parallel()
	e := newGitHubEnv(t, config.Config{})
	e.register("admin")
	for name, opts := range map[string]loginOptions{
		"wrong state":   {state: "made-up"},
		"emails fail":   {githubUser: &githubUser{ID: 5, Login: "e", failEmails: true}},
		"no numeric id": {githubUser: &githubUser{Login: "f", Emails: []githubEmail{{Email: "f@example.com", Primary: true, Verified: true}}}},
	} {
		t.Run(name, func(t *testing.T) {
			b := e.browser()
			e.expectRefused(t, b, e.signIn(t, b, opts), "failed")
		})
	}
}

func TestGitHubLinkFromTheProfileAndUnlink(t *testing.T) {
	t.Parallel()
	e := newGitHubEnv(t, config.Config{})
	e.register("admin")
	alice := e.register("alice")
	alice.noRedirects()

	authURL, status := e.startBound(t, alice, "/api/me/identities/github/link")
	if status != http.StatusOK {
		t.Fatalf("link start: status %d", status)
	}
	if got := e.callback(t, alice, e.authorize(t, alice, authURL, loginOptions{})); got != "/b/1?oidc_notice=linked" {
		t.Fatalf("link redirected to %q", got)
	}
	if details := e.auditDetails(t, "oidc.linked"); details["provider"] != "github" {
		t.Fatalf("link audit: %v", details)
	}
	b := e.browser()
	if me := e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{})); me["id"] != alice.id {
		t.Fatalf("signed in as %v", me)
	}
	alice.expectStatus(http.StatusNoContent, "DELETE", "/api/me/identities/github", nil)
}

func TestGitHubSettingsNeverShowTheSecretAndEnvironmentWins(t *testing.T) {
	t.Parallel()
	e := newEnvWithConfig(t, config.Config{RegistrationMode: config.RegistrationOpen, PublicURL: "http://lanes.test"})
	admin := e.register("admin")

	secret := "stored-github-secret"
	patched := admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"github_client_id": "gh-client", "github_client_secret": secret})
	if patched["github_client_secret_set"] != true || patched["github_enabled"] != true || patched["github_client_id"] != "gh-client" || patched["google_enabled"] != false {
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
	var audited int
	_ = e.pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_log WHERE details::text LIKE '%' || $1 || '%'`, secret).Scan(&audited)
	if audited != 0 {
		t.Fatal("the client secret reached the audit log")
	}
	e.endSudo()
	admin.expectStatus(http.StatusForbidden, "PATCH", "/api/admin/settings", obj{"github_client_id": "other"})

	fixed := newGitHubEnv(t, config.Config{})
	fixedAdmin := fixed.register("admin")
	settings := fixedAdmin.expect(http.StatusOK, "GET", "/api/admin/settings", nil)
	if len(settings["github_env_fields"].([]any)) != 2 || settings["github_client_secret_set"] != true {
		t.Fatalf("settings: %v", settings)
	}
	fixedAdmin.expectStatus(http.StatusBadRequest, "PATCH", "/api/admin/settings", obj{"github_client_secret": "x"})
}

func TestGitHubLoginStartedUnderOtherSettingsIsRefused(t *testing.T) {
	t.Parallel()
	e := newGitHubEnv(t, config.Config{})
	e.register("admin")
	b := e.browser()
	callback := e.startLogin(t, b, loginOptions{})
	if _, err := e.pool.Exec(t.Context(), `UPDATE oidc_logins SET client_id = 'another-client'`); err != nil {
		t.Fatal(err)
	}
	e.expectRefused(t, b, e.callback(t, b, callback), "unavailable")
}

// Not parallel: it swaps the global logger, which the tests that run in parallel would share.
func TestProviderErrorsNeverReachTheLogOrTheBrowser(t *testing.T) {
	e := newGitHubEnv(t, config.Config{})
	e.register("admin")

	var out lockedBuffer
	previous, previousLevel := log.Logger, zerolog.GlobalLevel()
	log.Logger = zerolog.New(&out)
	zerolog.SetGlobalLevel(zerolog.InfoLevel)
	t.Cleanup(func() {
		log.Logger = previous
		zerolog.SetGlobalLevel(previousLevel)
	})

	const sentinel = "gho_SENTINEL_TOKEN_AND_SECRET"
	e.github.mu.Lock()
	e.github.tokenFailure = `{"error":"bad_verification_code","error_description":"` + sentinel + `","access_token":"` + sentinel + `"}`
	e.github.mu.Unlock()
	b := e.browser()
	location := e.signIn(t, b, loginOptions{})
	e.expectRefused(t, b, location, "failed")

	// The provider's own error text on the callback is not logged either.
	b = e.browser()
	callback, err := url.Parse(e.startLogin(t, b, loginOptions{}))
	if err != nil {
		t.Fatal(err)
	}
	refusal := url.Values{"error": {"access_denied"}, "error_description": {sentinel}, "state": {callback.Query().Get("state")}}
	resp, err := b.http.Get(b.url + "/api/auth/oidc/callback?" + refusal.Encode())
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	location += resp.Header.Get("Location")

	logged := out.String()
	if strings.Contains(logged, sentinel) || strings.Contains(location, sentinel) {
		t.Fatalf("a provider's answer leaked: log %s, location %s", logged, location)
	}
	if !strings.Contains(logged, `"oauth_error":"access_denied"`) {
		t.Errorf("the provider's refusal was not logged with its code: %s", logged)
	}
	if !strings.Contains(logged, `"reason":"token_exchange_failed"`) || !strings.Contains(logged, `"provider":"github"`) {
		t.Errorf("the failure was not logged with its reason: %s", logged)
	}
}

// An address longer than any mail system accepts is dropped from the claims: it creates nothing,
// but a linked account still signs in.
func TestGitHubDropsAnOverlongEmailInsteadOfRefusingTheLogin(t *testing.T) {
	t.Parallel()
	e := newGitHubEnv(t, config.Config{})
	e.register("admin")
	b := e.browser()
	me := e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{}))

	long := strings.Repeat("a", 250) + "@example.com"
	again := e.browser()
	linked := &githubUser{ID: 4242, Login: "octocat", Emails: []githubEmail{{Email: long, Primary: true, Verified: true}}}
	if got := e.expectSignedIn(t, again, e.signIn(t, again, loginOptions{githubUser: linked})); got["id"] != me["id"] {
		t.Fatalf("signed in as %v", got)
	}
	newcomer := e.browser()
	if got := e.signIn(t, newcomer, loginOptions{githubUser: &githubUser{ID: 5, Login: "n", Emails: linked.Emails}}); got != "/login?oidc_error=unverified" {
		t.Fatalf("a new person with an overlong email: %q", got)
	}
}
