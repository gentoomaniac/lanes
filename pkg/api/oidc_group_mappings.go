package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// The table of group mappings of the OIDC provider, as one list that is read and replaced whole
// (see "Group claims" in docs/design.md).

type groupMapping struct {
	Group  string `json:"group"`
	TeamID string `json:"team_id"`
	Role   string `json:"role" enum:"owner,admin,member"`
}

type groupMappingsBody struct {
	Mappings []groupMapping `json:"mappings"`
}

type groupMappingsResponse struct {
	Mappings []groupMapping `json:"mappings"`
	// GrantedMembers is how many memberships a sync gave, which emptying the claim turns into
	// ordinary ones: the page names the number in its confirm text.
	GrantedMembers int `json:"granted_members"`
}

func (s *Server) registerGroupMappingRoutes() {
	s.routeAuthed("GET /api/admin/oidc/group-mappings", s.getGroupMappings)
	s.routeAuthed("PUT /api/admin/oidc/group-mappings", s.putGroupMappings)
}

// mappedTeamsQuery selects the teams that the mappings name.
const mappedTeamsQuery = `SELECT DISTINCT team_id FROM oidc_group_mappings WHERE team_id IS NOT NULL`

func loadGroupMappings(ctx context.Context, q querier) (groupMappingsResponse, error) {
	rows, err := q.Query(ctx,
		`SELECT group_name, team_id, role FROM oidc_group_mappings WHERE team_id IS NOT NULL ORDER BY group_name, team_id`)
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
	err = q.QueryRow(ctx, `SELECT count(*) FROM team_members WHERE oidc_granted`).Scan(&loaded.GrantedMembers)
	return loaded, err
}

func (s *Server) getGroupMappings(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	var loaded groupMappingsResponse
	err := s.inTx(r.Context(), func(tx pgx.Tx) error {
		if err := requireActiveAdminTx(r, tx, me); err != nil {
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
		if teamRank(m.Role) == 0 {
			return nil, badRequest("a role must be owner, admin or member")
		}
		teamID, err := parseID(m.TeamID)
		if err != nil {
			return nil, badRequest("a mapping needs the id of a team")
		}
		m.TeamID = teamID
		if seen[key{m.Group, teamID}] {
			return nil, badRequest("a group may be mapped to a team once")
		}
		seen[key{m.Group, teamID}] = true
		teamIDs = append(teamIDs, teamID)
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

	var oldTeamIDs []string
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
		return txPlan{Teams: teams, teamsMayVanish: true}, nil
	}
	var saved groupMappingsResponse
	err = s.inTxReplanned(r.Context(), plan, func(tx pgx.Tx) error {
		if err := requireActiveAdminTx(r, tx, me); err != nil {
			return err
		}
		if err := requireSudoTx(r, tx, me); err != nil {
			return err
		}
		if err := requireSameIDs(r.Context(), tx, oldTeamIDs, mappedTeamsQuery); err != nil {
			return err
		}
		if err := lockProviderSettings(r.Context(), tx, oidcProviderID, true); err != nil {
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
		if _, err := tx.Exec(r.Context(), `DELETE FROM oidc_group_mappings`); err != nil {
			return err
		}
		groups, teamIDs, roles := make([]string, 0, len(body.Mappings)), make([]string, 0, len(body.Mappings)), make([]string, 0, len(body.Mappings))
		for _, m := range body.Mappings {
			groups, teamIDs, roles = append(groups, m.Group), append(teamIDs, m.TeamID), append(roles, m.Role)
		}
		_, err = tx.Exec(r.Context(),
			`INSERT INTO oidc_group_mappings (group_name, team_id, role) SELECT * FROM unnest($1::text[], $2::uuid[], $3::text[])`,
			groups, teamIDs, roles)
		if err != nil {
			return err
		}
		if saved, err = loadGroupMappings(r.Context(), tx); err != nil {
			return err
		}
		return recordAudit(r.Context(), tx, auditEntry{
			Kind: auditGroupMappings, TargetType: auditTargetSetting, TargetID: settingOIDCGroupsClaim,
			Details: map[string]any{"before": before.Mappings, "after": saved.Mappings},
		})
	})
	if err != nil {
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
