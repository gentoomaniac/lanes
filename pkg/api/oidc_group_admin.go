package api

import (
	"context"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"
)

// Instance admin from the groups claim of the OIDC provider (see "Group claims" in
// docs/design.md). The right a sync gives is marked (users.admin_from_groups) and bound to the
// sessions whose login gave or kept it: a person with the flag is an admin only in a session that
// is an admin session of the current generation (session_oidc.admin_generation), while the admin
// switch is on and the provider works.

// flaggedAdminsQuery selects the people whose admin right a sync gave.
const flaggedAdminsQuery = `SELECT id FROM users WHERE admin_from_groups`

// groupAdminApplies tells whether the request's session lets the group-given admin userID use
// the right: the switch is on, the provider is enabled with the issuer the session was made
// under, this server's issuer and enabled state are the ones the generation was made for (a
// server with an older environment than the one that last recorded it fails closed), and the
// login of the session gave or kept the right in the generation that is current, with the
// person's own generation unchanged since (a session of an older generation, or from before the
// switch, never is an admin session).
func (s *Server) groupAdminApplies(r *http.Request, q querier, userID string) (bool, error) {
	secret, hasSecret := sessionSecretOf(r)
	if !hasSecret {
		return false, nil
	}
	settings, err := s.loadOIDCSettings(r.Context(), q)
	if err != nil || !settings.GroupsGrantAdmin || !settings.isEnabled() {
		return false, err
	}
	// The issuer is a parameter, not a constant of the schema: the environment may fix it.
	var isAdminSession bool
	err = q.QueryRow(r.Context(),
		`SELECT EXISTS (SELECT 1 FROM sessions s JOIN session_oidc o ON o.session_id = s.id
		   JOIN users u ON u.id = s.user_id AND u.admin_grant_generation = o.admin_user_generation
		   JOIN oidc_admin_config c ON c.generation = o.admin_generation AND c.issuer = $3 AND c.is_enabled
		 WHERE `+secretMatches("$1")+` AND s.user_id = $2 AND s.expires_at > now() AND o.issuer = $3)`,
		hashToken(secret), userID, settings.Issuer).Scan(&isAdminSession)
	return isAdminSession, err
}

// adminRightApplies is the stored admin right of a person as it counts in the request: a right
// that a sync gave counts only in an admin session (see groupAdminApplies).
func (s *Server) adminRightApplies(r *http.Request, q querier, userID string, isAdmin, isFromGroups bool) (bool, error) {
	if !isAdmin || !isFromGroups {
		return isAdmin, nil
	}
	return s.groupAdminApplies(r, q, userID)
}

// holdsGroupAdmin tells whether the login that just synced the groups of the person gave or kept
// their admin right: the claim was readable, the switch is on, a group of the claim is mapped to
// instance admin and the person has the right from groups. The session of that login is then an
// admin session. Run after the sync, with the provider lock held shared. A server whose issuer or
// enabled state is not what the generation was recorded for (see groupAdminApplies) gives none.
func holdsGroupAdmin(ctx context.Context, tx pgx.Tx, settings providerSettings, claims oidcClaims, userID string) (bool, error) {
	if !settings.syncsGroups() || !settings.GroupsGrantAdmin || claims.Groups.Unreadable != "" {
		return false, nil
	}
	var holds bool
	err := tx.QueryRow(ctx,
		`SELECT admin_from_groups AND EXISTS (SELECT 1 FROM oidc_group_mappings WHERE team_id IS NULL AND group_name = ANY($2))
		   AND EXISTS (SELECT 1 FROM oidc_admin_config WHERE issuer = $3 AND is_enabled)
		 FROM users WHERE id = $1`, userID, nonNil(claims.Groups.Names), settings.Issuer).Scan(&holds)
	return holds, err
}

// revokeUnverifiedAdmin takes the group-given admin right from a person whose login could not
// read the claim: nothing says they are still in the group, so for this right, unlike the teams,
// nothing is kept. It returns whether there was one.
func revokeUnverifiedAdmin(ctx context.Context, tx pgx.Tx, userID string) (bool, error) {
	tag, err := tx.Exec(ctx, `UPDATE users SET is_admin = false, admin_from_groups = false WHERE id = $1 AND admin_from_groups`, userID)
	return tag.RowsAffected() > 0, err
}

// recordAdminConfig starts a new generation of admin sessions when the issuer or whether the
// provider works is not what the current generation was made for. The caller holds the provider
// lock exclusively (a settings change, or the start of the server).
func recordAdminConfig(ctx context.Context, tx pgx.Tx, settings oidcSettings) error {
	_, err := tx.Exec(ctx,
		`UPDATE oidc_admin_config SET generation = generation + 1, issuer = $1, is_enabled = $2 WHERE issuer <> $1 OR is_enabled <> $2`,
		settings.Issuer, settings.isEnabled())
	return err
}

// startAdminGeneration ends every admin session made so far. The caller holds the provider lock
// exclusively.
func startAdminGeneration(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `UPDATE oidc_admin_config SET generation = generation + 1`)
	return err
}

// Why a sync-given admin right was taken away outside a login, as the audit row says it.
const (
	revokedClaimEmptied   = "groups_claim_emptied"
	revokedSwitchOff      = "admin_switch_off"
	revokedMappingChanged = "admin_mapping_changed"
)

// endGroupAdmins starts a new generation of admin sessions and takes the admin right from
// everyone whose right a sync gave, when what gave it is gone, except the people who still have a
// group in keepGroups in the groups that one of their live sessions was signed in with (a person with
// none stored loses it: nothing says they keep it). The caller holds those people FOR NO KEY
// UPDATE (the plan of the writer) and the provider lock exclusively, and has checked that its plan
// named the same people.
func endGroupAdmins(ctx context.Context, tx pgx.Tx, reason string, keepGroups []string) error {
	if err := startAdminGeneration(ctx, tx); err != nil {
		return err
	}
	rows, err := tx.Query(ctx,
		`UPDATE users u SET is_admin = false, admin_from_groups = false
		 WHERE u.admin_from_groups AND NOT EXISTS (
		   SELECT 1 FROM sessions s JOIN session_oidc o ON o.session_id = s.id
		   WHERE s.user_id = u.id AND s.expires_at > now() AND o.groups && $1::text[])
		 RETURNING u.id`, nonNil(keepGroups))
	if err != nil {
		return err
	}
	userIDs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, userID := range userIDs {
		err := recordAudit(ctx, tx, auditEntry{
			Kind: auditUserUpdated, TargetType: auditTargetUser, TargetID: userID,
			Details: map[string]any{
				"is_admin": auditChange(true, false), "admin_from_groups": auditChange(true, false), "reason": reason,
			},
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// adminGroupNames are the groups the mappings give instance admin to, sorted.
func adminGroupNames(mappings []groupMapping) []string {
	var names []string
	for _, m := range mappings {
		if m.isAdminTarget() {
			names = append(names, m.Group)
		}
	}
	slices.Sort(names)
	return names
}

// endAdminTarget runs when the admin switch is turned off: the mappings to instance admin and the
// exclusions of that right go too, so that a later switch on cannot give it back by surprise (and
// the mapping table can be saved while the switch is off, which refuses such a row). The caller
// holds the provider lock exclusively.
func endAdminTarget(ctx context.Context, tx pgx.Tx) error {
	before, err := loadGroupMappings(ctx, tx)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM oidc_group_exclusions WHERE team_id IS NULL`); err != nil {
		return err
	}
	if !hasAdminTarget(before.Mappings) {
		return nil
	}
	if _, err := tx.Exec(ctx, `DELETE FROM oidc_group_mappings WHERE team_id IS NULL`); err != nil {
		return err
	}
	after, err := loadGroupMappings(ctx, tx)
	if err != nil {
		return err
	}
	return recordAudit(ctx, tx, auditEntry{
		Kind: auditGroupMappings, TargetType: auditTargetSetting, TargetID: settingOIDCGroupsGrantAdmin,
		Details: map[string]any{"before": before.Mappings, "after": after.Mappings},
	})
}

// flaggedAdminLocks is the plan of a writer that may end group admins: those people FOR NO KEY
// UPDATE, the lock patchUser and the login take on them (and the one that makes an admin action
// of theirs, which holds them FOR SHARE, wait for the writer).
func flaggedAdminLocks(ctx context.Context, q idQuerier) (rowLocks, []string, error) {
	userIDs, err := queryIDs(ctx, q, flaggedAdminsQuery)
	if err != nil {
		return nil, nil, err
	}
	locks := make(rowLocks, len(userIDs))
	for _, userID := range userIDs {
		locks[userID] = lockNoKeyUpdate
	}
	return locks, userIDs, nil
}
