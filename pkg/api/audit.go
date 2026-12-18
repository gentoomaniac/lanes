package api

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
)

// The kinds of the audit log, grouped by the prefix before the dot (the filter of the admin tab
// takes a prefix with its dot). docs/design.md ("Instance audit log") says what each records.
const (
	auditLogin                     = "auth.login"
	auditLoginFailed               = "auth.login_failed"
	auditLoginThrottled            = "auth.login_throttled"
	auditOIDCFailed                = "auth.oidc_failed"
	auditTwoFactorFailed           = "auth.two_factor_failed"
	auditTwoFactorEnabled          = "auth.two_factor_enabled"
	auditTwoFactorDisabled         = "auth.two_factor_disabled"
	auditTwoFactorCodesRegenerated = "auth.two_factor_codes_regenerated"
	auditLogout                    = "auth.logout"
	auditSudo                      = "auth.sudo"
	auditSudoFailed                = "auth.sudo_failed"
	auditSignedOutEverywhere       = "auth.signed_out_everywhere"
	auditSessionEnded              = "auth.session_ended"
	auditOtherSessionsEnded        = "auth.other_sessions_ended"
	auditAccountCreated            = "account.registered"
	auditPasswordChanged           = "password.changed"
	auditResetRequested            = "password.reset_requested"
	auditPasswordReset             = "password.reset"
	auditTokenCreated              = "token.created"
	auditTokenRevoked              = "token.revoked"
	auditBotCreated                = "bot.created"
	auditBotUpdated                = "bot.updated"
	auditBotDeleted                = "bot.deleted"
	auditIdentityLinked            = "oidc.linked"
	auditIdentityUnlinked          = "oidc.unlinked"
	auditGroupsSynced              = "oidc.groups_synced"
	auditGroupsUnreadable          = "oidc.groups_unreadable"
	auditGroupMappings             = "oidc.group_mappings_changed"
	auditInviteCreated             = "invite.created"
	auditInviteRevoked             = "invite.revoked"
	auditInviteClaimed             = "invite.claimed"
	auditUserCreated               = "user.created"
	auditTwoFactorReset            = "user.two_factor_reset"
	auditUserUpdated               = "user.updated"
	auditUserAvatarRemoved         = "user.avatar_removed"
	auditSettingChanged            = "setting.changed"
)

// Target types of the audit log.
const (
	auditTargetUser    = "user"
	auditTargetToken   = "token"
	auditTargetInvite  = "invite"
	auditTargetSetting = "setting"
)

// auditEntry is one row of the audit log.
type auditEntry struct {
	// ActorID is the person who did it when the request does not say so: a login, a sign-up or
	// a password reset run without a session. Empty takes the actor from the request, or
	// records nobody (anonymous).
	ActorID    string
	Kind       string
	TargetType string
	TargetID   string
	// Details are the old and new values and whatever else helps to understand the row. They
	// never hold a secret: a secret is recorded as "changed" (see auditChange).
	Details map[string]any
}

type clientAddressKey struct{}

// withClientAddress keeps the client address of the request on its context, where recordAudit
// finds it: the address the request log and the rate limits count by, see clientIP.
func withClientAddress(ctx context.Context, address string) context.Context {
	return context.WithValue(ctx, clientAddressKey{}, address)
}

// recordAudit writes the row through db, which is the transaction of the action it describes:
// the row and the action stand or fall together. The actor and the address come from the
// request context. A row of a refused attempt, which has no transaction to share, goes through
// auditRefusal instead.
func recordAudit(ctx context.Context, db execer, e auditEntry) error {
	actorID, actorKind := e.ActorID, "person"
	if actorID == "" {
		auth := authOf(ctx)
		switch {
		case auth.user == nil:
			actorKind = "anonymous"
		case auth.usesToken() && !auth.user.IsBot:
			actorID, actorKind = auth.user.ID, "token"
		case auth.user.IsBot:
			actorID, actorKind = auth.user.ID, "bot"
		default:
			actorID = auth.user.ID
		}
	}
	details := e.Details
	if details == nil {
		details = map[string]any{}
	}
	raw, err := json.Marshal(details)
	if err != nil {
		return err
	}
	address, _ := ctx.Value(clientAddressKey{}).(string)
	// The ids are stored as the database spells them, so that a filter finds them whatever the
	// case of the id a client sent.
	_, err = db.Exec(ctx,
		`INSERT INTO audit_log (actor_id, actor_kind, address, kind, target_type, target_id, details)
		 VALUES (nullif($1, '')::uuid, $2, $3, $4, $5, $6, $7)`,
		actorID, actorKind, address, e.Kind, e.TargetType, strings.ToLower(e.TargetID), raw)
	return err
}

// auditRefusal records an attempt that was refused. It has no transaction of its own to share,
// so the row is written after the refusal, and a failing write is logged: it must not turn the
// refusal into another answer.
func (s *Server) auditRefusal(ctx context.Context, e auditEntry) {
	// A client that hangs up must not drop the row: it keeps the actor and the address of the
	// request, but not its cancellation.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), auditRefusalTimeout)
	defer cancel()
	if err := recordAudit(ctx, s.db, e); err != nil {
		log.Error().Err(err).Str("kind", e.Kind).Msg("write the audit log")
	}
}

const auditRefusalTimeout = 5 * time.Second

// auditChange is the details entry of a setting that changed.
func auditChange(old, updated any) map[string]any {
	return map[string]any{"old": old, "new": updated}
}

// auditSecretChanged is the details entry of a secret that changed: its value is never kept.
func auditSecretChanged() map[string]any {
	return map[string]any{"changed": true}
}

// Retention of the audit log: a server setting in days, 0 keeps everything.
const (
	settingAuditRetentionDays = "audit_retention_days"

	defaultAuditRetentionDays = 365
	maxAuditRetentionDays     = 3650
	auditCleanupInterval      = time.Hour
)

// cleanUpAuditLog deletes the rows older than the retention now and then, until the server stops.
func (s *Server) cleanUpAuditLog(ctx context.Context) {
	ticker := time.NewTicker(auditCleanupInterval)
	defer ticker.Stop()
	for {
		if _, err := s.deleteExpiredAuditRows(ctx); err != nil && ctx.Err() == nil {
			log.Error().Err(err).Msg("delete expired audit log rows")
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}

// deleteExpiredAuditRows deletes the rows older than the retention setting and returns how many.
func (s *Server) deleteExpiredAuditRows(ctx context.Context) (int64, error) {
	days, err := readSetting[int](ctx, s, s.db, settingAuditRetentionDays)
	if err != nil || days <= 0 {
		return 0, err
	}
	var total int64
	for {
		// In batches, so that a long backlog does not hold one huge transaction.
		tag, err := s.db.Exec(ctx,
			`DELETE FROM audit_log WHERE id IN (SELECT id FROM audit_log WHERE at < now() - make_interval(days => $1) LIMIT $2)`,
			days, auditCleanupBatch)
		total += tag.RowsAffected()
		if err != nil || tag.RowsAffected() < auditCleanupBatch {
			return total, err
		}
	}
}

const auditCleanupBatch = 10000
