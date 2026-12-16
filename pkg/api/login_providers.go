package api

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog"
	"golang.org/x/oauth2"
)

// The login providers (see "Login with OIDC" in docs/design.md). Google is OIDC with a fixed
// issuer, so it takes the generic flow with only a client id and secret to configure; GitHub is
// OAuth2 and has its own claims in github.go.
const (
	googleProviderID = "google"
	// defaultGoogleIssuer is Google's OIDC issuer; Options.GoogleIssuer replaces it in tests.
	defaultGoogleIssuer = "https://accounts.google.com"
	googleScopes        = "openid email profile"
	googleName          = "Google"
)

// loginProviderIDs are the providers in the order the login page lists them.
var loginProviderIDs = []string{oidcProviderID, googleProviderID, githubProviderID}

func isLoginProvider(id string) bool { return slices.Contains(loginProviderIDs, id) }

// errProviderUnavailable means the provider's endpoints could not be reached or read.
var errProviderUnavailable = errors.New("the provider is not available")

// claimsRefusal is an error whose text is ours and safe to log. Everything else a provider
// exchange returns can carry the provider's raw answer (oauth2.RetrieveError holds the response
// body, which may echo codes, tokens or secrets), so providerFailure never logs it.
type claimsRefusal string

func (r claimsRefusal) Error() string { return string(r) }

// oauthErrorCodes are the error codes of RFC 6749 sections 4.1.2.1 and 5.2 (plus the
// OIDC ones a provider may answer with at the authorize step), the only provider text that is logged.
var oauthErrorCodes = []string{
	"invalid_request", "unauthorized_client", "access_denied", "unsupported_response_type", "invalid_scope",
	"server_error", "temporarily_unavailable", "invalid_client", "invalid_grant", "unsupported_grant_type",
	"login_required", "consent_required", "interaction_required", "account_selection_required",
}

func allowlistedOAuthError(code string) string {
	if slices.Contains(oauthErrorCodes, code) {
		return code
	}
	return "other"
}

// providerFailure adds to a log event what may be said about a failed provider exchange: a fixed
// reason, the HTTP status and an allowlisted OAuth error code, never the error text.
func providerFailure(event *zerolog.Event, err error) *zerolog.Event {
	var retrieve *oauth2.RetrieveError
	var refusal claimsRefusal
	switch {
	case errors.As(err, &retrieve):
		event = event.Str("reason", "token_exchange_failed").Str("oauth_error", allowlistedOAuthError(retrieve.ErrorCode))
		if retrieve.Response != nil {
			event = event.Int("status", retrieve.Response.StatusCode)
		}
		return event
	case errors.As(err, &refusal):
		return event.Str("reason", string(refusal))
	case errors.Is(err, errProviderUnavailable):
		return event.Str("reason", "provider_unreachable")
	}
	return event.Str("reason", "invalid_provider_answer")
}

// providerSettings are the settings of one login provider in force, whichever kind it is.
type providerSettings struct {
	ID           string
	Name         string
	Issuer       string
	ClientID     string
	ClientSecret string
	Scopes       string
	// RedirectURL is empty without a public URL.
	RedirectURL string
}

// isEnabled tells whether the login button can work. The client secret is optional for the
// generic provider (a public client uses PKCE alone); Google always has one.
func (p providerSettings) isEnabled() bool {
	hasSecret := p.ClientSecret != "" || p.ID == oidcProviderID
	return p.Issuer != "" && p.ClientID != "" && p.RedirectURL != "" && hasSecret
}

// isOIDC is true for the providers that answer with an ID token: signature, nonce and auth_time
// are checked on it. GitHub is plain OAuth2.
func (p providerSettings) isOIDC() bool { return p.ID != githubProviderID }

// canConfirmIdentity tells whether a sign-in at the provider proves the person is at the
// keyboard now (OIDC: prompt=login and auth_time), which sudo mode needs.
func (p providerSettings) canConfirmIdentity() bool { return p.isOIDC() }

// providerSettings returns the settings of a provider; id must be one of loginProviderIDs.
func (s *Server) providerSettings(ctx context.Context, q rowQuerier, id string) (providerSettings, error) {
	switch id {
	case oidcProviderID:
		o, err := s.loadOIDCSettings(ctx, q)
		return providerSettings{
			ID: id, Name: o.Name, Issuer: o.Issuer, ClientID: o.ClientID, ClientSecret: o.ClientSecret,
			Scopes: o.Scopes, RedirectURL: o.redirectURL(),
		}, err
	case googleProviderID, githubProviderID:
		provider, _, err := s.loadClientProvider(ctx, q, id)
		return provider, err
	}
	return providerSettings{}, errNotFound
}

// loadClientProvider reads the client settings of Google or GitHub once and returns them both as
// the provider's settings and as they are stored, with the fields the environment fixes.
func (s *Server) loadClientProvider(ctx context.Context, q rowQuerier, id string) (providerSettings, clientSettings, error) {
	if id == googleProviderID {
		c, err := s.loadClientSettings(ctx, q, id, s.cfg.GoogleClientID, s.cfg.GoogleClientSecret)
		return providerSettings{
			ID: id, Name: googleName, Issuer: s.googleIssuer, ClientID: c.ClientID, ClientSecret: c.ClientSecret,
			Scopes: googleScopes, RedirectURL: callbackURL(c.PublicURL),
		}, c, err
	}
	c, err := s.loadClientSettings(ctx, q, id, s.cfg.GitHubClientID, s.cfg.GitHubClientSecret)
	return providerSettings{
		ID: id, Name: githubName, Issuer: githubIssuer, ClientID: c.ClientID, ClientSecret: c.ClientSecret,
		Scopes: githubScopes, RedirectURL: callbackURL(c.PublicURL),
	}, c, err
}

// providerEndpoint returns where the browser authorizes and the code is exchanged.
func (s *Server) providerEndpoint(ctx context.Context, settings providerSettings) (oauth2.Endpoint, error) {
	if !settings.isOIDC() {
		return s.github.oauthEndpoint(), nil
	}
	provider, err := s.oidcDiscovery.get(ctx, settings.Issuer)
	if err != nil {
		return oauth2.Endpoint{}, errors.Join(errProviderUnavailable, err)
	}
	return provider.Endpoint(), nil
}

// providerClaims exchanges the code of a login and returns the verified claims of the person.
func (s *Server) providerClaims(ctx context.Context, settings providerSettings, pending pendingOIDCLogin, code string) (oidcClaims, error) {
	if !settings.isOIDC() {
		return s.githubClaims(ctx, settings, pending, code)
	}
	provider, err := s.oidcDiscovery.get(ctx, settings.Issuer)
	if err != nil {
		return oidcClaims{}, errors.Join(errProviderUnavailable, err)
	}
	return verifiedOIDCClaims(ctx, settings, provider, pending, code)
}

// loginProvider is what the login page needs to draw a button.
type loginProvider struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// loginProviders lists the providers people can sign in with.
func (s *Server) loginProviders(ctx context.Context, q rowQuerier) ([]loginProvider, error) {
	providers := []loginProvider{}
	for _, id := range loginProviderIDs {
		settings, err := s.providerSettings(ctx, q, id)
		if err != nil {
			return nil, err
		}
		if settings.isEnabled() {
			providers = append(providers, loginProvider{ID: id, Name: settings.Name})
		}
	}
	return providers, nil
}

// describeIdentity fills in the provider's name and whether the identity can still log in; the
// settings of each provider are read once, into providers.
func (s *Server) describeIdentity(ctx context.Context, providers map[string]providerSettings, i *identity, issuer string) error {
	settings, isKnown := providers[i.Provider]
	if !isKnown && isLoginProvider(i.Provider) {
		var err error
		if settings, err = s.providerSettings(ctx, s.db, i.Provider); err != nil {
			return err
		}
		providers[i.Provider] = settings
	}
	i.Name = cmp.Or(settings.Name, i.Provider)
	i.IsCurrent = settings.Issuer != "" && issuer == settings.Issuer
	i.CanConfirmIdentity = settings.canConfirmIdentity()
	return nil
}

func clientSettingKey(provider, field string) string { return provider + "_" + field }

// clientSettings are the client id and secret of Google (and GitHub), whose endpoints are fixed.
type clientSettings struct {
	ClientID     string
	ClientSecret string
	// EnvFields names the fields (client_id, client_secret) that the environment fixes.
	EnvFields []string
	PublicURL string
}

// loadClientSettings reads the client id and secret of a provider with a fixed issuer: the keys of
// the server_settings table are "<provider>_client_id" and "<provider>_client_secret".
func (s *Server) loadClientSettings(ctx context.Context, q rowQuerier, provider, envID, envSecret string) (clientSettings, error) {
	c := clientSettings{EnvFields: []string{}}
	for _, field := range []struct {
		name    string
		into    *string
		fromEnv string
	}{
		{"client_id", &c.ClientID, envID},
		{"client_secret", &c.ClientSecret, envSecret},
	} {
		if field.fromEnv != "" {
			*field.into = field.fromEnv
			c.EnvFields = append(c.EnvFields, field.name)
			continue
		}
		var err error
		if *field.into, err = getSetting(ctx, q, clientSettingKey(provider, field.name), ""); err != nil {
			return clientSettings{}, err
		}
	}
	mail, err := s.loadMailSettings(ctx, q)
	c.PublicURL = mail.PublicURL
	return c, err
}

// clientPatch holds the fields of PATCH /api/admin/settings for one provider with a fixed issuer;
// nil fields stay as they are.
type clientPatch struct {
	ClientID     *string
	ClientSecret *string
}

// googlePatch and githubPatch are their parts of the request body; the conversion to clientPatch
// drops the tags.
type googlePatch struct {
	ClientID     *string `json:"google_client_id"`
	ClientSecret *string `json:"google_client_secret"`
}

type githubPatch struct {
	ClientID     *string `json:"github_client_id"`
	ClientSecret *string `json:"github_client_secret"`
}

func (p clientPatch) isChanging() bool { return p.ClientID != nil || p.ClientSecret != nil }

// validate trims the fields in place and refuses what cannot work.
func (p clientPatch) validate(provider string) error {
	for _, text := range []*string{p.ClientID, p.ClientSecret} {
		if text == nil {
			continue
		}
		*text = strings.TrimSpace(*text)
		if len(*text) > maxOIDCFieldBytes || strings.IndexFunc(*text, unicode.IsControl) >= 0 {
			return badRequest(provider + " settings must be short and contain no control characters")
		}
	}
	return nil
}

// refuseEnvFields fails for a field the environment fixes, so that an admin does not store a
// value that would never take effect.
func (p clientPatch) refuseEnvFields(provider string, envFields []string) error {
	for _, field := range []struct {
		name  string
		isSet bool
	}{
		{"client_id", p.ClientID != nil},
		{"client_secret", p.ClientSecret != nil},
	} {
		if field.isSet && slices.Contains(envFields, field.name) {
			return badRequest(provider + "_" + field.name + " is set by the environment and cannot be changed here")
		}
	}
	return nil
}

// store writes the fields that are set. Logins that are on their way to a provider are dropped,
// like in oidcPatch.store: they started under the old settings.
func (p clientPatch) store(ctx context.Context, tx pgx.Tx, provider, userID string) error {
	if p.isChanging() {
		if _, err := tx.Exec(ctx, `DELETE FROM oidc_logins WHERE provider = $1`, provider); err != nil {
			return err
		}
	}
	for _, field := range []struct {
		key   string
		value *string
	}{
		{clientSettingKey(provider, "client_id"), p.ClientID},
		{clientSettingKey(provider, "client_secret"), p.ClientSecret},
	} {
		if field.value == nil {
			continue
		}
		if err := setSetting(ctx, tx, field.key, *field.value, userID); err != nil {
			return err
		}
	}
	return nil
}
