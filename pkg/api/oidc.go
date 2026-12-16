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
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/rs/zerolog/log"
	"golang.org/x/oauth2"

	"github.com/gentoomaniac/lanes/pkg/config"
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
	oidcFailed        oidcFailure = "failed"
	oidcUnavailable   oidcFailure = "unavailable"
	oidcLimited       oidcFailure = "limited"
	oidcClosed        oidcFailure = "closed"
	oidcDeactivated   oidcFailure = "deactivated"
	oidcUnverified    oidcFailure = "unverified"
	oidcFirstLocal    oidcFailure = "first_account"
	oidcLinkRequired  oidcFailure = "link_required"
	oidcAlreadyLinked oidcFailure = "already_linked"
)

func (s *Server) registerOIDCRoutes() {
	s.routeOpen("GET /api/auth/oidc/start", s.startOIDCLogin)
	s.routeOpen("GET /api/auth/oidc/callback", s.finishOIDCLogin)
	s.routeAuthed("GET /api/me/identities", s.listIdentities)
	s.routeAuthed("DELETE /api/me/identities/{provider}", s.unlinkIdentity)
	s.routeAuthed("POST /api/me/identities/{provider}/link", s.startLinkIdentity)
	s.routeAuthed("POST /api/me/sudo/oidc", s.startOIDCReauth)
}

// oidcDiscovery caches the discovery documents and keys of the issuers in use: the generic
// provider's and Google's.
type oidcDiscovery struct {
	mu       sync.Mutex
	byIssuer map[string]discoveredProvider
}

type discoveredProvider struct {
	provider  *oidc.Provider
	fetchedAt time.Time
}

func oidcContext(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(ctx, oidcHTTPTimeout)
	return oidc.ClientContext(ctx, &http.Client{Timeout: oidcHTTPTimeout}), cancel
}

// get returns the provider of the issuer, reading its .well-known document at most once an hour.
func (d *oidcDiscovery) get(ctx context.Context, issuer string) (*oidc.Provider, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if cached, ok := d.byIssuer[issuer]; ok && time.Since(cached.fetchedAt) < oidcDiscoveryTTL {
		return cached.provider, nil
	}
	ctx, cancel := oidcContext(ctx)
	defer cancel()
	provider, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		return nil, err
	}
	if d.byIssuer == nil {
		d.byIssuer = map[string]discoveredProvider{}
	}
	d.byIssuer[issuer] = discoveredProvider{provider: provider, fetchedAt: time.Now()}
	return provider, nil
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
	authURL, err := s.beginOIDC(w, r, providerID, purposeLogin, "", query.Get("next"), inviteHash(query.Get("invite")))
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
	if err := s.inTx(r.Context(), func(tx pgx.Tx) error { return requireSudoTx(r, tx, me) }); err != nil {
		return err
	}
	return s.startBoundOIDC(w, r, me, providerID, purposeLink)
}

// startOIDCReauth starts signing in again at the provider, which opens the sudo window for an
// account that has no password to confirm.
func (s *Server) startOIDCReauth(w http.ResponseWriter, r *http.Request, me *user) error {
	return s.startBoundOIDC(w, r, me, "", purposeReauth)
}

// startBoundOIDC starts a link or a re-authentication; providerID is empty for the latter, which
// takes it from the body.
func (s *Server) startBoundOIDC(w http.ResponseWriter, r *http.Request, me *user, providerID, purpose string) error {
	var body oidcStartRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if providerID == "" {
		providerID = cmp.Or(body.Provider, oidcProviderID)
	}
	if !isLoginProvider(providerID) {
		return badRequest("unknown provider")
	}
	if !s.takeOIDCRequest(r) {
		return errTooManyRequests
	}
	authURL, err := s.beginOIDC(w, r, providerID, purpose, me.ID, body.Next, nil)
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
func (s *Server) beginOIDC(w http.ResponseWriter, r *http.Request, providerID, purpose, userID, next string, invite []byte) (string, error) {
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
		`INSERT INTO oidc_logins (cookie_hash, provider, issuer, client_id, purpose, user_id, session_id, state, nonce, verifier, next_path, invite_hash, expires_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, now() + make_interval(secs => $13))`,
		hashToken(cookieValue), providerID, settings.Issuer, settings.ClientID, purpose, boundUser, boundSession, state, nonce, verifier, safeNextPath(next), invite, oidcLoginTTL.Seconds())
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
		 RETURNING provider, issuer, client_id, purpose, user_id, session_id, state, nonce, verifier, next_path, invite_hash, expires_at`, hashToken(cookie.Value)).
		Scan(&p.provider, &p.issuer, &p.clientID, &p.purpose, &p.userID, &p.sessionID, &p.state, &p.nonce, &p.verifier, &p.nextPath, &p.inviteHash, &p.expiresAt)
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
	plan := func() (txPlan, error) {
		var err error
		if plannedUserID, err = s.oidcUserToLock(r.Context(), pending, settings, claims); err != nil {
			return txPlan{}, err
		}
		plan, err := s.signupPlan(r.Context(), pending.inviteHash)
		if plannedUserID != "" {
			plan.Users = rowLocks{plannedUserID: lockNoKeyUpdate}
		}
		return plan, err
	}
	err = s.inTxReplanned(withoutAuthentication(r.Context()), plan, func(tx pgx.Tx) error {
		switch pending.purpose {
		case purposeLink:
			if err := s.linkIdentity(r, tx, settings, claims, *pending.userID, *pending.sessionID); err != nil {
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
		token, expires, err := createSession(r.Context(), tx, userID)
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
				hashToken(token), sudoWindow.Seconds()); err != nil {
				return err
			}
		}
		if err := s.requireSettingsInForce(r.Context(), tx, settings); err != nil {
			return err
		}
		s.setSessionCookie(w, token, expires)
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
	next := pending.nextPath
	if pending.purpose == purposeLink {
		next = withQuery(next, "oidc_notice", "linked")
	}
	http.Redirect(w, r, next, http.StatusFound)
	return nil
}

// requireSettingsInForce refuses a callback whose provider was disabled or reconfigured while it
// waited for the provider: it reads the settings again under the shared lock of
// lockProviderSettings, which a change of them holds until it commits, and keeps the lock
// through the commit of the login, link or re-authentication. It is the last lock of the
// callback, after the user and the session, and runs before the session cookie is set.
func (s *Server) requireSettingsInForce(ctx context.Context, tx pgx.Tx, used providerSettings) error {
	if err := lockProviderSettings(ctx, tx, used.ID, false); err != nil {
		return err
	}
	current, err := s.providerSettings(ctx, tx, used.ID)
	if err != nil {
		return err
	}
	if current != used || !current.isEnabled() {
		return oidcUnavailable
	}
	return nil
}

// oidcUserToLock is the user that the callback of the pending login changes or logs in, read
// without a lock: the one that started a link or re-authentication, else the owner of the
// identity or of the verified address, "" for a new account.
func (s *Server) oidcUserToLock(ctx context.Context, pending pendingOIDCLogin, provider providerSettings, claims oidcClaims) (string, error) {
	if pending.purpose == purposeLink || pending.purpose == purposeReauth {
		return *pending.userID, nil
	}
	var userID string
	err := s.db.QueryRow(ctx,
		`SELECT user_id FROM external_identities WHERE provider = $1 AND issuer = $2 AND subject = $3`,
		provider.ID, provider.Issuer, claims.Subject).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) && claims.Email != "" && bool(claims.EmailVerified) {
		err = s.db.QueryRow(ctx, `SELECT id FROM users WHERE lower(email) = $1`, claims.Email).Scan(&userID)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return userID, err
}

// linkIdentity adds the provider's account to the user whose session started the link. The email
// plays no part: the person proved the account by being logged in and signing in at the provider.
func (s *Server) linkIdentity(r *http.Request, tx pgx.Tx, provider providerSettings, claims oidcClaims, userID, sessionID string) error {
	var isActive bool
	err := tx.QueryRow(r.Context(), `SELECT NOT deactivated FROM users WHERE id = $1`, userID).Scan(&isActive)
	if err != nil {
		return err
	}
	// The session is locked after the user, like everywhere, and stays locked through the commit:
	// a logout that deleted it in between would otherwise leave an identity that nobody confirmed.
	hasLiveSession, err := lockSession(r, tx, userID, sessionID)
	if err != nil {
		return err
	}
	if !isActive || !hasLiveSession {
		return oidcFailed
	}
	err = insertIdentity(r.Context(), tx, provider, claims, userID)
	if isUniqueViolation(err) {
		return oidcAlreadyLinked
	}
	if err != nil {
		return err
	}
	return recordAudit(r.Context(), tx, auditEntry{
		ActorID: userID, Kind: auditIdentityLinked, TargetType: auditTargetUser, TargetID: userID,
		Details: map[string]any{"provider": provider.ID, "issuer": provider.Issuer, "by": "link"},
	})
}

// currentSessionID is the stable id of the live session of the user that the request's cookie
// belongs to; errUnauthorized when there is none.
func currentSessionID(r *http.Request, q querier, userID string) (string, error) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return "", errUnauthorized
	}
	var id string
	err = q.QueryRow(r.Context(),
		`SELECT id FROM sessions WHERE `+secretMatches("$1")+` AND user_id = $2 AND expires_at > now()`,
		hashToken(cookie.Value), userID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errUnauthorized
	}
	return id, err
}

// lockSession tells whether the request's cookie is the live session sessionID of the user, and
// locks its row FOR SHARE, which makes a logout of it wait for the end of the transaction.
func lockSession(r *http.Request, tx pgx.Tx, userID, sessionID string) (bool, error) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return false, nil
	}
	var found int
	err = tx.QueryRow(r.Context(),
		`SELECT 1 FROM sessions WHERE `+secretMatches("$1")+` AND user_id = $2 AND id = $3 AND expires_at > now() FOR SHARE`,
		hashToken(cookie.Value), userID, sessionID).Scan(&found)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// reauthenticate opens the sudo window of the session that started the re-authentication, if the
// person signed in as the account's own identity.
func (s *Server) reauthenticate(w http.ResponseWriter, r *http.Request, tx pgx.Tx, provider providerSettings, claims oidcClaims, userID, sessionID string) error {
	var owner string
	err := tx.QueryRow(r.Context(),
		`SELECT user_id FROM external_identities WHERE provider = $1 AND issuer = $2 AND subject = $3`,
		provider.ID, provider.Issuer, claims.Subject).Scan(&owner)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && owner != userID) {
		return oidcFailed
	}
	if err != nil {
		return err
	}
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return oidcFailed
	}
	secret, _, expires, err := openSudoWindow(r.Context(), tx, userID, sessionID, cookie.Value)
	if errors.Is(err, errUnauthorized) {
		return oidcFailed
	}
	if err != nil {
		return err
	}
	if err := s.requireSettingsInForce(r.Context(), tx, provider); err != nil {
		return err
	}
	s.setSessionCookie(w, secret, expires)
	return recordAudit(r.Context(), tx, auditEntry{
		ActorID: userID, Kind: auditSudo, TargetType: auditTargetUser, TargetID: userID,
		Details: map[string]any{"method": "oidc", "provider": provider.ID},
	})
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// insertIdentity links the identity of the claims to the user; a unique violation means the
// identity or the user's identity at this provider exists already.
func insertIdentity(ctx context.Context, tx pgx.Tx, provider providerSettings, claims oidcClaims, userID string) error {
	_, err := tx.Exec(ctx, `INSERT INTO external_identities (provider, issuer, subject, user_id, email) VALUES ($1, $2, $3, $4, $5)`,
		provider.ID, provider.Issuer, claims.Subject, userID, claims.Email)
	return err
}

// identityUser finds the user an identity belongs to. A deactivated user or a bot never logs in
// this way.
func identityUser(ctx context.Context, tx pgx.Tx, provider providerSettings, subject string) (userID string, found bool, err error) {
	var isDeactivated, isBot bool
	err = tx.QueryRow(ctx,
		`SELECT u.id, u.deactivated, u.is_bot FROM external_identities i JOIN users u ON u.id = i.user_id
		 WHERE i.provider = $1 AND i.issuer = $2 AND i.subject = $3`,
		provider.ID, provider.Issuer, subject).Scan(&userID, &isDeactivated, &isBot)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err == nil && (isDeactivated || isBot) {
		err = oidcDeactivated
	}
	return userID, err == nil, err
}

// userOfIdentity finds the user the claims log in, or links or creates one.
//
// Only the issuer and subject identify a person at the provider. The email never links an account
// that has a password: local sign-up does not verify addresses, so anybody could have registered
// the victim's address first and would keep the password of an account the victim then signs
// into. Such a person signs in with the password and links the provider in the profile. An
// account without a password (made by a provider login) is linked by a verified email, which
// makes the admin's choice of provider the trust decision.
//
// The transaction holds the row of plannedUserID (see oidcUserToLock); a user found under the
// lock that is another one, or one where a new account was planned, is errPlanStale.
func (s *Server) userOfIdentity(ctx context.Context, tx pgx.Tx, provider providerSettings, claims oidcClaims, inviteHash []byte, plannedUserID string) (string, error) {
	userID, found, err := identityUser(ctx, tx, provider, claims.Subject)
	if err != nil {
		return "", err
	}
	if !found {
		// The lock makes two first logins of one person take turns instead of both creating the
		// account; the second looks again once it has it.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, registrationLockID); err != nil {
			return "", err
		}
		if userID, found, err = identityUser(ctx, tx, provider, claims.Subject); err != nil {
			return "", err
		}
	}
	if found && userID != plannedUserID {
		return "", errPlanStale
	}
	if found {
		// A new statement, after the user row is locked: a password reset that held the lock may
		// have deleted the identity meanwhile, and such a login must not get a session.
		tag, err := tx.Exec(ctx, `UPDATE external_identities SET email = $4, last_login_at = now() WHERE provider = $1 AND issuer = $2 AND subject = $3`,
			provider.ID, provider.Issuer, claims.Subject, claims.Email)
		if err == nil && tag.RowsAffected() == 0 {
			return "", oidcFailed
		}
		return userID, err
	}

	if claims.Email == "" || !bool(claims.EmailVerified) {
		return "", oidcUnverified
	}
	var isDeactivated, isBot, hasPassword bool
	err = tx.QueryRow(ctx, `SELECT id, deactivated, is_bot, password_hash <> $2 FROM users WHERE lower(email) = $1`,
		claims.Email, noPasswordHash).Scan(&userID, &isDeactivated, &isBot, &hasPassword)
	if errors.Is(err, pgx.ErrNoRows) {
		if plannedUserID != "" {
			return "", errPlanStale
		}
		return s.createUserOfIdentity(ctx, tx, provider, claims, inviteHash)
	}
	if err != nil {
		return "", err
	}
	if userID != plannedUserID {
		return "", errPlanStale
	}
	switch {
	case isDeactivated || isBot:
		return "", oidcDeactivated
	case hasPassword:
		return "", oidcLinkRequired
	}
	// A person has one identity per provider and issuer: another subject for an account that has
	// one is not the same person, whatever its email says.
	err = insertIdentity(ctx, tx, provider, claims, userID)
	if isUniqueViolation(err) {
		return "", oidcFailed
	}
	if err != nil {
		return "", err
	}
	err = recordAudit(ctx, tx, auditEntry{
		ActorID: userID, Kind: auditIdentityLinked, TargetType: auditTargetUser, TargetID: userID,
		Details: map[string]any{"provider": provider.ID, "issuer": provider.Issuer, "by": "verified_email"},
	})
	return userID, err
}

// createUserOfIdentity registers a person the provider vouches for, under the registration mode
// like a sign-up with a password; an invite link works the same way. The first account of an
// instance is never made here: the first admin comes from the local sign-up page, so that
// reaching a fresh server's provider is not enough to own it.
func (s *Server) createUserOfIdentity(ctx context.Context, tx pgx.Tx, provider providerSettings, claims oidcClaims, inviteHash []byte) (string, error) {
	isFirst, err := isFirstAccount(ctx, tx)
	if err != nil {
		return "", err
	}
	if isFirst {
		return "", oidcFirstLocal
	}
	mode, err := s.registrationMode(ctx, tx)
	if err != nil {
		return "", err
	}
	if mode == config.RegistrationAdmin {
		return "", oidcClosed
	}
	invite, err := claimInvite(ctx, tx, mode, inviteHash)
	var refused *apiError
	if errors.As(err, &refused) {
		return "", oidcClosed
	}
	if err != nil {
		return "", err
	}
	name := strings.TrimSpace(claims.Name)
	if name == "" {
		name = strings.TrimSpace(claims.PreferredUsername)
	}
	if name == "" {
		name, _, _ = strings.Cut(claims.Email, "@")
	}
	// The provider's name must not keep somebody from logging in, so it is cut, not refused.
	name = strings.TrimSpace(string([]rune(name)[:min(utf8.RuneCountInString(name), maxUserNameRunes)]))
	var userID string
	err = tx.QueryRow(ctx, `INSERT INTO users (email, name, password_hash) VALUES ($1, $2, $3) RETURNING id`,
		claims.Email, name, noPasswordHash).Scan(&userID)
	if err != nil {
		return "", err
	}
	if err := insertIdentity(ctx, tx, provider, claims, userID); err != nil {
		return "", err
	}
	details := map[string]any{"method": "oidc", "provider": provider.ID}
	if invite.ID != "" {
		details["invite_id"] = invite.ID
	}
	err = recordAudit(ctx, tx, auditEntry{ActorID: userID, Kind: auditAccountCreated, TargetType: auditTargetUser, TargetID: userID, Details: details})
	if err != nil || invite.TeamID == nil {
		return userID, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'member')`, *invite.TeamID, userID)
	return userID, err
}

// noPasswordHash is the password hash of an account that signs in only through a provider: no
// password can match it (bots use it too). A password reset or change replaces it.
const noPasswordHash = "!"

// identity is a linked external account, as the profile shows it.
type identity struct {
	Provider string    `json:"provider"`
	Name     string    `json:"name" doc:"The provider's name on the login button."`
	Email    string    `json:"email" doc:"The email the provider gave at the last login."`
	LinkedAt time.Time `json:"linked_at"`
	// IsCurrent is false for an account linked at an issuer Lanes no longer uses: it cannot log in.
	IsCurrent bool `json:"is_current"`
	// CanConfirmIdentity is false for GitHub, which cannot prove a recent sign-in, so it never opens sudo mode.
	CanConfirmIdentity bool `json:"can_confirm_identity"`
}

type identitiesResponse struct {
	Identities []identity `json:"identities"`
	// HasPassword is false for an account that only signs in through a provider; such an account
	// cannot unlink its last identity.
	HasPassword bool `json:"has_password"`
}

func (s *Server) listIdentities(w http.ResponseWriter, r *http.Request, me *user) error {
	response := identitiesResponse{Identities: []identity{}}
	err := s.db.QueryRow(r.Context(), `SELECT password_hash <> $2 FROM users WHERE id = $1`, me.ID, noPasswordHash).Scan(&response.HasPassword)
	if err != nil {
		return err
	}
	rows, err := s.db.Query(r.Context(), `SELECT provider, issuer, email, created_at FROM external_identities WHERE user_id = $1 ORDER BY created_at`, me.ID)
	if err != nil {
		return err
	}
	type linkedIdentity struct {
		identity
		issuer string
	}
	linked, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (linkedIdentity, error) {
		var l linkedIdentity
		err := row.Scan(&l.Provider, &l.issuer, &l.Email, &l.LinkedAt)
		return l, err
	})
	if err != nil {
		return err
	}
	providers := map[string]providerSettings{}
	for _, l := range linked {
		if err := s.describeIdentity(r.Context(), providers, &l.identity, l.issuer); err != nil {
			return err
		}
		response.Identities = append(response.Identities, l.identity)
	}
	writeJSON(w, http.StatusOK, response)
	return nil
}

// unlinkIdentity removes the linked accounts of the provider, those of earlier issuers too: they
// log nobody in any more, and the person asked to be rid of the provider. It is refused when the
// person could then no longer log in.
func (s *Server) unlinkIdentity(w http.ResponseWriter, r *http.Request, me *user) error {
	provider := r.PathValue("provider")
	err := s.inTxPlanned(r.Context(), txPlan{Users: rowLocks{me.ID: lockNoKeyUpdate}}, func(tx pgx.Tx) error {
		var hasPassword bool
		if err := tx.QueryRow(r.Context(), `SELECT password_hash <> $2 FROM users WHERE id = $1`, me.ID, noPasswordHash).Scan(&hasPassword); err != nil {
			return err
		}
		if !hasPassword {
			return newError(http.StatusConflict, "set a password first, or you could not log in any more")
		}
		tag, err := tx.Exec(r.Context(), `DELETE FROM external_identities WHERE user_id = $1 AND provider = $2`, me.ID, provider)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errNotFound
		}
		return recordAudit(r.Context(), tx, auditEntry{
			Kind: auditIdentityUnlinked, TargetType: auditTargetUser, TargetID: me.ID,
			Details: map[string]any{"provider": provider},
		})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
