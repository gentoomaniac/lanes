package api

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"
)

// Team membership from the groups claim of the OIDC provider: reading the claim, the sync that a
// login runs, and the mappings of groups to teams (see "Group claims" in docs/design.md).

const (
	// maxClaimGroups is how many entries the groups claim may have; a bigger one is unreadable.
	maxClaimGroups = 1000
	// maxGroupNameBytes is the longest group name that is read or mapped.
	maxGroupNameBytes = 255
	// maxGroupMappings is how many rows the mapping table may have.
	maxGroupMappings = 200
)

// Why the groups of an ID token cannot be read, as the audit log says it.
const (
	groupsUnreadableOverage = "overage"
	groupsUnreadableTooMany = "too_many"
	groupsUnreadableType    = "type"
)

// claimedGroups is what the groups claim of an ID token says.
type claimedGroups struct {
	Names []string
	// Unreadable is why the claim cannot be used, empty when it can. The sync is skipped then:
	// guessing would take rights away or give them on a wrong reading.
	Unreadable string
}

// readGroupsClaim reads the claim of the ID token's claims. An absent claim is an empty set (a
// provider leaves it out for a person without groups, and "keep everything" would let a removal
// never happen). A string is one group, an array of strings the groups, nothing is split on commas.
// Names that are too long or hold control characters are dropped, not matched.
func readGroupsClaim(claims map[string]json.RawMessage, claim string) claimedGroups {
	// Entra ID sends these in place of the list for a person in many groups.
	var overage map[string]json.RawMessage
	if json.Unmarshal(claims["_claim_names"], &overage) == nil {
		if _, isNamed := overage[claim]; isNamed {
			return claimedGroups{Unreadable: groupsUnreadableOverage}
		}
	}
	var hasGroups verifiedFlag
	if json.Unmarshal(claims["hasgroups"], &hasGroups) == nil && bool(hasGroups) {
		return claimedGroups{Unreadable: groupsUnreadableOverage}
	}

	raw, isPresent := claims[claim]
	if !isPresent || string(raw) == "null" {
		return claimedGroups{}
	}
	var entries []string
	var one string
	var many []json.RawMessage
	switch {
	case json.Unmarshal(raw, &one) == nil:
		entries = []string{one}
	case json.Unmarshal(raw, &many) == nil:
		if len(many) > maxClaimGroups {
			return claimedGroups{Unreadable: groupsUnreadableTooMany}
		}
		for _, entry := range many {
			// Unmarshal would accept a null for a string; a null entry makes the claim unreadable.
			var name string
			if !bytes.HasPrefix(entry, []byte(`"`)) || json.Unmarshal(entry, &name) != nil {
				return claimedGroups{Unreadable: groupsUnreadableType}
			}
			entries = append(entries, name)
		}
	default:
		return claimedGroups{Unreadable: groupsUnreadableType}
	}
	var names []string
	for _, name := range entries {
		if isUsableGroupName(name) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return claimedGroups{Names: names}
}

func isUsableGroupName(name string) bool {
	return name != "" && len(name) <= maxGroupNameBytes && strings.IndexFunc(name, unicode.IsControl) < 0
}

// syncsGroups tells whether a login with this provider reads the groups claim.
func (p providerSettings) syncsGroups() bool { return p.ID == oidcProviderID && p.GroupsClaim != "" }

// A group sync gives a person the teams that the mappings give their groups, and takes back what
// an earlier sync gave. It runs in the transaction of a login (purpose login of the generic
// provider only), and touches rows that its own flag marks (team_members.oidc_granted) and no
// others. The diff is computed twice, once without locks to plan them and once under them.

type teamGrant struct {
	TeamID string `json:"team_id"`
	Role   string `json:"role"`
}

type teamRoleChange struct {
	TeamID string `json:"team_id"`
	From   string `json:"from"`
	To     string `json:"to"`
}

// groupSyncDiff is what a sync changes for one person. Every slice is in team id order and nil
// when empty, so that two diffs of the same state are equal under reflect.DeepEqual.
type groupSyncDiff struct {
	Added   []teamGrant
	Changed []teamRoleChange
	Removed []teamGrant
	// Kept are the rows the sync wanted to remove or demote and could not, as their member is the
	// last owner, and that were not marked yet: the audit row says it once.
	Kept []string
	// Unkept are marked rows that the groups give again as they are.
	Unkept []string
	// ClearedExclusions are the teams whose exclusion goes, the mapping no longer giving the team.
	ClearedExclusions []string
	// Admin is adminGranted or adminRevoked when the sync changes the person's instance admin
	// right, empty otherwise.
	Admin string
	// IsAdminExclusionCleared says the person's admin exclusion goes, the mapping no longer
	// giving the right.
	IsAdminExclusionCleared bool
}

// What a sync did with the instance admin right of a person.
const (
	adminGranted = "granted"
	adminRevoked = "revoked"
)

func (d groupSyncDiff) isEmpty() bool { return reflect.DeepEqual(d, groupSyncDiff{}) }

// hasAuditedChange tells whether a login writes an audit row for the diff: the clearing of an
// exclusion and of a "kept" mark are bookkeeping.
func (d groupSyncDiff) hasAuditedChange() bool {
	return len(d.Added)+len(d.Changed)+len(d.Removed)+len(d.Kept) > 0 || d.Admin != ""
}

// teamIDs are the teams whose rows or exclusions the sync writes.
func (d groupSyncDiff) teamIDs() []string {
	ids := slices.Concat(d.Kept, d.Unkept, d.ClearedExclusions)
	for _, grant := range d.Added {
		ids = append(ids, grant.TeamID)
	}
	for _, change := range d.Changed {
		ids = append(ids, change.TeamID)
	}
	for _, grant := range d.Removed {
		ids = append(ids, grant.TeamID)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func (d groupSyncDiff) removedTeamIDs() []string {
	ids := make([]string, 0, len(d.Removed))
	for _, grant := range d.Removed {
		ids = append(ids, grant.TeamID)
	}
	return ids
}

// heldMembership is a row of team_members as the sync sees it.
type heldMembership struct {
	role              string
	isGranted, isKept bool
}

// computeGroupSync works out what the groups change for the user. userID is empty for a person
// whose account the login is about to create, who is then a member of joining, the teams the
// account is made with (an invite's team): ordinary memberships that the sync leaves alone.
// isAdminGranting is the switch that lets a mapping make instance admins.
func computeGroupSync(ctx context.Context, q querier, userID string, groups, joining []string, isAdminGranting bool) (groupSyncDiff, error) {
	if groups == nil {
		groups = []string{}
	}
	rows, err := q.Query(ctx, `SELECT team_id, role FROM oidc_group_mappings WHERE team_id IS NOT NULL AND group_name = ANY($1)`, groups)
	if err != nil {
		return groupSyncDiff{}, err
	}
	givenRoles, err := pgx.CollectRows(rows, pgx.RowToStructByPos[teamGrant])
	if err != nil {
		return groupSyncDiff{}, err
	}
	desired := map[string]string{} // team id -> the highest role a matching group gives
	for _, given := range givenRoles {
		if teamRank(given.Role) > teamRank(desired[given.TeamID]) {
			desired[given.TeamID] = given.Role
		}
	}

	held := map[string]heldMembership{}
	excluded := map[string]bool{}
	for _, teamID := range joining {
		held[teamID] = heldMembership{role: teamRoleMember}
	}
	if userID != "" {
		rows, err = q.Query(ctx, `SELECT team_id, role, oidc_granted, oidc_kept FROM team_members WHERE user_id = $1`, userID)
		if err != nil {
			return groupSyncDiff{}, err
		}
		type heldRow struct {
			teamID string
			heldMembership
		}
		heldRows, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (heldRow, error) {
			var h heldRow
			err := row.Scan(&h.teamID, &h.role, &h.isGranted, &h.isKept)
			return h, err
		})
		if err != nil {
			return groupSyncDiff{}, err
		}
		for _, h := range heldRows {
			held[h.teamID] = h.heldMembership
		}
		rows, err = q.Query(ctx, `SELECT team_id FROM oidc_group_exclusions WHERE user_id = $1 AND team_id IS NOT NULL`, userID)
		if err != nil {
			return groupSyncDiff{}, err
		}
		excludedIDs, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return groupSyncDiff{}, err
		}
		for _, teamID := range excludedIDs {
			excluded[teamID] = true
		}
	}

	var diff groupSyncDiff
	// A last owner cannot be demoted or removed: the sync keeps the row.
	isLastOwnerLeaving := func(teamID string, membership heldMembership, newRole string) (bool, error) {
		if membership.role != teamRoleOwner || newRole == teamRoleOwner {
			return false, nil
		}
		hasOther, err := hasAnotherOwner(ctx, q, teamID, userID)
		return !hasOther, err
	}
	for _, teamID := range slices.Sorted(maps.Keys(desired)) {
		role := desired[teamID]
		membership, isMember := held[teamID]
		switch {
		case !isMember:
			if !excluded[teamID] {
				diff.Added = append(diff.Added, teamGrant{teamID, role})
			}
		case !membership.isGranted:
			// A manual membership stays as it is, whatever the groups would give.
		case membership.role == role:
			if membership.isKept {
				diff.Unkept = append(diff.Unkept, teamID)
			}
		default:
			isLast, err := isLastOwnerLeaving(teamID, membership, role)
			if err != nil {
				return groupSyncDiff{}, err
			}
			switch {
			case !isLast:
				diff.Changed = append(diff.Changed, teamRoleChange{teamID, membership.role, role})
			case !membership.isKept:
				diff.Kept = append(diff.Kept, teamID)
			}
		}
	}
	for _, teamID := range slices.Sorted(maps.Keys(held)) {
		membership := held[teamID]
		if _, isDesired := desired[teamID]; isDesired || !membership.isGranted {
			continue
		}
		isLast, err := isLastOwnerLeaving(teamID, membership, "")
		if err != nil {
			return groupSyncDiff{}, err
		}
		switch {
		case !isLast:
			diff.Removed = append(diff.Removed, teamGrant{teamID, membership.role})
		case !membership.isKept:
			diff.Kept = append(diff.Kept, teamID)
		}
	}
	for _, teamID := range slices.Sorted(maps.Keys(excluded)) {
		if _, isDesired := desired[teamID]; !isDesired {
			diff.ClearedExclusions = append(diff.ClearedExclusions, teamID)
		}
	}
	slices.SortFunc(diff.Kept, strings.Compare)
	return diff, computeAdminSync(ctx, q, userID, groups, isAdminGranting, &diff)
}

// computeAdminSync adds to the diff what the groups change of the person's instance admin right.
// Like a membership, a right without the flag (a manual admin) is never touched, and a person who
// took a group-given right away by hand (the exclusion) does not get it again while a group gives
// it. Taking the right back is never skipped: the instance keeps a local admin anyway (patchUser).
func computeAdminSync(ctx context.Context, q querier, userID string, groups []string, isAdminGranting bool, diff *groupSyncDiff) error {
	var isMapped bool
	if isAdminGranting {
		err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM oidc_group_mappings WHERE team_id IS NULL AND group_name = ANY($1))`, groups).Scan(&isMapped)
		if err != nil {
			return err
		}
	}
	// A person without an account yet is no admin and has no exclusion.
	var isAdmin, isFromGroups, isExcluded bool
	if userID != "" {
		err := q.QueryRow(ctx,
			`SELECT is_admin, admin_from_groups, EXISTS (SELECT 1 FROM oidc_group_exclusions WHERE user_id = $1 AND team_id IS NULL)
			 FROM users WHERE id = $1`, userID).Scan(&isAdmin, &isFromGroups, &isExcluded)
		if err != nil {
			return err
		}
	}
	switch {
	case isMapped && !isAdmin && !isExcluded:
		diff.Admin = adminGranted
	case !isMapped && isFromGroups:
		diff.Admin = adminRevoked
	}
	diff.IsAdminExclusionCleared = !isMapped && isExcluded
	return nil
}

// groupSyncPlan is the diff of a login computed without locks, and the boards that the teams it
// removes the person from have: the locks of the login's plan.
type groupSyncPlan struct {
	diff     groupSyncDiff
	boardIDs []string
}

// teamsBoardsQuery selects the boards that matter to the teams $1: those they own and those they
// are members of, as teamBoardsQuery does for one team.
const teamsBoardsQuery = `SELECT b.id FROM boards b WHERE b.owner_team_id = ANY($1::uuid[])
	OR EXISTS (SELECT 1 FROM board_member_teams bt WHERE bt.board_id = b.id AND bt.team_id = ANY($1::uuid[]))`

// planGroupSync reads what the sync of a login would change, without a lock, and adds the locks
// it needs to plan: the teams it changes (FOR UPDATE) and the boards of those it removes the
// person from (the watches there are dropped). Most logins change nothing and add no lock.
func (s *Server) planGroupSync(ctx context.Context, plan txPlan, settings providerSettings, claims oidcClaims, userID string) (txPlan, groupSyncPlan, error) {
	if !settings.syncsGroups() || claims.Groups.Unreadable != "" {
		return plan, groupSyncPlan{}, nil
	}
	var joining []string
	if userID == "" {
		joining = slices.Collect(maps.Keys(plan.Teams))
	}
	diff, err := computeGroupSync(ctx, s.db, userID, claims.Groups.Names, joining, settings.GroupsGrantAdmin)
	if err != nil || diff.isEmpty() {
		return plan, groupSyncPlan{}, err
	}
	teams := rowLocks{}
	for id, mode := range plan.Teams {
		teams.raise(id, mode)
	}
	for _, teamID := range diff.teamIDs() {
		teams.raise(teamID, lockUpdate)
	}
	plan.Teams = teams
	plan.teamsMayVanish = true
	synced := groupSyncPlan{diff: diff}
	if removed := diff.removedTeamIDs(); len(removed) > 0 {
		if synced.boardIDs, err = queryIDs(ctx, s.db, teamsBoardsQuery, removed); err != nil {
			return plan, groupSyncPlan{}, err
		}
		plan = plan.readBoards(synced.boardIDs...)
	}
	return plan, synced, nil
}

// syncGroups applies the group sync in the transaction of a login, after the settings were found
// in force (the provider lock is held shared, so no mapping changes meanwhile). The diff is
// worked out again under the locks: a difference from the planned one means something changed
// since (a mapping, a team, a manual change) and the login plans again. It returns whether the
// login's session is an admin session (see holdsGroupAdmin).
func (s *Server) syncGroups(r *http.Request, tx pgx.Tx, settings providerSettings, claims oidcClaims, userID string, planned groupSyncPlan) (bool, error) {
	if err := s.applyGroupSync(r, tx, settings, claims, userID, planned); err != nil {
		return false, err
	}
	return holdsGroupAdmin(r.Context(), tx, settings, claims, userID)
}

// applyGroupSync does the group sync of syncGroups: the teams and the admin right of the person
// from the claim of the login. An unreadable claim keeps the teams and takes the admin right.
func (s *Server) applyGroupSync(r *http.Request, tx pgx.Tx, settings providerSettings, claims oidcClaims, userID string, planned groupSyncPlan) error {
	if !settings.syncsGroups() {
		return nil
	}
	if claims.Groups.Unreadable != "" {
		// The teams are kept, but an admin right is not: nothing says the person is still in the group.
		details := map[string]any{"provider": settings.ID, "reason": claims.Groups.Unreadable}
		isRevoked, err := revokeUnverifiedAdmin(r.Context(), tx, userID)
		if err != nil {
			return err
		}
		if isRevoked {
			details["admin"] = adminRevoked
		}
		return recordAudit(r.Context(), tx, auditEntry{
			ActorID: userID, Kind: auditGroupsUnreadable, TargetType: auditTargetUser, TargetID: userID, Details: details,
		})
	}
	diff, err := computeGroupSync(r.Context(), tx, userID, claims.Groups.Names, nil, settings.GroupsGrantAdmin)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(diff, planned.diff) {
		return errPlanStale
	}
	if diff.isEmpty() {
		return nil
	}
	if removed := diff.removedTeamIDs(); len(removed) > 0 {
		if err := requireSameIDs(r.Context(), tx, planned.boardIDs, teamsBoardsQuery, removed); err != nil {
			return err
		}
	}
	for _, grant := range diff.Added {
		if err := insertTeamMember(r, tx, grant.TeamID, userID, grant.Role, "", true); err != nil {
			return err
		}
	}
	for _, change := range diff.Changed {
		if err := setTeamMemberRole(r, tx, change.TeamID, userID, change.To, true); err != nil {
			return err
		}
	}
	for _, grant := range diff.Removed {
		if _, err := removeTeamMember(r, tx, grant.TeamID, userID, true); err != nil {
			return err
		}
	}
	_, err = tx.Exec(r.Context(), `UPDATE team_members SET oidc_kept = true WHERE user_id = $1 AND team_id = ANY($2::uuid[])`, userID, nonNil(diff.Kept))
	if err != nil {
		return err
	}
	_, err = tx.Exec(r.Context(), `UPDATE team_members SET oidc_kept = false WHERE user_id = $1 AND team_id = ANY($2::uuid[])`, userID, nonNil(diff.Unkept))
	if err != nil {
		return err
	}
	_, err = tx.Exec(r.Context(), `DELETE FROM oidc_group_exclusions WHERE user_id = $1 AND team_id = ANY($2::uuid[])`, userID, nonNil(diff.ClearedExclusions))
	if err != nil {
		return err
	}
	if err := applyAdminSync(r.Context(), tx, userID, diff); err != nil || !diff.hasAuditedChange() {
		return err
	}
	// The group names are not copied into the row: the teams say enough, and a claim can be long.
	details := map[string]any{"provider": settings.ID}
	if len(diff.Added) > 0 {
		details["added"] = diff.Added
	}
	if len(diff.Changed) > 0 {
		details["changed"] = diff.Changed
	}
	if len(diff.Removed) > 0 {
		details["removed"] = diff.Removed
	}
	if len(diff.Kept) > 0 {
		kept := make([]map[string]string, 0, len(diff.Kept))
		for _, teamID := range diff.Kept {
			kept = append(kept, map[string]string{"team_id": teamID, "reason": "last_owner"})
		}
		details["kept"] = kept
	}
	if diff.Admin != "" {
		details["admin"] = diff.Admin
	}
	return recordAudit(r.Context(), tx, auditEntry{
		ActorID: userID, Kind: auditGroupsSynced, TargetType: auditTargetUser, TargetID: userID, Details: details,
	})
}

// applyAdminSync writes the change of the instance admin right that the diff holds. The person's
// row is held by the login's plan (or is the account the login just made).
func applyAdminSync(ctx context.Context, tx pgx.Tx, userID string, diff groupSyncDiff) error {
	if diff.Admin != "" {
		_, err := tx.Exec(ctx, `UPDATE users SET is_admin = $2, admin_from_groups = $2 WHERE id = $1`, userID, diff.Admin == adminGranted)
		if err != nil {
			return err
		}
	}
	if diff.IsAdminExclusionCleared {
		_, err := tx.Exec(ctx, `DELETE FROM oidc_group_exclusions WHERE user_id = $1 AND team_id IS NULL`, userID)
		return err
	}
	return nil
}

// nonNil gives pgx an empty array, and JSON an empty list, for a nil slice.
func nonNil[T any](list []T) []T {
	if list == nil {
		return []T{}
	}
	return list
}

// endGroupGrants runs when the claim is emptied: the memberships the groups gave become ordinary
// ones (so that a later switch on cannot remove them by surprise) and the exclusions go. The
// caller holds the provider lock exclusively; no team lock is needed, as no membership and no
// role changes (see "Lock plans of the two writers" in docs/design.md).
func endGroupGrants(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, `UPDATE team_members SET oidc_granted = false, oidc_kept = false WHERE oidc_granted OR oidc_kept`); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM oidc_group_exclusions`)
	return err
}
