package api

import (
	"context"
	"errors"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"
)

// What a session made by the generic OIDC provider keeps of its login, and the sign-out at the
// provider that uses it (see "Single logout" in docs/design.md). The facts of the login are
// stored only while a feature that needs them is on, so an instance that upgrades stores nothing
// new until an admin switches one on.

// maxStoredIDTokenBytes is the largest ID token that is kept; a bigger one is not, and the
// sign-out then goes without id_token_hint.
const maxStoredIDTokenBytes = 8 << 10

// idTokenSweepInterval is how often the tokens that an erasure missed are erased.
const idTokenSweepInterval = 10 * time.Minute

// idTokenReconcileRetryInterval is how often a reconcile that failed at the start is repeated.
const idTokenReconcileRetryInterval = 30 * time.Second

// storedIDToken is the ID token to keep for the sign-out, nil while the setting is off or when
// the token is too big.
func storedIDToken(provider providerSettings, claims oidcClaims) *string {
	if !provider.RPLogout || len(claims.IDToken) > maxStoredIDTokenBytes {
		return nil
	}
	return &claims.IDToken
}

// optionalSID is the value to store for the provider's session id: NULL when the token has none.
func optionalSID(claims oidcClaims) *string {
	if claims.SessionID == "" {
		return nil
	}
	return &claims.SessionID
}

// The stored ID tokens are guarded by an epoch (table session_oidc_epoch): every change of the
// effective value of oidc_rp_logout adds one, under the provider's settings lock, and a token is
// written with the epoch current at that time. A token of an older epoch is never used (the
// logout checks it, see endSessionURL), so it does not matter that erasing the tokens of a switched off setting can miss a row (see
// eraseStaleIDTokens): a skipped or rolled back row is unusable and the next sweep erases it.
const currentIDTokenEpoch = `(SELECT epoch FROM session_oidc_epoch)`

// recordRPLogoutEpoch adds one to the epoch when the effective value of the setting is not the
// one it was last made for. The caller holds the provider's settings lock exclusively.
func recordRPLogoutEpoch(ctx context.Context, tx pgx.Tx, isRPLogoutOn bool) error {
	_, err := tx.Exec(ctx, `UPDATE session_oidc_epoch SET epoch = epoch + 1, is_rp_logout_on = $1 WHERE is_rp_logout_on <> $1`, isRPLogoutOn)
	return err
}

// eraseStaleIDTokens deletes the stored ID tokens that must not be used: all of them while the
// setting is off, and those of an older epoch. It is one statement that reads the epoch itself,
// so it never touches a token of the current epoch while the setting is on, however it races a
// switch. Rows that another transaction holds are skipped and waiting for them is never right:
// a locked row belongs to a session that is being deleted (a logout, or the batch of expired
// sessions that a login removes, which keeps the rows locked while it waits for the provider
// lock that the settings change holds), or to a re-authentication, or to a login that may still
// roll back. None of them leaves a usable token behind, and the sweep erases what is left.
func eraseStaleIDTokens(ctx context.Context, q execer) error {
	_, err := q.Exec(ctx, `UPDATE session_oidc SET id_token = NULL, id_token_epoch = NULL WHERE session_id IN
		(SELECT o.session_id FROM session_oidc o, session_oidc_epoch e
		 WHERE o.id_token IS NOT NULL AND (NOT e.is_rp_logout_on OR o.id_token_epoch <> e.epoch)
		 FOR UPDATE OF o SKIP LOCKED)`)
	return err
}

// reconcileRPLogout runs when the server starts: the environment may have switched the setting
// since the last run, which no settings change recorded. It takes the provider lock like a
// change of the settings, so that it is ordered against them and against the logins. It adds one
// to the epoch whatever the recorded value says: a restart cannot prove that no "off" happened
// since (a start that failed to reconcile can have been that one), so a token stored before a
// start is never used after it; the cost is a plain logout, without hint, for sessions from
// before a restart. Until it has
// succeeded the server stores and uses no ID token (isRPLogoutReconciled): the recorded state may
// still say "on" for a value the environment turned off, and the sweep worker tries again.
func (s *Server) reconcileRPLogout(ctx context.Context) {
	// The group admins are locked before the provider lock, like in a settings change: an admin
	// request of theirs that holds its actor waits for this, and sees the new generation.
	var flaggedAdminIDs []string
	plan := func() (txPlan, error) {
		locks, ids, err := flaggedAdminLocks(ctx, s.db)
		flaggedAdminIDs = ids
		return txPlan{Users: locks}, err
	}
	err := s.inTxReplanned(withoutAuthentication(ctx), plan, func(tx pgx.Tx) error {
		if err := lockProviderSettings(ctx, tx, oidcProviderID, true); err != nil {
			return err
		}
		if err := requireSameIDs(ctx, tx, flaggedAdminIDs, flaggedAdminsQuery); err != nil {
			return err
		}
		settings, err := s.loadOIDCSettings(ctx, tx)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE session_oidc_epoch SET epoch = epoch + 1, is_rp_logout_on = $1`, settings.RPLogout)
		if err != nil {
			return err
		}
		// The environment may have changed the issuer or turned the provider off since.
		if err := recordAdminConfig(ctx, tx, settings); err != nil {
			return err
		}
		return eraseStaleIDTokens(ctx, tx)
	})
	if err != nil {
		if ctx.Err() == nil {
			log.Error().Err(err).Msg("Could not reconcile the stored OIDC ID tokens with the sign-out setting; storing and using them stays off until it works")
		}
		return
	}
	s.isRPLogoutReconciled.Store(true)
}

// eraseStaleIDTokensUnderSharedLock is the erasure outside a settings change. The shared
// provider lock keeps a change of the setting, and so of the epoch, from running meanwhile. A
// login or a re-authentication shares the lock and can wait for a row this holds, which is no
// cycle: this never waits for anything, it skips locked rows.
func (s *Server) eraseStaleIDTokensUnderSharedLock(ctx context.Context) error {
	return s.inTx(withoutAuthentication(ctx), func(tx pgx.Tx) error {
		if err := lockProviderSettings(ctx, tx, oidcProviderID, false); err != nil {
			return err
		}
		return eraseStaleIDTokens(ctx, tx)
	})
}

// sweepStaleIDTokens erases the tokens that an erasure missed, now and then until the server
// stops, and repeats a reconcile that failed at the start.
func (s *Server) sweepStaleIDTokens(ctx context.Context) {
	for {
		wait := idTokenSweepInterval
		if !s.isRPLogoutReconciled.Load() {
			wait = idTokenReconcileRetryInterval
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return
		}
		if !s.isRPLogoutReconciled.Load() {
			s.reconcileRPLogout(ctx)
			continue
		}
		if err := s.eraseStaleIDTokensUnderSharedLock(ctx); err != nil && ctx.Err() == nil {
			log.Error().Err(err).Msg("Could not erase stale OIDC ID tokens")
		}
	}
}

// recordSessionOIDC stores the login of the session just created for the secret. It runs in the
// login's transaction, so a session and its SSO facts exist together or not at all. The row is
// also what makes the session one of the provider for an admin right that a group gave (see
// groupAdminApplies), so it is written while the groups claim is read as well.
//
// isAdminSession says that this login gave or kept the person's admin right from groups (see
// holdsGroupAdmin): the session then is an admin session of the generation that is current, which
// ends with the next change that ends group admins.
func (s *Server) recordSessionOIDC(ctx context.Context, tx pgx.Tx, provider providerSettings, claims oidcClaims, sessionSecret string, isAdminSession bool) error {
	provider.RPLogout = provider.RPLogout && s.isRPLogoutReconciled.Load()
	if provider.ID != oidcProviderID || (!provider.RPLogout && provider.GroupsClaim == "") {
		return nil
	}
	_, err := tx.Exec(ctx,
		`INSERT INTO session_oidc (session_id, issuer, subject, sid, id_token_iat, id_token, id_token_epoch, groups, admin_generation, admin_user_generation)
		 SELECT id, $2, $3, $4, $5, $6::text, CASE WHEN $6::text IS NULL THEN NULL ELSE `+currentIDTokenEpoch+` END, $7,
		   CASE WHEN $8 THEN (SELECT generation FROM oidc_admin_config) END,
		   CASE WHEN $8 THEN (SELECT admin_grant_generation FROM users WHERE id = sessions.user_id) END
		 FROM sessions WHERE token_hash = $1`,
		hashToken(sessionSecret), provider.Issuer, claims.Subject, optionalSID(claims), claims.IssuedAt, storedIDToken(provider, claims),
		storedGroups(provider, claims), isAdminSession)
	return err
}

// maxStoredGroups is how many of a login's groups are kept with its session: the suggestions of
// the mapping form, and what keeps an admin when a mapping to instance admin changes.
const maxStoredGroups = 200

// storedGroups is the groups of the login to keep with its session, nil (NULL) when the claim was
// not read: the groups claim is off, or the claim could not be used.
func storedGroups(provider providerSettings, claims oidcClaims) []string {
	if !provider.syncsGroups() || claims.Groups.Unreadable != "" {
		return nil
	}
	names := claims.Groups.Names
	return append([]string{}, names[:min(len(names), maxStoredGroups)]...)
}

// refreshSessionOIDC updates the login of a session that confirmed its identity again with the
// same person at the same issuer: the provider may have started a session of its own, and the
// ID token to send at the sign-out is the newest. A session without a row (made before the
// setting was switched on) stays without one.
func (s *Server) refreshSessionOIDC(ctx context.Context, tx pgx.Tx, provider providerSettings, claims oidcClaims, sessionID string) error {
	if provider.ID != oidcProviderID {
		return nil
	}
	provider.RPLogout = provider.RPLogout && s.isRPLogoutReconciled.Load()
	_, err := tx.Exec(ctx,
		`UPDATE session_oidc SET sid = $4, id_token_iat = $5, id_token = $6::text,
		   id_token_epoch = CASE WHEN $6::text IS NULL THEN NULL ELSE `+currentIDTokenEpoch+` END
		 WHERE session_id = $1 AND issuer = $2 AND subject = $3`,
		sessionID, provider.Issuer, claims.Subject, optionalSID(claims), claims.IssuedAt, storedIDToken(provider, claims))
	return err
}

// providerSession is the login at the provider that a Lanes session came from.
type providerSession struct {
	issuer string
	// idToken is empty when none was kept; idTokenEpoch is the epoch it was stored in, which
	// endSessionURL checks again after the logout has committed.
	idToken      string
	idTokenEpoch int64
}

// providerSessionOf reads the login of the session; nil for a session that has none.
func providerSessionOf(ctx context.Context, tx pgx.Tx, sessionID string) (*providerSession, error) {
	var found providerSession
	var idToken *string
	var epoch *int64
	err := tx.QueryRow(ctx, `SELECT issuer, id_token, id_token_epoch FROM session_oidc WHERE session_id = $1`, sessionID).Scan(&found.issuer, &idToken, &epoch)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if idToken != nil {
		found.idToken, found.idTokenEpoch = *idToken, *epoch
	}
	return &found, nil
}

// logoutAnswer is the body of the logout when the browser should sign out at the provider too.
type logoutAnswer struct {
	EndSessionURL string `json:"end_session_url"`
}

// endSessionURL is the address that signs the browser out at the provider, or "" when the logout
// stays at Lanes: the setting is off, the session came from another issuer than the configured
// one, or the provider's end_session_endpoint is not known. The logout has been committed and
// must not wait for the provider, so after the database it reads the discovery cache only, never
// the network. The database part is a short transaction under the shared provider lock, so that
// the setting and the epoch it decides by cannot change meanwhile: a switch off and on since the
// logout read the row has made its token unusable, and it is left out of the address.
func (s *Server) endSessionURL(ctx context.Context, ended *providerSession) string {
	if ended == nil || !s.isRPLogoutReconciled.Load() {
		return ""
	}
	var settings oidcSettings
	var idToken string
	err := s.inTx(withoutAuthentication(ctx), func(tx pgx.Tx) error {
		settings, idToken = oidcSettings{}, ""
		if err := lockProviderSettings(ctx, tx, oidcProviderID, false); err != nil {
			return err
		}
		var err error
		if settings, err = s.loadOIDCSettings(ctx, tx); err != nil || !settings.RPLogout {
			return err
		}
		var currentEpoch int64
		if err := tx.QueryRow(ctx, `SELECT epoch FROM session_oidc_epoch`).Scan(&currentEpoch); err != nil {
			return err
		}
		if ended.idToken != "" && ended.idTokenEpoch == currentEpoch {
			idToken = ended.idToken
		}
		return nil
	})
	if err != nil {
		log.Warn().Err(err).Msg("Could not read the OIDC settings for the sign-out at the provider")
		return ""
	}
	if !settings.RPLogout || ended.issuer != settings.Issuer || settings.PublicURL == "" {
		return ""
	}
	provider := s.oidcDiscovery.cached(settings.Issuer)
	if provider == nil {
		return ""
	}
	var discovered struct {
		EndSessionEndpoint string `json:"end_session_endpoint"`
	}
	if err := provider.Claims(&discovered); err != nil {
		return ""
	}
	return buildEndSessionURL(discovered.EndSessionEndpoint, idToken, settings.ClientID, postLogoutURL(settings.PublicURL))
}

// buildEndSessionURL adds the parameters of OpenID RP-Initiated Logout to the provider's endpoint.
// post_logout_redirect_uri is always the address of this instance's login page, never a request's
// value, so the sign-out cannot be turned into an open redirect. "" for an endpoint that is not
// an http or https address.
func buildEndSessionURL(endpoint, idToken, clientID, postLogoutRedirectURL string) string {
	target, err := url.Parse(endpoint)
	if err != nil || (target.Scheme != "http" && target.Scheme != "https") || target.Host == "" {
		return ""
	}
	query := target.Query()
	if idToken != "" {
		query.Set("id_token_hint", idToken)
	}
	query.Set("client_id", clientID)
	query.Set("post_logout_redirect_uri", postLogoutRedirectURL)
	target.RawQuery = query.Encode()
	return target.String()
}
