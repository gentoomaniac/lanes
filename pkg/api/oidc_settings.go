package api

import (
	"context"
	"net/url"
	"strconv"
	"strings"
)

// Keys of the server_settings table for single sign-on with OIDC.
const (
	settingOIDCIssuer       = "oidc_issuer"
	settingOIDCClientID     = "oidc_client_id"
	settingOIDCClientSecret = "oidc_client_secret"
	settingOIDCName         = "oidc_name"
	settingOIDCScopes       = "oidc_scopes"
	settingOIDCRPLogout     = "oidc_rp_logout"
	settingOIDCGroupsClaim  = "oidc_groups_claim"

	settingOIDCGroupsGrantAdmin = "oidc_groups_grant_admin"

	defaultOIDCName   = "SSO"
	defaultOIDCScopes = "openid email profile"
	maxOIDCNameRunes  = 40
	// maxGroupsClaimBytes is the longest name of the claim that holds the groups.
	maxGroupsClaimBytes = 100
)

// oidcCallbackPath is appended to the public URL to get the redirect address the provider is
// told to use; it has to be registered there as it is.
const oidcCallbackPath = "/api/auth/oidc/callback"

// oidcPostLogoutPath is appended to the public URL to get the one address the provider sends the
// browser to after signing it out; it has to be registered there as it is.
const oidcPostLogoutPath = "/login"

// oidcSettings are the OIDC provider settings in force. ClientSecret is write-only: it never
// appears in JSON.
type oidcSettings struct {
	Issuer       string `json:"oidc_issuer"`
	ClientID     string `json:"oidc_client_id"`
	ClientSecret string `json:"-"`
	Name         string `json:"oidc_name"`
	Scopes       string `json:"oidc_scopes"`
	// RPLogout makes a logout from Lanes end the session at the provider too (see
	// "Single logout" in docs/design.md).
	RPLogout bool `json:"oidc_rp_logout"`
	// GroupsClaim names the claim of the ID token that holds the person's groups; empty is off.
	// It has no environment variable: a value the environment fixes could not be switched off in
	// the page, and switching it off takes rights away (see "Group claims" in docs/design.md).
	GroupsClaim string `json:"oidc_groups_claim"`
	// GroupsGrantAdmin lets a group mapping make people instance admins, in sessions made with
	// this provider. It has no environment variable either.
	GroupsGrantAdmin bool `json:"oidc_groups_grant_admin"`
	// EnvFields names the fields (issuer, client_id, client_secret, name, scopes, rp_logout) that
	// the environment fixes; the admin page cannot change them.
	EnvFields []string `json:"oidc_env_fields"`
	// PublicURL is where the redirect address starts; without it single sign-on stays off.
	PublicURL string `json:"-"`
}

// isEnabled tells whether the login button can work: the provider is named and the redirect
// address is known. The client secret is optional (a public client uses PKCE alone).
func (o oidcSettings) isEnabled() bool {
	return o.Issuer != "" && o.ClientID != "" && o.PublicURL != ""
}

// redirectURL is the address the provider sends people back to; empty without a public URL.
func (o oidcSettings) redirectURL() string { return callbackURL(o.PublicURL) }

// callbackURL is the redirect address of every provider: one callback finds the login by its cookie.
func callbackURL(publicURL string) string {
	if publicURL == "" {
		return ""
	}
	return publicURL + oidcCallbackPath
}

// postLogoutURL is where the provider sends the browser after signing it out; empty without a
// public URL. It is a constant of the instance, never taken from a request.
func postLogoutURL(publicURL string) string {
	if publicURL == "" {
		return ""
	}
	return publicURL + oidcPostLogoutPath
}

func (s *Server) loadOIDCSettings(ctx context.Context, q querier) (oidcSettings, error) {
	var o oidcSettings
	var rpLogout, groupsGrantAdmin string
	var err error
	o.EnvFields, err = loadProviderFields(ctx, q, []loadedField{
		{"issuer", settingOIDCIssuer, &o.Issuer, s.cfg.OIDCIssuer},
		{"client_id", settingOIDCClientID, &o.ClientID, s.cfg.OIDCClientID},
		{"client_secret", settingOIDCClientSecret, &o.ClientSecret, s.cfg.OIDCClientSecret},
		{"name", settingOIDCName, &o.Name, s.cfg.OIDCName},
		{"scopes", settingOIDCScopes, &o.Scopes, s.cfg.OIDCScopes},
		{"rp_logout", settingOIDCRPLogout, &rpLogout, s.cfg.OIDCRPLogout},
		{"groups_claim", settingOIDCGroupsClaim, &o.GroupsClaim, ""},
		{"groups_grant_admin", settingOIDCGroupsGrantAdmin, &groupsGrantAdmin, ""},
	})
	if err != nil {
		return oidcSettings{}, err
	}
	o.RPLogout = rpLogout == "true"
	o.GroupsGrantAdmin = groupsGrantAdmin == "true"
	if o.Name == "" {
		o.Name = defaultOIDCName
	}
	if o.Scopes == "" {
		o.Scopes = defaultOIDCScopes
	}
	mail, err := s.loadMailSettings(ctx, q)
	o.PublicURL = mail.PublicURL
	return o, err
}

// oidcPatch holds the OIDC fields of PATCH /api/admin/settings; nil fields stay as they are.
type oidcPatch struct {
	Issuer       *string `json:"oidc_issuer"`
	ClientID     *string `json:"oidc_client_id"`
	ClientSecret *string `json:"oidc_client_secret"`
	Name         *string `json:"oidc_name"`
	Scopes       *string `json:"oidc_scopes"`
	RPLogout     *bool   `json:"oidc_rp_logout"`
	GroupsClaim  *string `json:"oidc_groups_claim"`

	GroupsGrantAdmin *bool `json:"oidc_groups_grant_admin"`
}

// provider is the patch in the shape every login provider's settings share.
func (p oidcPatch) provider() providerPatch {
	// The provider fields are text, the switch is stored as "true" or "false".
	var rpLogout, groupsGrantAdmin *string
	if p.RPLogout != nil {
		rpLogout = new(strconv.FormatBool(*p.RPLogout))
	}
	if p.GroupsGrantAdmin != nil {
		groupsGrantAdmin = new(strconv.FormatBool(*p.GroupsGrantAdmin))
	}
	return providerPatch{providerID: oidcProviderID, label: "OIDC", fields: []patchedField{
		{"issuer", settingOIDCIssuer, p.Issuer},
		{"client_id", settingOIDCClientID, p.ClientID},
		{"client_secret", settingOIDCClientSecret, p.ClientSecret},
		{"name", settingOIDCName, p.Name},
		{"scopes", settingOIDCScopes, p.Scopes},
		{"rp_logout", settingOIDCRPLogout, rpLogout},
		{"groups_claim", settingOIDCGroupsClaim, p.GroupsClaim},
		{"groups_grant_admin", settingOIDCGroupsGrantAdmin, groupsGrantAdmin},
	}}
}

// validate trims the fields in place and refuses what cannot work. The issuer is kept exactly as
// typed (no trailing slash is cut): the provider's tokens name it character for character.
func (p *oidcPatch) validate() error {
	if err := p.provider().trim(); err != nil {
		return err
	}
	if p.Issuer != nil && *p.Issuer != "" {
		parsed, err := url.Parse(*p.Issuer)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.RawQuery != "" || parsed.Fragment != "" {
			return badRequest("oidc_issuer must be an http or https address such as https://id.example.com")
		}
	}
	if p.Name != nil && len([]rune(*p.Name)) > maxOIDCNameRunes {
		return badRequest("oidc_name must be at most 40 characters")
	}
	if p.GroupsClaim != nil && (len(*p.GroupsClaim) > maxGroupsClaimBytes || strings.ContainsAny(*p.GroupsClaim, " \t")) {
		return badRequest("oidc_groups_claim must be a claim name of at most 100 bytes without spaces")
	}
	if p.Scopes != nil && *p.Scopes != "" && !strings.Contains(" "+*p.Scopes+" ", " openid ") {
		return badRequest("oidc_scopes must include openid")
	}
	return nil
}
