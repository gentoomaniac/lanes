package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/gentoomaniac/lanes/pkg/config"
)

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
// While the account has two-step on the link must have been started with a code
// (isFactorChecked), which also refuses a link started before two-step was turned on.
func (s *Server) linkIdentity(r *http.Request, tx pgx.Tx, provider providerSettings, claims oidcClaims, userID, sessionID string, isFactorChecked bool) error {
	isDeactivated, err := userIsDeactivated(r.Context(), tx, userID)
	if err != nil {
		return err
	}
	// The session is locked after the user, like everywhere, and stays locked through the commit:
	// a logout that deleted it in between would otherwise leave an identity that nobody confirmed.
	hasLiveSession, err := lockSession(r, tx, userID, sessionID)
	if err != nil {
		return err
	}
	if isDeactivated || !hasLiveSession {
		return oidcFailed
	}
	isOn, err := twoFactorIsOn(r.Context(), tx, userID)
	if err != nil {
		return err
	}
	if isOn && !isFactorChecked {
		return oidcUnavailable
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
	secret, ok := sessionSecretOf(r)
	if !ok {
		return "", errUnauthorized
	}
	var id string
	err := q.QueryRow(r.Context(),
		`SELECT id FROM sessions WHERE `+secretMatches("$1")+` AND user_id = $2 AND expires_at > now()`,
		hashToken(secret), userID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errUnauthorized
	}
	return id, err
}

// lockSession tells whether the request's cookie is the live session sessionID of the user, and
// locks its row FOR SHARE, which makes a logout of it wait for the end of the transaction.
func lockSession(r *http.Request, tx pgx.Tx, userID, sessionID string) (bool, error) {
	secret, ok := sessionSecretOf(r)
	if !ok {
		return false, nil
	}
	var found int
	err := tx.QueryRow(r.Context(),
		`SELECT 1 FROM sessions WHERE `+secretMatches("$1")+` AND user_id = $2 AND id = $3 AND expires_at > now() FOR SHARE`,
		hashToken(secret), userID, sessionID).Scan(&found)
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
	currentSecret, ok := sessionSecretOf(r)
	if !ok {
		return oidcFailed
	}
	secret, _, expires, err := openSudoWindow(r.Context(), tx, userID, sessionID, currentSecret)
	if errors.Is(err, errUnauthorized) {
		return oidcFailed
	}
	if err != nil {
		return err
	}
	if err := s.requireSettingsInForce(r.Context(), tx, provider); err != nil {
		return err
	}
	if err := s.refreshSessionOIDC(r.Context(), tx, provider, claims, sessionID); err != nil {
		return err
	}
	s.setSessionCookie(w, secret, expires)
	return recordAudit(r.Context(), tx, auditEntry{
		ActorID: userID, Kind: auditSudo, TargetType: auditTargetUser, TargetID: userID,
		Details: map[string]any{"method": "oidc", "provider": provider.ID},
	})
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
	err = tx.QueryRow(ctx, `SELECT id, deactivated, is_bot, `+hasPasswordSQL+` FROM users WHERE lower(email) = $1`,
		claims.Email).Scan(&userID, &isDeactivated, &isBot, &hasPassword)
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
	// The verified email would add a way in without any code, so with two-step on the identity can
	// only be added through the link of the profile, which asks for one.
	isTwoFactorOn, err := twoFactorIsOn(ctx, tx, userID)
	if err != nil {
		return "", err
	}
	if isTwoFactorOn {
		return "", oidcLinkNeedsCode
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
