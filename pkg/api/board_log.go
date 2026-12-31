package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// The board log page (see "Board log" in docs/design.md): the rows of boardLogKinds, newest
// first, for the members the board's activity setting shows them to.

func (s *Server) registerBoardLogRoutes() {
	s.routePublicRead("GET /api/boards/{id}/log", s.listBoardLog)
}

// boardLogItem is a row of the feed and the names of the people and teams it is about, read now:
// a person who renamed themselves or left the instance does not stay in the log by an old name.
type boardLogItem struct {
	boardActivityItem
	SubjectUserName *string `json:"subject_user_name"`
	// SubjectTeamName is null for a team the viewer is not in: they may not know it by name.
	SubjectTeamName *string `json:"subject_team_name"`
}

type boardLogPage struct {
	Items   []boardLogItem `json:"items"`
	HasMore bool           `json:"has_more"`
}

// logKindsOf reads the type filter: groups of boardLogGroups, separated by commas. No filter is
// every kind of the log.
func logKindsOf(types string) ([]activityKind, error) {
	if types == "" {
		return boardLogKinds, nil
	}
	var kinds []activityKind
	for _, name := range strings.Split(types, ",") {
		group, isGroup := boardLogGroups[name]
		if !isGroup {
			return nil, badRequest("type must be a comma-separated list of lists, people, cards, board, labels and automation")
		}
		kinds = append(kinds, group...)
	}
	slices.Sort(kinds)
	return slices.Compact(kinds), nil
}

// listBoardLog answers 403 to a member the board's activity setting excludes and to a reader who
// is not a member, whatever the setting says: the log holds what the board no longer shows.
func (s *Server) listBoardLog(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	role, err := s.requireBoardRole(r.Context(), me, boardID, roleViewer)
	if err != nil {
		return err
	}
	if ok, err := canSeeBoardActivity(r.Context(), s.db, boardID, role); err != nil {
		return err
	} else if !ok {
		return errForbidden
	}
	kinds, err := logKindsOf(r.URL.Query().Get("type"))
	if err != nil {
		return err
	}
	limit, err := pageLimit(r, activityPageSize, activityPageSize)
	if err != nil {
		return err
	}
	beforeID, beforeAt, err := activityRowCursor(r)
	if err != nil {
		return err
	}
	feed, err := s.readBoardFeed(r.Context(), me, roleViewer, boardFeedQuery{
		boardID: boardID, kinds: kinds, beforeID: beforeID, beforeAt: beforeAt, limit: limit,
	})
	if err != nil {
		return err
	}
	page := boardLogPage{Items: make([]boardLogItem, len(feed.Items)), HasMore: feed.HasMore}
	for i, item := range feed.Items {
		page.Items[i].boardActivityItem = item
	}
	if err := nameSubjects(r.Context(), s.db, userIDOf(me), page.Items); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, page)
	return nil
}

// nameSubjects fills in the names of the person and the team that the rows of the people group
// are about. A name is never stored in the row: it is the current one, and a team is named only
// to someone in it (the rule of botBadgesOf: the team endpoint answers outsiders 404).
func nameSubjects(ctx context.Context, db querier, viewerID string, items []boardLogItem) error {
	isPeopleKind := map[string]bool{}
	for _, kind := range boardLogGroups["people"] {
		isPeopleKind[string(kind)] = true
	}
	type subject struct {
		UserID string `json:"user_id"`
		TeamID string `json:"team_id"`
	}
	subjects := make([]subject, len(items))
	var userIDs, teamIDs []string
	for i, item := range items {
		if !isPeopleKind[item.Kind] {
			continue
		}
		_ = json.Unmarshal(item.Data, &subjects[i]) // data of another shape names nobody
		userIDs, teamIDs = appendID(userIDs, subjects[i].UserID), appendID(teamIDs, subjects[i].TeamID)
	}
	userNames, err := namesOf(ctx, db, `SELECT id::text, name FROM users WHERE id = ANY($1::uuid[])`, userIDs)
	if err != nil {
		return err
	}
	teamNames, err := namesOf(ctx, db,
		`SELECT t.id::text, t.name FROM teams t JOIN team_members tm ON tm.team_id = t.id AND tm.user_id = $2
		 WHERE t.id = ANY($1::uuid[])`, teamIDs, viewerID)
	if err != nil {
		return err
	}
	for i := range items {
		items[i].SubjectUserName = userNames[strings.ToLower(subjects[i].UserID)]
		items[i].SubjectTeamName = teamNames[strings.ToLower(subjects[i].TeamID)]
	}
	return nil
}

// namesOf runs a query of (id, name) rows for the ids and the extra arguments, and returns the
// names by id. An id without a row has no entry.
func namesOf(ctx context.Context, db querier, query string, ids []string, args ...any) (map[string]*string, error) {
	names := map[string]*string{}
	if len(ids) == 0 {
		return names, nil
	}
	rows, err := db.Query(ctx, query, append([]any{ids}, args...)...)
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ ID, Name string }])
	if err != nil {
		return nil, err
	}
	for _, row := range found {
		names[row.ID] = &row.Name
	}
	return names, nil
}
