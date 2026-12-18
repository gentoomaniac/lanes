package api

import (
	"cmp"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"
	"golang.org/x/oauth2"
)

// Login with an external identity provider (see "Login with OIDC" in docs/design.md). The
// providers are the generic OIDC one (`oidcProviderID`), Google (OIDC with a fixed issuer) and
// GitHub (OAuth2, see github.go); a provider has an id, a name for the button and a way to turn a
// callback into verified claims, and the identity table is keyed by that id.
const (
	oidcProviderID = "oidc"

	oidcCookie = "lanes_oidc"
	// oidcLoginTTL is how long a login may take at the provider (typing a password, a second factor).
	oidcLoginTTL = 10 * time.Minute
	// oidcRequestsPerAddressPerHour caps starts and callbacks together; a login is two requests.
	oidcRequestsPerAddressPerHour = 60
	oidcDiscoveryTTL              = time.Hour
	oidcDiscoveryFailureTTL       = 30 * time.Second
	oidcHTTPTimeout               = 10 * time.Second
	maxNextPathBytes              = 512
	// oidcMaxAuthAge is how old the sign-in at the provider may be to count as confirming the
	// identity, and oidcAuthSkew how far ahead of our clock its auth_time may be.
	oidcMaxAuthAge = 5 * time.Minute
	oidcAuthSkew   = time.Minute
)

// What a started login is for: signing in, adding the provider's account to the logged-in user,
// or confirming the logged-in user's identity again (sudo mode for accounts without a password).
const (
	purposeLogin  = "login"
	purposeLink   = "link"
	purposeReauth = "reauth"
)

// oidcFailure is the reason code the page shows after a failed login. The provider's own error
// text never goes into the address: anybody can link to the callback.
type oidcFailure string

func (f oidcFailure) Error() string { return string(f) }

const (
	oidcFailed       oidcFailure = "failed"
	oidcUnavailable  oidcFailure = "unavailable"
	oidcLimited      oidcFailure = "limited"
	oidcClosed       oidcFailure = "closed"
	oidcDeactivated  oidcFailure = "deactivated"
	oidcUnverified   oidcFailure = "unverified"
	oidcFirstLocal   oidcFailure = "first_account"
	oidcLinkRequired oidcFailure = "link_required"
	// oidcLinkNeedsCode is link_required for an account without a password that has two-step on.
	oidcLinkNeedsCode oidcFailure = "link_needs_code"
	oidcAlreadyLinked oidcFailure = "already_linked"
)

func (s *Server) registerOIDCRoutes() {
	s.routeOpen("GET /api/auth/oidc/start", s.startOIDCLogin)
	s.routeOpen("GET /api/auth/oidc/callback", s.finishOIDCLogin)
	s.routeAuthed("GET /api/me/identities", s.listIdentities)
	s.routeAuthed("DELETE /api/me/identities/{provider}", s.unlinkIdentity)
	s.routeAuthed("POST /api/me/identities/{provider}/link", s.startLinkIdentity)
	s.routeAuthed("POST /api/me/sudo/oidc", s.startOIDCReauth)
	s.registerGroupMappingRoutes()
}

// oidcDiscovery caches the discovery documents and keys of the issuers in use: the generic
// provider's and Google's. Each issuer has a lock of its own, so a provider that is slow or down
// holds up only its own logins.
type oidcDiscovery struct {
	// mu guards the map only and is never held while a document is fetched.
	mu       sync.Mutex
	byIssuer map[string]*issuerDiscovery
}

// issuerDiscovery is the cached answer for one issuer; its mutex is held during the fetch.
type issuerDiscovery struct {
	mu sync.Mutex
	// provider is read without the mutex by cached, which must not wait for a fetch.
	provider  atomic.Pointer[oidc.Provider]
	fetchedAt time.Time
	// failure is the last failed fetch, kept for oidcDiscoveryFailureTTL so that a provider that
	// is down is not asked again by every request.
	failure  error
	failedAt time.Time
}

func oidcContext(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(ctx, oidcHTTPTimeout)
	return oidc.ClientContext(ctx, &http.Client{Timeout: oidcHTTPTimeout}), cancel
}

// get returns the provider of the issuer, reading its .well-known document at most once an hour,
// or once in oidcDiscoveryFailureTTL while the provider does not answer.
func (d *oidcDiscovery) get(ctx context.Context, issuer string) (*oidc.Provider, error) {
	d.mu.Lock()
	if d.byIssuer == nil {
		d.byIssuer = map[string]*issuerDiscovery{}
	}
	entry := d.byIssuer[issuer]
	if entry == nil {
		entry = &issuerDiscovery{}
		d.byIssuer[issuer] = entry
	}
	d.mu.Unlock()

	entry.mu.Lock()
	defer entry.mu.Unlock()
	if provider := entry.provider.Load(); provider != nil && time.Since(entry.fetchedAt) < oidcDiscoveryTTL {
		return provider, nil
	}
	if entry.failure != nil && time.Since(entry.failedAt) < oidcDiscoveryFailureTTL {
		return nil, entry.failure
	}
	fetchCtx, cancel := oidcContext(ctx)
	defer cancel()
	provider, err := oidc.NewProvider(fetchCtx, issuer)
	if err != nil {
		// A caller that gave up says nothing about the provider.
		if ctx.Err() == nil {
			entry.failure, entry.failedAt = err, time.Now()
		}
		return nil, err
	}
	entry.provider.Store(provider)
	entry.fetchedAt, entry.failure = time.Now(), nil
	return provider, nil
}

// cached returns the provider of the issuer as it was last discovered, however long ago, and nil
// when it never was. It never waits for a fetch and never starts one: a sign-out must not depend
// on the provider answering.
func (d *oidcDiscovery) cached(issuer string) *oidc.Provider {
	d.mu.Lock()
	entry := d.byIssuer[issuer]
	d.mu.Unlock()
	if entry == nil {
		return nil
	}
	return entry.provider.Load()
}

func oauthConfig(settings providerSettings, endpoint oauth2.Endpoint) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     settings.ClientID,
		ClientSecret: settings.ClientSecret,
		Endpoint:     endpoint,
		RedirectURL:  settings.RedirectURL,
		Scopes:       strings.Fields(settings.Scopes),
	}
}

// safeNextPath returns next when it is a path of this site, else "/": anything with a scheme, a
// host or a leading "//" would send the freshly logged-in person to another site.
func safeNextPath(next string) string {
	if next == "" || len(next) > maxNextPathBytes || next[0] != '/' || strings.HasPrefix(next, "//") || strings.ContainsAny(next, `\`) {
		return "/"
	}
	if strings.IndexFunc(next, unicode.IsControl) >= 0 {
		return "/"
	}
	parsed, err := url.Parse(next)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" {
		return "/"
	}
	return next
}

// withQuery adds a parameter to a path of this site.
func withQuery(path, name, value string) string {
	separator := "?"
	if strings.Contains(path, "?") {
		separator = "&"
	}
	return path + separator + url.QueryEscape(name) + "=" + url.QueryEscape(value)
}

// failOIDCLogin sends the browser back with a reason code: to the login page for a login, to the
// page the person came from for a link or a re-authentication (the login page would bounce a
// logged-in person away).
func (s *Server) failOIDCLogin(w http.ResponseWriter, r *http.Request, providerID, purpose, next string, failure oidcFailure) {
	// Refusals by the rate limit are not recorded: whoever floods the limit would flood the log.
	if failure != oidcLimited {
		if purpose == purposeLogin {
			s.metrics.loginRan("oidc", "failure")
		}
		s.auditRefusal(r.Context(), auditEntry{Kind: auditOIDCFailed, Details: map[string]any{"provider": providerID, "purpose": purpose, "reason": string(failure)}})
	}
	if purpose == purposeLogin {
		target := "/login?oidc_error=" + url.QueryEscape(string(failure))
		// The login page names the provider and, after the password login, leads to its Link button.
		if failure == oidcLinkRequired && isLoginProvider(providerID) {
			target += "&oidc_provider=" + url.QueryEscape(providerID)
		}
		http.Redirect(w, r, target, http.StatusFound)
		return
	}
	http.Redirect(w, r, withQuery(safeNextPath(next), "oidc_error", string(failure)), http.StatusFound)
}

// takeOIDCRequest counts a start or callback against the client address.
func (s *Server) takeOIDCRequest(r *http.Request) bool {
	return s.oidcByAddress.allow(addressBucket(s.clientIP(r)), 1)
}

func (s *Server) startOIDCLogin(w http.ResponseWriter, r *http.Request, _ *user) error {
	query := r.URL.Query()
	providerID := query.Get("provider")
	if !s.takeOIDCRequest(r) {
		s.failOIDCLogin(w, r, "", purposeLogin, "", oidcLimited)
		return nil
	}
	if !isLoginProvider(providerID) {
		s.failOIDCLogin(w, r, "", purposeLogin, "", oidcUnavailable)
		return nil
	}
	authURL, err := s.beginOIDC(w, r, providerID, purposeLogin, "", query.Get("next"), inviteHash(query.Get("invite")), false)
	var failure oidcFailure
	if errors.As(err, &failure) {
		s.failOIDCLogin(w, r, providerID, purposeLogin, "", failure)
		return nil
	}
	if err != nil {
		return err
	}
	http.Redirect(w, r, authURL, http.StatusFound)
	return nil
}

type oidcStartRequest struct {
	Next string `json:"next" doc:"The path of this site to come back to."`
	// Provider only matters for a re-authentication, which has no provider in its path; empty is the generic OIDC one.
	Provider string `json:"provider,omitempty" doc:"The provider to confirm with (oidc or google); GitHub cannot confirm an identity."`
	// Code is only read when linking a provider to an account that has two-step verification on.
	Code string `json:"code,omitempty" doc:"A current code of the authenticator app or a recovery code. Linking a provider needs one while two-step verification is on."`
}

type oidcStartResponse struct {
	URL string `json:"url" doc:"Where to send the browser: the provider's sign-in page."`
}

// startLinkIdentity starts adding the provider's account to the logged-in user. It needs sudo
// mode: whoever links an account can sign in as the user from then on.
func (s *Server) startLinkIdentity(w http.ResponseWriter, r *http.Request, me *user) error {
	providerID := r.PathValue("provider")
	if !isLoginProvider(providerID) {
		return errNotFound
	}
	var body oidcStartRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	// Before the code is checked, so that a provider that is not available or a client over its
	// limit does not spend a right code.
	if !s.takeOIDCRequest(r) {
		return errTooManyRequests
	}
	settings, err := s.providerSettings(r.Context(), s.db, providerID)
	if err != nil {
		return err
	}
	if !settings.isEnabled() {
		return newError(http.StatusConflict, "single sign-on is not available")
	}
	isFactorChecked, err := s.checkCodeToLink(r, me, body.Code)
	if err != nil {
		return err
	}
	return s.startBoundOIDC(w, r, me, providerID, purposeLink, body, isFactorChecked)
}

// checkCodeToLink requires sudo and, while the account has two-step on, a session that passed the
// second step and a current code: a linked provider is a way in that skips the second step. It
// says whether a code was checked, which the link row records for the callback.
func (s *Server) checkCodeToLink(r *http.Request, me *user, typedCode string) (isFactorChecked bool, err error) {
	aead, err := s.twoFactorCipher(r.Context())
	if err != nil {
		return false, err
	}
	check := func() error {
		return s.inTxPlanned(r.Context(), txPlan{Users: rowLocks{me.ID: lockNoKeyUpdate}}, func(tx pgx.Tx) error {
			isFactorChecked = false
			if err := requireSudoTx(r, tx, me); err != nil {
				return err
			}
			isOn, err := twoFactorIsOn(r.Context(), tx, me.ID)
			if err != nil || !isOn {
				return err
			}
			if err := requireFactorSessionTx(r, tx, me); err != nil {
				return err
			}
			if typedCode == "" {
				return errCurrentCodeRequired
			}
			code, err := normalizeCode(typedCode)
			if err != nil {
				return err
			}
			if _, err := s.checkFactorCode(r.Context(), tx, me.ID, code, aead); err != nil {
				return err
			}
			isFactorChecked = true
			return nil
		})
	}
	// Without a code nothing is guessed; a code of an account without two-step is ignored.
	if typedCode == "" {
		err = check()
		return isFactorChecked, err
	}
	err = s.countingWrongCodes(r, me.ID, "link", check)
	return isFactorChecked, err
}

// startOIDCReauth starts signing in again at the provider, which opens the sudo window for an
// account that has no password to confirm.
func (s *Server) startOIDCReauth(w http.ResponseWriter, r *http.Request, me *user) error {
	var body oidcStartRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if !s.takeOIDCRequest(r) {
		return errTooManyRequests
	}
	return s.startBoundOIDC(w, r, me, "", purposeReauth, body, false)
}

// startBoundOIDC starts a link or a re-authentication; providerID is empty for the latter, which
// takes it from the body. isFactorChecked says a code of the second step authorised the link.
func (s *Server) startBoundOIDC(w http.ResponseWriter, r *http.Request, me *user, providerID, purpose string, body oidcStartRequest, isFactorChecked bool) error {
	if providerID == "" {
		providerID = cmp.Or(body.Provider, oidcProviderID)
	}
	if !isLoginProvider(providerID) {
		return badRequest("unknown provider")
	}
	authURL, err := s.beginOIDC(w, r, providerID, purpose, me.ID, body.Next, nil, isFactorChecked)
	var failure oidcFailure
	if errors.As(err, &failure) {
		return newError(http.StatusConflict, "single sign-on is not available")
	}
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, oidcStartResponse{URL: authURL})
	return nil
}

// beginOIDC stores the state of a login, sets the cookie that binds it to this browser and returns
// the provider's address to send the browser to. userID is the session's user for a link or a
// re-authentication.
func (s *Server) beginOIDC(w http.ResponseWriter, r *http.Request, providerID, purpose, userID, next string, invite []byte, isFactorChecked bool) (string, error) {
	settings, err := s.providerSettings(r.Context(), s.db, providerID)
	if err != nil {
		return "", err
	}
	if !settings.isEnabled() || (purpose == purposeReauth && !settings.canConfirmIdentity()) {
		return "", oidcUnavailable
	}
	endpoint, err := s.providerEndpoint(r.Context(), settings)
	if err != nil {
		providerFailure(log.Warn(), err).Str("provider", providerID).Msg("OIDC discovery failed")
		return "", oidcUnavailable
	}

	var secrets [3]string
	for i := range secrets {
		if secrets[i], err = newToken(); err != nil {
			return "", err
		}
	}
	cookieValue, state, nonce := secrets[0], secrets[1], secrets[2]
	verifier := oauth2.GenerateVerifier()
	if _, err = s.db.Exec(r.Context(), `DELETE FROM oidc_logins WHERE expires_at < now()`); err != nil {
		return "", err
	}
	// A link or re-authentication belongs to the session that started it, not only to its user:
	// the callback must find that same session alive. The foreign key makes the insert fail when
	// the session ended after it was read (a 404), so nothing can be started once a sign-out has run.
	var boundUser, boundSession *string
	if userID != "" {
		boundUser = &userID
		sessionID, err := currentSessionID(r, s.db, userID)
		if err != nil {
			return "", err
		}
		boundSession = &sessionID
	}
	_, err = s.db.Exec(r.Context(),
		`INSERT INTO oidc_logins (cookie_hash, provider, issuer, client_id, purpose, user_id, session_id, state, nonce, verifier, next_path, invite_hash, expires_at, factor_checked_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, now() + make_interval(secs => $13), CASE WHEN $14 THEN now() END)`,
		hashToken(cookieValue), providerID, settings.Issuer, settings.ClientID, purpose, boundUser, boundSession, state, nonce, verifier, safeNextPath(next), invite, oidcLoginTTL.Seconds(), isFactorChecked)
	if err != nil {
		return "", err
	}
	s.setOIDCCookie(w, cookieValue, int(oidcLoginTTL.Seconds()))
	options := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(verifier)}
	if settings.isOIDC() {
		options = append(options, oauth2.SetAuthURLParam("nonce", nonce))
	}
	if purpose == purposeReauth {
		// Ask for a fresh sign-in, whatever session the provider has; the callback checks auth_time.
		options = append(options, oauth2.SetAuthURLParam("prompt", "login"), oauth2.SetAuthURLParam("max_age", "0"))
	}
	return oauthConfig(settings, endpoint).AuthCodeURL(state, options...), nil
}

// setOIDCCookie binds a login to the browser that started it. SameSite=Lax still sends it on the
// redirect back from the provider, which is a top level navigation.
func (s *Server) setOIDCCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     oidcCookie,
		Value:    value,
		Path:     "/api/auth/oidc",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   s.cfg.SecureCookies(),
		SameSite: http.SameSiteLaxMode,
	})
}

// pendingOIDCLogin is the row of a login that went to the provider.
type pendingOIDCLogin struct {
	provider, issuer, clientID, purpose, state, nonce, verifier, nextPath string
	// userID is the logged-in user a link or re-authentication belongs to.
	userID *string
	// sessionID is the session that started it, which the callback needs alive (see beginOIDC).
	sessionID  *string
	inviteHash []byte
	expiresAt  time.Time
	// isFactorChecked says a code of the second step authorised the link when it was started.
	isFactorChecked bool
}

// takePendingOIDCLogin returns the login the browser's cookie belongs to and deletes it: a state
// works once.
func (s *Server) takePendingOIDCLogin(r *http.Request) (pendingOIDCLogin, bool, error) {
	cookie, err := r.Cookie(oidcCookie)
	if err != nil {
		return pendingOIDCLogin{}, false, nil
	}
	var p pendingOIDCLogin
	err = s.db.QueryRow(r.Context(),
		`DELETE FROM oidc_logins WHERE cookie_hash = $1
		 RETURNING provider, issuer, client_id, purpose, user_id, session_id, state, nonce, verifier, next_path, invite_hash, expires_at, factor_checked_at IS NOT NULL`, hashToken(cookie.Value)).
		Scan(&p.provider, &p.issuer, &p.clientID, &p.purpose, &p.userID, &p.sessionID, &p.state, &p.nonce, &p.verifier, &p.nextPath, &p.inviteHash, &p.expiresAt, &p.isFactorChecked)
	if errors.Is(err, pgx.ErrNoRows) {
		return pendingOIDCLogin{}, false, nil
	}
	return p, err == nil && time.Now().Before(p.expiresAt), err
}

// oidcClaims are the ID token claims Lanes uses.
type oidcClaims struct {
	Subject           string       `json:"sub"`
	Email             string       `json:"email"`
	EmailVerified     verifiedFlag `json:"email_verified"`
	Name              string       `json:"name"`
	PreferredUsername string       `json:"preferred_username"`
	Nonce             string       `json:"nonce"`
	// AuthTime is when the person signed in at the provider, in Unix seconds; 0 when absent.
	AuthTime int64 `json:"auth_time"`
	// SessionID is the provider's own session of the person (sid); empty when it names none.
	SessionID string `json:"sid"`
	// IssuedAt and IDToken are taken from the verified token, not decoded from its claims; only
	// the OIDC providers have them. The token is kept for the sign-out, see recordSessionOIDC.
	IssuedAt time.Time `json:"-"`
	IDToken  string    `json:"-"`
	// Groups is read only for a login with the generic provider while oidc_groups_claim is set.
	Groups claimedGroups `json:"-"`
}

// isFreshSignIn tells whether the person signed in at the provider just now. A login through a
// session the provider kept from long ago, or one without an auth_time, proves nothing new.
func (c oidcClaims) isFreshSignIn() bool {
	if c.AuthTime == 0 {
		return false
	}
	age := time.Since(time.Unix(c.AuthTime, 0))
	return age <= oidcMaxAuthAge && age >= -oidcAuthSkew
}

// verifiedFlag reads email_verified, which some providers send as the string "true".
type verifiedFlag bool

func (v *verifiedFlag) UnmarshalJSON(raw []byte) error {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		*v = verifiedFlag(text == "true")
		return nil
	}
	var flag bool
	err := json.Unmarshal(raw, &flag)
	*v = verifiedFlag(flag)
	return err
}

// verifiedOIDCClaims exchanges the code and checks the ID token: signature (the provider's keys),
// issuer, audience, expiry, and that the nonce is the one of this login. A re-authentication
// also needs a sign-in at the provider that happened just now (see isFreshSignIn).
func verifiedOIDCClaims(ctx context.Context, settings providerSettings, provider *oidc.Provider, pending pendingOIDCLogin, code string) (oidcClaims, error) {
	ctx, cancel := oidcContext(ctx)
	defer cancel()
	token, err := oauthConfig(settings, provider.Endpoint()).Exchange(ctx, code, oauth2.VerifierOption(pending.verifier))
	if err != nil {
		return oidcClaims{}, err
	}
	rawIDToken, _ := token.Extra("id_token").(string)
	if rawIDToken == "" {
		return oidcClaims{}, claimsRefusal("the token response has no id_token")
	}
	idToken, err := provider.Verifier(&oidc.Config{ClientID: settings.ClientID}).Verify(ctx, rawIDToken)
	if err != nil {
		return oidcClaims{}, err
	}
	var claims oidcClaims
	if err := idToken.Claims(&claims); err != nil {
		return oidcClaims{}, err
	}
	claims.IssuedAt, claims.IDToken = idToken.IssuedAt, rawIDToken
	if pending.purpose == purposeLogin && settings.syncsGroups() {
		var allClaims map[string]json.RawMessage
		if err := idToken.Claims(&allClaims); err != nil {
			return oidcClaims{}, err
		}
		claims.Groups = readGroupsClaim(allClaims, settings.GroupsClaim)
	}
	if subtle.ConstantTimeCompare([]byte(claims.Nonce), []byte(pending.nonce)) != 1 {
		return oidcClaims{}, claimsRefusal("the nonce of the ID token is not the one of this login")
	}
	if claims.Subject == "" {
		return oidcClaims{}, claimsRefusal("the ID token has no subject")
	}
	if pending.purpose == purposeReauth && !claims.isFreshSignIn() {
		return oidcClaims{}, claimsRefusal("the sign-in at the provider is not recent")
	}
	claims.Email = normalizeEmail(claims.Email)
	return claims, nil
}

func (s *Server) finishOIDCLogin(w http.ResponseWriter, r *http.Request, _ *user) error {
	if !s.takeOIDCRequest(r) {
		s.failOIDCLogin(w, r, "", purposeLogin, "", oidcLimited)
		return nil
	}
	pending, isValid, err := s.takePendingOIDCLogin(r)
	s.setOIDCCookie(w, "", -1)
	if err != nil {
		return err
	}
	query := r.URL.Query()
	if !isValid || subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(pending.state)) != 1 {
		s.failOIDCLogin(w, r, "", purposeLogin, "", oidcFailed)
		return nil
	}
	fail := func(failure oidcFailure) {
		s.failOIDCLogin(w, r, pending.provider, pending.purpose, pending.nextPath, failure)
	}
	if providerError := query.Get("error"); providerError != "" {
		log.Warn().Str("provider", pending.provider).Str("oauth_error", allowlistedOAuthError(providerError)).Msg("OIDC provider refused the login")
		fail(oidcFailed)
		return nil
	}
	if !isLoginProvider(pending.provider) {
		fail(oidcUnavailable)
		return nil
	}
	settings, err := s.providerSettings(r.Context(), s.db, pending.provider)
	if err != nil {
		return err
	}
	// A login that started under other settings is not finished under these: whoever knew the
	// state of the old provider could otherwise answer with a code of the new one.
	if !settings.isEnabled() || pending.issuer != settings.Issuer || pending.clientID != settings.ClientID {
		fail(oidcUnavailable)
		return nil
	}
	claims, err := s.providerClaims(r.Context(), settings, pending, query.Get("code"))
	if errors.Is(err, errProviderUnavailable) {
		providerFailure(log.Warn(), err).Str("provider", settings.ID).Msg("OIDC discovery failed")
		fail(oidcUnavailable)
		return nil
	}
	if err != nil {
		providerFailure(log.Warn(), err).Str("provider", settings.ID).Msg("OIDC login refused")
		fail(oidcFailed)
		return nil
	}

	// The user is found by the provider's identity or the address, which is read without a lock to
	// plan: the user row comes before the invite's team, and is checked again under the locks.
	// Linking and re-authenticating lock the person's row for update at once: it is what they
	// take later, and a share lock upgraded to it deadlocks with a concurrent sudo.
	var plannedUserID string
	var plannedSync groupSyncPlan
	plan := func() (txPlan, error) {
		var err error
		if plannedUserID, err = s.oidcUserToLock(r.Context(), pending, settings, claims); err != nil {
			return txPlan{}, err
		}
		plan, err := s.signupPlan(r.Context(), pending.inviteHash)
		if err != nil {
			return txPlan{}, err
		}
		if plannedUserID != "" {
			plan.Users = rowLocks{plannedUserID: lockNoKeyUpdate}
		}
		if pending.purpose != purposeLogin {
			return plan, nil
		}
		plan, plannedSync, err = s.planGroupSync(r.Context(), plan, settings, claims, plannedUserID)
		return plan, err
	}
	err = s.inTxReplanned(withoutAuthentication(r.Context()), plan, func(tx pgx.Tx) error {
		switch pending.purpose {
		case purposeLink:
			if err := s.linkIdentity(r, tx, settings, claims, *pending.userID, *pending.sessionID, pending.isFactorChecked); err != nil {
				return err
			}
			return s.requireSettingsInForce(r.Context(), tx, settings)
		case purposeReauth:
			return s.reauthenticate(w, r, tx, settings, claims, *pending.userID, *pending.sessionID)
		}
		userID, err := s.userOfIdentity(r.Context(), tx, settings, claims, pending.inviteHash, plannedUserID)
		if err != nil {
			return err
		}
		session, err := createSession(r.Context(), tx, userID, s.sessionOriginOf(r, settings.ID))
		if err != nil {
			return err
		}
		err = recordAudit(r.Context(), tx, auditEntry{
			ActorID: userID, Kind: auditLogin, TargetType: auditTargetUser, TargetID: userID,
			Details: map[string]any{"method": "oidc", "provider": settings.ID},
		})
		if err != nil {
			return err
		}
		// Signing in at the provider just now counts as confirming the identity, like typing the
		// password for the sudo window; a login the provider answered from an old session of
		// its own does not.
		if claims.isFreshSignIn() {
			if _, err = tx.Exec(r.Context(), `UPDATE sessions SET sudo_until = now() + make_interval(secs => $2) WHERE token_hash = $1`,
				hashToken(session.token), sudoWindow.Seconds()); err != nil {
				return err
			}
		}
		if err := s.requireSettingsInForce(r.Context(), tx, settings); err != nil {
			return err
		}
		isAdminSession, err := s.syncGroups(r, tx, settings, claims, userID, plannedSync)
		if err != nil {
			return err
		}
		if err := s.recordSessionOIDC(r.Context(), tx, settings, claims, session.token, isAdminSession); err != nil {
			return err
		}
		s.setSessionCookie(w, session.token, session.expires)
		return nil
	})
	var failure oidcFailure
	if errors.As(err, &failure) {
		fail(failure)
		return nil
	}
	// The plan kept going stale, or the invite's team is gone: the browser gets the failure
	// redirect, not a page of JSON.
	if errors.Is(err, errPlanStale) || errors.Is(err, errNotFound) {
		fail(oidcFailed)
		return nil
	}
	if err != nil {
		return err
	}
	if pending.purpose == purposeLogin {
		s.metrics.loginRan("oidc", "success")
	}
	next := pending.nextPath
	if pending.purpose == purposeLink {
		next = withQuery(next, "oidc_notice", "linked")
	}
	http.Redirect(w, r, next, http.StatusFound)
	return nil
}
