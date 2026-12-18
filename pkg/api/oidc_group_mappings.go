package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// The table of group mappings of the OIDC provider, as one list that is read and replaced whole
// (see "Group claims" in docs/design.md).

// groupMapping maps a group to a role in a team, or to instance admin when it has neither team
// nor role.
type groupMapping struct {
	Group  string `json:"group"`
	TeamID string `json:"team_id"`
	Role   string `json:"role" enum:",owner,admin,member"`
}

func (m groupMapping) isAdminTarget() bool { return m.TeamID == "" }

func hasAdminTarget(mappings []groupMapping) bool {
	return slices.ContainsFunc(mappings, groupMapping.isAdminTarget)
}

type groupMappingsBody struct {
	Mappings []groupMapping `json:"mappings"`
	// Code is a current code of the admin's own second step, asked while they have two-step on (see requireFreshFactorTx).
	Code string `json:"code"`
}

type groupMappingsResponse struct {
	Mappings []groupMapping `json:"mappings"`
	// GrantedMembers is how many memberships a sync gave, which emptying the claim turns into
	// ordinary ones: the page names the number in its confirm text.
	GrantedMembers int `json:"granted_members"`
	// GrantedAdmins is how many instance admins a sync made, who lose the right when the claim
	// is emptied or the admin switch turned off.
	GrantedAdmins int `json:"granted_admins"`
}

func (s *Server) registerGroupMappingRoutes() {
	s.routeAuthed("GET /api/admin/oidc/group-mappings", s.getGroupMappings)
	s.routeAuthed("PUT /api/admin/oidc/group-mappings", s.putGroupMappings)
	s.routeAuthed("GET /api/admin/oidc/my-groups", s.getMyGroups)
}

// getMyGroups lists the groups that the admin's own session was signed in with, to suggest names
// in the mapping form instead of typing them blind. Nobody else's groups are ever shown; a
// session that did not come from the provider (or came before the groups were read) has none.
func (s *Server) getMyGroups(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	groups := []string{}
	secret, _ := sessionSecretOf(r) // the admin check below fails without a session
	err := s.inTx(r.Context(), func(tx pgx.Tx) error {
		if err := s.requireActiveAdminTx(r, tx, me); err != nil {
			return err
		}
		err := tx.QueryRow(r.Context(),
			`SELECT o.groups FROM sessions s JOIN session_oidc o ON o.session_id = s.id
			 WHERE `+secretMatches("$1")+` AND s.user_id = $2 AND s.expires_at > now() AND o.groups IS NOT NULL`,
			hashToken(secret), me.ID).Scan(&groups)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, struct {
		Groups []string `json:"groups"`
	}{groups})
	return nil
}

// mappedTeamsQuery selects the teams that the mappings name.
const mappedTeamsQuery = `SELECT DISTINCT team_id FROM oidc_group_mappings WHERE team_id IS NOT NULL`

func loadGroupMappings(ctx context.Context, q querier) (groupMappingsResponse, error) {
	rows, err := q.Query(ctx,
		`SELECT group_name, coalesce(team_id::text, ''), coalesce(role, '') FROM oidc_group_mappings ORDER BY group_name, team_id`)
	if err != nil {
		return groupMappingsResponse{}, err
	}
	loaded := groupMappingsResponse{}
	loaded.Mappings, err = pgx.CollectRows(rows, pgx.RowToStructByPos[groupMapping])
	if err != nil {
		return groupMappingsResponse{}, err
	}
	if loaded.Mappings == nil {
		loaded.Mappings = []groupMapping{}
	}
	err = q.QueryRow(ctx, `SELECT (SELECT count(*) FROM team_members WHERE oidc_granted), (SELECT count(*) FROM users WHERE admin_from_groups)`).
		Scan(&loaded.GrantedMembers, &loaded.GrantedAdmins)
	return loaded, err
}

func (s *Server) getGroupMappings(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	var loaded groupMappingsResponse
	err := s.inTx(r.Context(), func(tx pgx.Tx) error {
		if err := s.requireActiveAdminTx(r, tx, me); err != nil {
			return err
		}
		var err error
		loaded, err = loadGroupMappings(r.Context(), tx)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, loaded)
	return nil
}

// validateGroupMappings refuses a list that cannot be saved and returns its team ids, in order.
func validateGroupMappings(mappings []groupMapping) ([]string, error) {
	if len(mappings) > maxGroupMappings {
		return nil, badRequest("at most 200 group mappings are allowed")
	}
	type key struct{ group, teamID string }
	seen := map[key]bool{}
	var teamIDs []string
	for i := range mappings {
		m := &mappings[i]
		if !utf8.ValidString(m.Group) || !isUsableGroupName(m.Group) {
			return nil, badRequest("a group name must be 1 to 255 bytes without control characters")
		}
		// A mapping to instance admin has neither a team nor a role.
		if (m.TeamID == "") != (m.Role == "") {
			return nil, badRequest("a mapping needs a team and a role, or neither for instance admin")
		}
		teamID := ""
		if !m.isAdminTarget() {
			if teamRank(m.Role) == 0 {
				return nil, badRequest("a role must be owner, admin or member")
			}
			var err error
			if teamID, err = parseID(m.TeamID); err != nil {
				return nil, badRequest("a mapping needs the id of a team")
			}
			m.TeamID = teamID
			teamIDs = append(teamIDs, teamID)
		}
		if seen[key{m.Group, teamID}] {
			return nil, badRequest("a group may be mapped to a team, or to instance admin, once")
		}
		seen[key{m.Group, teamID}] = true
	}
	slices.Sort(teamIDs)
	return slices.Compact(teamIDs), nil
}

// putGroupMappings replaces the whole list. Its teams, old and new, are locked FOR SHARE before
// the provider lock, in the order of every plan (users, teams, then the provider): a login's sync
// holds its changed teams and then waits for the provider's shared lock, which this transaction
// holds exclusively while it writes, so the teams must not be taken after it.
func (s *Server) putGroupMappings(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	var body groupMappingsBody
	if err := readJSON(r, &body); err != nil {
		return err
	}
	newTeamIDs, err := validateGroupMappings(body.Mappings)
	if err != nil {
		return err
	}

	var oldTeamIDs, flaggedAdminIDs []string
	var oldAdminGroups []string
	newAdminGroups := adminGroupNames(body.Mappings)
	isChangingAdminGroups := func() bool { return !slices.Equal(oldAdminGroups, newAdminGroups) }
	plan := func() (txPlan, error) {
		// Read on every attempt: a team deleted since the last one is "no such team", not a stale plan.
		existing, err := queryIDs(r.Context(), s.db, `SELECT id FROM teams WHERE id = ANY($1::uuid[])`, nonNil(newTeamIDs))
		if err != nil {
			return txPlan{}, err
		}
		if len(existing) != len(newTeamIDs) {
			return txPlan{}, badRequest("no such team")
		}
		if oldTeamIDs, err = queryIDs(r.Context(), s.db, mappedTeamsQuery); err != nil {
			return txPlan{}, err
		}
		teams := rowLocks{}
		for _, teamID := range slices.Concat(oldTeamIDs, newTeamIDs) {
			teams.raise(teamID, lockShare)
		}
		planned := txPlan{Teams: teams, teamsMayVanish: true}
		rows, err := s.db.Query(r.Context(), `SELECT group_name FROM oidc_group_mappings WHERE team_id IS NULL ORDER BY group_name`)
		if err != nil {
			return txPlan{}, err
		}
		if oldAdminGroups, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return txPlan{}, err
		}
		// Changing which groups give instance admin ends the admin sessions made so far and the
		// right of the admins who are no longer in such a group: they come first in the lock
		// order, before the teams.
		flaggedAdminIDs = nil
		if isChangingAdminGroups() {
			planned.Users, flaggedAdminIDs, err = flaggedAdminLocks(r.Context(), s.db)
		}
		return planned, err
	}
	aead, err := s.twoFactorCipher(r.Context())
	if err != nil {
		return err
	}
	guess, err := s.startCodeGuess(r, me.ID, "admin", body.Code != "")
	if err != nil {
		return err
	}
	var saved groupMappingsResponse
	err = s.inTxReplanned(r.Context(), plan, func(tx pgx.Tx) error {
		// The mappings decide who gets in, so only a local admin changes them.
		if err := s.requireLocalAdminTx(r, tx, me, "change the group mappings"); err != nil {
			return err
		}
		if err := requireSudoTx(r, tx, me); err != nil {
			return err
		}
		// A mapping to instance admin or a team makes admins by the provider: the same reason as for the sign-in settings.
		if _, err := s.requireFreshFactorTx(r, tx, me, body.Code, aead); err != nil {
			return err
		}
		if err := requireSameIDs(r.Context(), tx, oldTeamIDs, mappedTeamsQuery); err != nil {
			return err
		}
		if err := lockProviderSettings(r.Context(), tx, oidcProviderID, true); err != nil {
			return err
		}
		// Decided again under the lock: a change that committed while this waited for it may
		// have ended the right.
		if err := s.requireLocalAdminTx(r, tx, me, "change the group mappings"); err != nil {
			return err
		}
		before, err := loadGroupMappings(r.Context(), tx)
		if err != nil {
			return err
		}
		saved = before
		if slices.EqualFunc(sortedMappings(before.Mappings), sortedMappings(body.Mappings), func(a, b groupMapping) bool { return a == b }) {
			return nil
		}
		// The mappings only change under the lock just taken: a different state than the plan
		// saw means the admins to lock were not the right ones.
		if !slices.Equal(adminGroupNames(before.Mappings), oldAdminGroups) {
			return errPlanStale
		}
		if hasAdminTarget(body.Mappings) {
			settings, err := s.loadOIDCSettings(r.Context(), tx)
			if err != nil {
				return err
			}
			if !settings.GroupsGrantAdmin {
				return badRequest("turn on admin rights from groups before mapping a group to instance admin")
			}
		}
		if isChangingAdminGroups() {
			if err := requireSameIDs(r.Context(), tx, flaggedAdminIDs, flaggedAdminsQuery); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM oidc_group_mappings`); err != nil {
			return err
		}
		groups, teamIDs, roles := make([]string, 0, len(body.Mappings)), make([]string, 0, len(body.Mappings)), make([]string, 0, len(body.Mappings))
		for _, m := range body.Mappings {
			groups, teamIDs, roles = append(groups, m.Group), append(teamIDs, m.TeamID), append(roles, m.Role)
		}
		_, err = tx.Exec(r.Context(),
			`INSERT INTO oidc_group_mappings (group_name, team_id, role)
			 SELECT group_name, nullif(team_id, '')::uuid, nullif(role, '') FROM unnest($1::text[], $2::text[], $3::text[]) AS m(group_name, team_id, role)`,
			groups, teamIDs, roles)
		if err != nil {
			return err
		}
		if isChangingAdminGroups() {
			if err := endGroupAdmins(r.Context(), tx, revokedMappingChanged, newAdminGroups); err != nil {
				return err
			}
		}
		if saved, err = loadGroupMappings(r.Context(), tx); err != nil {
			return err
		}
		return recordAudit(r.Context(), tx, auditEntry{
			Kind: auditGroupMappings, TargetType: auditTargetSetting, TargetID: settingOIDCGroupsClaim,
			Details: map[string]any{"before": before.Mappings, "after": saved.Mappings},
		})
	})
	if err := guess.finish(err); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, saved)
	return nil
}

// sortedMappings is the list in the order loadGroupMappings returns it, to compare two lists.
func sortedMappings(mappings []groupMapping) []groupMapping {
	return slices.SortedFunc(slices.Values(mappings), func(a, b groupMapping) int {
		return strings.Compare(a.Group+"\x00"+a.TeamID, b.Group+"\x00"+b.TeamID)
	})
}
