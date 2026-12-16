package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/gentoomaniac/lanes/pkg/api"
	"github.com/gentoomaniac/lanes/pkg/config"
)

// newGoogleEnv is a Lanes server whose Google issuer is the fake provider: Google is the generic
// OIDC flow with a fixed issuer, so the fake of the generic provider plays it.
func newGoogleEnv(t *testing.T, cfg config.Config) *oidcEnv {
	t.Helper()
	idp := newFakeIdP(t)
	cfg.RegistrationMode, cfg.PublicURL = config.RegistrationOpen, "http://lanes.test"
	cfg.GoogleClientID, cfg.GoogleClientSecret = fakeClientID, fakeClientSecret
	e := newEnvWithOptions(t, cfg, api.Options{PasswordCost: bcrypt.MinCost, NoWorkers: true, GoogleIssuer: idp.server.URL})
	return &oidcEnv{env: e, idp: idp, provider: "google"}
}

func (e *oidcEnv) auditDetails(t *testing.T, kind string) map[string]any {
	t.Helper()
	var raw []byte
	err := e.pool.QueryRow(t.Context(), `SELECT details FROM audit_log WHERE kind = $1 ORDER BY id DESC LIMIT 1`, kind).Scan(&raw)
	if err != nil {
		t.Fatalf("audit entry %s: %v", kind, err)
	}
	var details map[string]any
	_ = json.Unmarshal(raw, &details)
	return details
}

func TestGoogleLoginCreatesAnAccountKeyedByTheIssuer(t *testing.T) {
	t.Parallel()
	e := newGoogleEnv(t, config.Config{})
	e.register("admin")

	providers := e.newClient().expect(http.StatusOK, "GET", "/api/auth/registration", nil)["login_providers"].([]any)
	if len(providers) != 1 || providers[0].(obj)["id"] != "google" || providers[0].(obj)["name"] != "Google" {
		t.Fatalf("login providers: %v", providers)
	}

	b := e.browser()
	me := e.expectSignedIn(t, b, e.signIn(t, b, loginOptions{}))
	if me["email"] != "person@example.com" {
		t.Fatalf("user %v", me)
	}
	var provider, issuer, subject string
	err := e.pool.QueryRow(t.Context(), `SELECT provider, issuer, subject FROM external_identities`).Scan(&provider, &issuer, &subject)
	if err != nil || provider != "google" || issuer != e.idp.server.URL || subject != "subject-1" {
		t.Fatalf("identity %q %q %q: %v", provider, issuer, subject, err)
	}
	if details := e.auditDetails(t, "auth.login"); details["provider"] != "google" || details["method"] != "oidc" {
		t.Fatalf("login audit: %v", details)
	}
	if details := e.auditDetails(t, "account.registered"); details["provider"] != "google" {
		t.Fatalf("account audit: %v", details)
	}

	// A fresh Google sign-in opens sudo mode, and Google can confirm the identity again.
	if status := b.do("POST", "/api/me/tokens", obj{"name": "test"}, nil); status != http.StatusCreated {
		t.Fatalf("a fresh sign-in gives sudo mode: status %d", status)
	}
	e.endSudo()
	authURL, status := e.startBound(t, b, "/api/me/sudo/oidc")
	if status != http.StatusConflict {
		t.Fatalf("the default re-authentication provider is the generic one, which is off: status %d", status)
	}
	var out obj
	if status = b.do("POST", "/api/me/sudo/oidc", obj{"next": "/b/1", "provider": "google"}, &out); status != http.StatusOK {
		t.Fatalf("re-authentication with Google: status %d", status)
	}
	authURL = out["url"].(string)
	if !strings.Contains(authURL, "prompt=login") {
		t.Fatalf("the re-authentication must ask for a fresh sign-in: %s", authURL)
	}
	if got := e.callback(t, b, e.authorize(t, b, authURL, loginOptions{})); got != "/b/1" {
		t.Fatalf("re-authentication redirected to %q", got)
	}
	if status := b.do("POST", "/api/me/tokens", obj{"name": "test"}, nil); status != http.StatusCreated {
		t.Fatalf("after re-authenticating: status %d", status)
	}
}

func TestGoogleRefusesUnverifiedAndNeverLinksIntoPasswordAccounts(t *testing.T) {
	t.Parallel()
	e := newGoogleEnv(t, config.Config{})
	e.register("admin")
	e.register("alice")

	b := e.browser()
	e.expectRefused(t, b, e.signIn(t, b, loginOptions{claims: map[string]any{"email": "alice@example.com"}}), "link_required")
	for _, claims := range []map[string]any{
		{"email_verified": false},
		{"email_verified": nil},
		{"email": nil},
	} {
		b := e.browser()
		e.expectRefused(t, b, e.signIn(t, b, loginOptions{claims: claims}), "unverified")
	}
	if details := e.auditDetails(t, "auth.oidc_failed"); details["provider"] != "google" {
		t.Fatalf("failure audit: %v", details)
	}
}

func TestGoogleLinkFromTheProfileAndUnlink(t *testing.T) {
	t.Parallel()
	e := newGoogleEnv(t, config.Config{})
	e.register("admin")
	alice := e.register("alice")
	alice.noRedirects()

	authURL, status := e.startBound(t, alice, "/api/me/identities/google/link")
	if status != http.StatusOK {
		t.Fatalf("link start: status %d", status)
	}
	if got := e.callback(t, alice, e.authorize(t, alice, authURL, loginOptions{})); got != "/b/1?oidc_notice=linked" {
		t.Fatalf("link redirected to %q", got)
	}
	identities := alice.expect(http.StatusOK, "GET", "/api/me/identities", nil)["identities"].([]any)
	if len(identities) != 1 || identities[0].(obj)["provider"] != "google" || identities[0].(obj)["name"] != "Google" ||
		identities[0].(obj)["is_current"] != true || identities[0].(obj)["can_confirm_identity"] != true {
		t.Fatalf("identities: %v", identities)
	}
	if details := e.auditDetails(t, "oidc.linked"); details["provider"] != "google" {
		t.Fatalf("link audit: %v", details)
	}
	alice.expectStatus(http.StatusNoContent, "DELETE", "/api/me/identities/google", nil)
	if details := e.auditDetails(t, "oidc.unlinked"); details["provider"] != "google" {
		t.Fatalf("unlink audit: %v", details)
	}
}

func TestGoogleSettingsNeverShowTheSecretAndEnvironmentWins(t *testing.T) {
	t.Parallel()
	e := newEnvWithConfig(t, config.Config{RegistrationMode: config.RegistrationOpen, PublicURL: "http://lanes.test"})
	admin := e.register("admin")

	secret := "stored-google-secret"
	patched := admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"google_client_id": "google-client", "google_client_secret": secret})
	if patched["google_client_secret_set"] != true || patched["google_enabled"] != true || patched["google_client_id"] != "google-client" {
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
	if cleared := admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"google_client_secret": ""}); cleared["google_enabled"] != false {
		t.Fatalf("Google needs a secret: %v", cleared)
	}
	e.endSudo()
	admin.expectStatus(http.StatusForbidden, "PATCH", "/api/admin/settings", obj{"google_client_id": "other"})

	fixed := newGoogleEnv(t, config.Config{})
	fixedAdmin := fixed.register("admin")
	settings := fixedAdmin.expect(http.StatusOK, "GET", "/api/admin/settings", nil)
	if len(settings["google_env_fields"].([]any)) != 2 || settings["google_client_secret_set"] != true {
		t.Fatalf("settings: %v", settings)
	}
	fixedAdmin.expectStatus(http.StatusBadRequest, "PATCH", "/api/admin/settings", obj{"google_client_id": "x"})
}

func TestGoogleAndTheGenericProviderKeepSeparateIdentities(t *testing.T) {
	t.Parallel()
	generic := newFakeIdP(t)
	google := newFakeIdP(t)
	e := newEnvWithOptions(t, config.Config{
		RegistrationMode: config.RegistrationOpen, PublicURL: "http://lanes.test", OIDCIssuer: generic.server.URL, OIDCClientID: fakeClientID,
		OIDCClientSecret: fakeClientSecret, GoogleClientID: fakeClientID, GoogleClientSecret: fakeClientSecret,
	}, api.Options{PasswordCost: bcrypt.MinCost, NoWorkers: true, GoogleIssuer: google.server.URL})
	e.register("admin")
	viaGeneric := &oidcEnv{env: e, idp: generic}
	viaGoogle := &oidcEnv{env: e, idp: google, provider: "google"}

	// The same subject at two providers is two people.
	first := e.browser()
	second := e.browser()
	one := viaGeneric.expectSignedIn(t, first, viaGeneric.signIn(t, first, loginOptions{}))
	two := viaGoogle.expectSignedIn(t, second, viaGoogle.signIn(t, second, loginOptions{claims: map[string]any{"email": "other@example.com"}}))
	if one["id"] == two["id"] {
		t.Fatal("two providers share an account through the same subject")
	}
	if providers := e.newClient().expect(http.StatusOK, "GET", "/api/auth/registration", nil)["login_providers"].([]any); len(providers) != 2 {
		t.Fatalf("login providers: %v", providers)
	}
}

// Changing one provider's settings drops the logins on their way to that provider only.
func TestSavingProviderSettingsKeepsThePendingLoginsOfOtherProviders(t *testing.T) {
	t.Parallel()
	generic, google := newFakeIdP(t), newFakeIdP(t)
	e := newEnvWithOptions(t, config.Config{RegistrationMode: config.RegistrationOpen, PublicURL: "http://lanes.test"},
		api.Options{PasswordCost: bcrypt.MinCost, NoWorkers: true, GoogleIssuer: google.server.URL})
	admin := e.register("admin")
	admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{
		"oidc_issuer": generic.server.URL, "oidc_client_id": fakeClientID, "oidc_client_secret": fakeClientSecret,
		"google_client_id": fakeClientID, "google_client_secret": fakeClientSecret,
	})
	viaGeneric := &oidcEnv{env: e, idp: generic}
	viaGoogle := &oidcEnv{env: e, idp: google, provider: "google"}
	pending := func(provider string) (count int) {
		_ = e.pool.QueryRow(t.Context(), `SELECT count(*) FROM oidc_logins WHERE provider = $1`, provider).Scan(&count)
		return count
	}

	viaGeneric.startLogin(t, e.browser(), loginOptions{})
	viaGoogle.startLogin(t, e.browser(), loginOptions{})
	admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"oidc_name": "Renamed"})
	if pending("oidc") != 0 || pending("google") != 1 {
		t.Fatalf("after saving OIDC: %d OIDC and %d Google logins pending, want 0 and 1", pending("oidc"), pending("google"))
	}

	viaGeneric.startLogin(t, e.browser(), loginOptions{})
	admin.expect(http.StatusOK, "PATCH", "/api/admin/settings", obj{"google_client_id": "another-client"})
	if pending("oidc") != 1 || pending("google") != 0 {
		t.Fatalf("after saving Google: %d OIDC and %d Google logins pending, want 1 and 0", pending("oidc"), pending("google"))
	}
}
