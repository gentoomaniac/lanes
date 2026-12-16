package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// adminBoardsPageSize is how many boards one page of the admin board list holds.
const adminBoardsPageSize = 50

type namedRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// adminBoard is a board as the admin panel shows it: metadata only. Card titles and the like
// stay hidden until the admin joins the board (see "Admin boards panel" in docs/design.md).
type adminBoard struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Exactly one of OwnerUser and OwnerTeam is set.
	OwnerUser    *namedRef `json:"owner_user"`
	OwnerTeam    *namedRef `json:"owner_team"`
	CreatedBy    *namedRef `json:"created_by"`
	Visibility   string    `json:"visibility"`
	Archived     bool      `json:"archived"`
	MemberCount  int       `json:"member_count"`
	CardCount    int       `json:"card_count"`
	LastActivity time.Time `json:"last_activity"`
	CreatedAt    time.Time `json:"created_at"`
	// IsMember is true when the calling admin already has access to the content.
	IsMember bool `json:"is_member"`
}

// adminBoardSelect reads every board with its counts in one statement (no query per board).
// $1 is the calling admin. The list wraps it in a subquery to page on the computed last_activity.
var adminBoardSelect = `
	SELECT b.id, b.title, ou.id AS owner_user_id, ou.name AS owner_user_name, ot.id AS owner_team_id,
	       ot.name AS owner_team_name, cb.id AS created_by, cb.name AS created_by_name,
	       b.visibility, b.archived,
	       (SELECT count(*) FROM (
	            SELECT b.owner_user_id AS user_id
	            UNION SELECT user_id FROM board_members WHERE board_id = b.id
	            UNION SELECT user_id FROM team_members WHERE team_id = b.owner_team_id
	            UNION SELECT tm.user_id FROM board_member_teams bt JOIN team_members tm ON tm.team_id = bt.team_id
	                  WHERE bt.board_id = b.id) members WHERE user_id IS NOT NULL) AS member_count,
	       (SELECT count(*) FROM cards c WHERE c.board_id = b.id AND NOT c.archived) AS card_count,
	       greatest(b.created_at,
	                (SELECT max(a.created_at) FROM activity a WHERE a.board_id = b.id),
	                (SELECT max(c.updated_at) FROM cards c WHERE c.board_id = b.id)) AS last_activity,
	       b.created_at,
	       ` + isMemberOfBoard + ` AS is_member
	FROM boards b
	LEFT JOIN users cb ON cb.id = b.created_by
	LEFT JOIN users ou ON ou.id = b.owner_user_id
	LEFT JOIN teams ot ON ot.id = b.owner_team_id`

func scanAdminBoard(row pgx.Row) (adminBoard, error) {
	var b adminBoard
	var ownerUserID, ownerUserName, ownerTeamID, ownerTeamName, createdByID, createdByName *string
	err := row.Scan(&b.ID, &b.Title, &ownerUserID, &ownerUserName, &ownerTeamID, &ownerTeamName, &createdByID, &createdByName,
		&b.Visibility, &b.Archived, &b.MemberCount, &b.CardCount, &b.LastActivity, &b.CreatedAt, &b.IsMember)
	if createdByID != nil && createdByName != nil {
		b.CreatedBy = &namedRef{ID: *createdByID, Name: *createdByName}
	}
	if ownerUserID != nil && ownerUserName != nil {
		b.OwnerUser = &namedRef{ID: *ownerUserID, Name: *ownerUserName}
	}
	if ownerTeamID != nil && ownerTeamName != nil {
		b.OwnerTeam = &namedRef{ID: *ownerTeamID, Name: *ownerTeamName}
	}
	return b, err
}

func loadAdminBoard(ctx context.Context, q rowQuerier, adminID, boardID string) (adminBoard, error) {
	return scanAdminBoard(q.QueryRow(ctx, adminBoardSelect+` WHERE b.id = $2`, adminID, boardID))
}

func (s *Server) registerAdminBoardRoutes() {
	s.routeAuthed("GET /api/admin/teams", s.listAdminTeams)
	s.routeAuthed("GET /api/admin/boards", s.listAdminBoards)
	s.routeAuthed("PATCH /api/admin/boards/{id}", s.patchAdminBoard)
	s.routeAuthed("DELETE /api/admin/boards/{id}", s.deleteAdminBoard)
	s.routeAuthed("POST /api/admin/boards/{id}/join", s.joinAdminBoard)
}

// listAdminTeams names every team, for the team filter and the "move to team" choice of the
// boards panel (GET /api/teams only lists the caller's own teams).
func (s *Server) listAdminTeams(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	var teams []namedRef
	err := s.inTx(r.Context(), func(tx pgx.Tx) error {
		if err := requireActiveAdminTx(r, tx, me); err != nil {
			return err
		}
		rows, err := tx.Query(r.Context(), `SELECT id, name FROM teams ORDER BY lower(name)`)
		if err != nil {
			return err
		}
		teams, err = pgx.CollectRows(rows, pgx.RowToStructByPos[namedRef])
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, teams)
	return nil
}

// adminBoardsFilter collects the WHERE conditions of the list; their arguments start at $2
// ($1 is the admin).
type adminBoardsFilter struct {
	conditions []string
	args       []any
}

// add appends a condition whose single "?" stands for arg.
func (f *adminBoardsFilter) add(condition string, arg any) {
	f.args = append(f.args, arg)
	f.conditions = append(f.conditions, strings.ReplaceAll(condition, "?", "$"+strconv.Itoa(len(f.args)+1)))
}

// parseAdminBoardsCursor reads "<last activity in microseconds>.<board id>" as the list returns it.
func parseAdminBoardsCursor(cursor string) (time.Time, string, error) {
	micros, boardID, found := strings.Cut(cursor, ".")
	n, err := strconv.ParseInt(micros, 10, 64)
	if _, idErr := parseID(boardID); !found || err != nil || idErr != nil {
		return time.Time{}, "", badRequest("invalid cursor")
	}
	return time.UnixMicro(n), boardID, nil
}

// listAdminBoards pages through all boards, newest activity first. Filters: q (title),
// owner_team_id (an id, or "personal" for boards owned by an account), visibility, archived
// (true or false) and user_id with relation (owner or member).
func (s *Server) listAdminBoards(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	query := r.URL.Query()
	var filter adminBoardsFilter
	if q := strings.TrimSpace(query.Get("q")); q != "" {
		filter.add(`b.title ILIKE '%' || ? || '%'`, escapeLike(q))
	}
	switch teamID := query.Get("owner_team_id"); teamID {
	case "":
	case "personal":
		filter.conditions = append(filter.conditions, `b.owner_team_id IS NULL`)
	default:
		teamID, err := parseID(teamID)
		if err != nil {
			return err
		}
		filter.add(`b.owner_team_id = ?`, teamID)
	}
	if visibility := query.Get("visibility"); visibility != "" {
		if err := checkVisibility(visibility); err != nil {
			return err
		}
		filter.add(`b.visibility = ?`, visibility)
	}
	if userID := query.Get("user_id"); userID != "" {
		userID, err := parseID(userID)
		if err != nil {
			return err
		}
		// The same access rule as everywhere else: an owner owns the board as an account or as an
		// owner or admin of the owning team; a member is anybody with a role on it, owners too.
		owns := fmt.Sprintf(`board_access_level(b.id, ?::uuid) = %d`, roleOwner)
		isMember := boardRoleAtLeastSQL("b.id", "?::uuid", roleViewer)
		switch relation := query.Get("relation"); relation {
		case "owner":
			filter.add(owns, userID)
		case "member", "":
			filter.add(isMember, userID)
		default:
			return badRequest("relation must be owner or member")
		}
	}
	switch archived := query.Get("archived"); archived {
	case "":
	case "true", "false":
		filter.add(`b.archived = ?`, archived == "true")
	default:
		return badRequest("archived must be true or false")
	}

	where := ""
	if len(filter.conditions) > 0 {
		where = ` WHERE ` + strings.Join(filter.conditions, ` AND `)
	}
	pageWhere := ""
	if cursor := query.Get("cursor"); cursor != "" {
		lastActivity, boardID, err := parseAdminBoardsCursor(cursor)
		if err != nil {
			return err
		}
		filter.args = append(filter.args, lastActivity, boardID)
		n := len(filter.args) + 1
		pageWhere = fmt.Sprintf(` WHERE (last_activity, id) < ($%d, $%d::uuid)`, n-1, n)
	}
	// One extra row tells whether there is a next page.
	var boards []adminBoard
	err := s.inTx(r.Context(), func(tx pgx.Tx) error {
		if err := requireActiveAdminTx(r, tx, me); err != nil {
			return err
		}
		rows, err := tx.Query(r.Context(),
			`SELECT * FROM (`+adminBoardSelect+where+`) boards`+pageWhere+
				` ORDER BY last_activity DESC, id DESC LIMIT `+strconv.Itoa(adminBoardsPageSize+1),
			append([]any{me.ID}, filter.args...)...)
		if err != nil {
			return err
		}
		boards, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (adminBoard, error) { return scanAdminBoard(row) })
		return err
	})
	if err != nil {
		return err
	}

	page := struct {
		Boards     []adminBoard `json:"boards"`
		NextCursor *string      `json:"next_cursor"`
	}{Boards: boards}
	if len(boards) > adminBoardsPageSize {
		page.Boards = boards[:adminBoardsPageSize]
		last := page.Boards[adminBoardsPageSize-1]
		cursor := fmt.Sprintf("%d.%s", last.LastActivity.UnixMicro(), last.ID)
		page.NextCursor = &cursor
	}
	writeJSON(w, http.StatusOK, page)
	return nil
}

// addBoardEditor makes the user an explicit editor of the board (also lifting a viewer).
func addBoardEditor(ctx context.Context, tx pgx.Tx, boardID, userID string) error {
	_, err := tx.Exec(ctx,
		`INSERT INTO board_members (board_id, user_id, role) VALUES ($1, $2, 'editor')
		 ON CONFLICT (board_id, user_id) DO UPDATE SET role = 'editor'`, boardID, userID)
	return err
}

// logAdminActivity records in the board's activity what an admin did that gives someone access,
// in the transaction of the change, so that the change cannot happen unrecorded.
func logAdminActivity(ctx context.Context, tx pgx.Tx, boardID, adminID, kind string, data any) error {
	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO activity (board_id, user_id, kind, data) VALUES ($1, $2, $3, $4)`,
		boardID, adminID, kind, payload)
	return err
}

// lockUsersInOrder takes shared locks on the given users together, in id order like patchUser's
// exclusive locks, so that two transactions cannot wait for each other's user row. They come
// before teams and boards (see lockBoard).
func lockUsersInOrder(ctx context.Context, tx pgx.Tx, userIDs ...string) error {
	return lockUsers(ctx, tx, lockShare, userIDs...)
}

// The row locks that lockUsers takes. A foreign key to a user takes KEY SHARE, which is what a
// transaction that merely references users needs to hold early; patchUser takes UPDATE. The
// acting account of a request is held FOR SHARE (see inTxWithLocks), which a handler that
// changes the row itself takes as FOR NO KEY UPDATE from the start: asking for more later is an
// upgrade, and two requests that both hold the weaker lock then wait for each other.
const (
	lockKeyShare    = "FOR KEY SHARE"
	lockShare       = "FOR SHARE"
	lockNoKeyUpdate = "FOR NO KEY UPDATE"
	lockUpdate      = "FOR UPDATE"
)

// lockUsersWithModes locks the users one by one in id order, each with its own mode, which has
// the order of lockUsers' single statement. Rows that do not exist are skipped.
func lockUsersWithModes(ctx context.Context, tx pgx.Tx, locks userLocks) error {
	ids := make([]string, 0, len(locks))
	for id, mode := range locks {
		if _, err := parseID(id); err == nil && mode != lockNone {
			ids = append(ids, strings.ToLower(id))
		}
	}
	for _, id := range sortedUnique(ids...) {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 `+locks[id], id); err != nil {
			return err
		}
	}
	return nil
}

// lockUsers locks the users in one statement, in id order, with the given row lock. Rows that do
// not exist are not an error here: whoever needs them finds them missing.
func lockUsers(ctx context.Context, tx pgx.Tx, mode string, userIDs ...string) error {
	ids := make([]string, 0, len(userIDs))
	for _, id := range userIDs {
		if _, err := parseID(id); err == nil {
			ids = append(ids, strings.ToLower(id))
		}
	}
	if len(ids) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = ANY($1::uuid[]) ORDER BY id `+mode, sortedUnique(ids...))
	return err
}

// patchAdminBoard archives or restores a board, changes its visibility and transfers it to an
// account (owner_user_id, who must be active) or to a team (owner_team_id). The previous owner
// stays on the board as an editor.
func (s *Server) patchAdminBoard(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var body struct {
		Archived    *bool   `json:"archived"`
		Visibility  *string `json:"visibility"`
		OwnerUserID *string `json:"owner_user_id"`
		OwnerTeamID *string `json:"owner_team_id"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if body.Visibility != nil {
		if err := checkVisibility(*body.Visibility); err != nil {
			return err
		}
	}
	var target *boardOwner
	switch {
	case body.OwnerUserID != nil && body.OwnerTeamID != nil:
		return badRequest("a board has one owner: owner_user_id or owner_team_id")
	case body.OwnerUserID != nil:
		if _, err := parseID(*body.OwnerUserID); err != nil {
			return badRequest("owner_user_id is not a user id")
		}
		target = &boardOwner{UserID: body.OwnerUserID}
	case body.OwnerTeamID != nil:
		if _, err := parseID(*body.OwnerTeamID); err != nil {
			return badRequest("owner_team_id is not a team id")
		}
		target = &boardOwner{TeamID: body.OwnerTeamID}
	}

	var updated adminBoard
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		// Lock order: users, teams, board (see lockBoard).
		var lockedFor boardOwner
		if target != nil {
			var err error
			if lockedFor, err = readBoardOwner(r.Context(), tx, boardID); err != nil {
				return err
			}
			if err := lockTransferUsers(r.Context(), tx, me.ID, lockedFor, *target); err != nil {
				return err
			}
		}
		if err := requireActiveAdminTx(r, tx, me); err != nil {
			return err
		}
		// Publishing a board and handing it to somebody else need a recently confirmed password.
		if target != nil || (body.Visibility != nil && *body.Visibility == visibilityWorld) {
			if err := requireSudoTx(r, tx, me); err != nil {
				return err
			}
		}
		if target != nil {
			if err := lockTransferTeams(r.Context(), tx, lockedFor, *target); err != nil {
				return err
			}
		}
		if err := lockBoard(r.Context(), tx, boardID); err != nil {
			return err
		}
		before, err := readBoardSettings(r.Context(), tx, boardID)
		if err != nil {
			return err
		}
		wasVisibility := before.Visibility
		if target != nil {
			from, err := transferBoardOwnership(r.Context(), tx, boardID, *target, lockedFor)
			if err != nil {
				return err
			}
			if err := recordBoardTransfer(r.Context(), tx, boardID, from, *target, true); err != nil {
				return err
			}
			if !from.equals(*target) {
				err = logAdminActivity(r.Context(), tx, boardID, me.ID, "admin_transferred", map[string]any{"from": from, "to": target})
				if err != nil {
					return err
				}
			}
			// Making oneself the owner is joining by another way.
			if target.UserID != nil && strings.EqualFold(*target.UserID, me.ID) {
				if err := logAdminActivity(r.Context(), tx, boardID, me.ID, "admin_joined", struct{}{}); err != nil {
					return err
				}
				if err := recordAudit(r.Context(), tx, auditEntry{
					Kind: auditBoardAdminJoined, TargetType: auditTargetBoard, TargetID: boardID,
					Details: map[string]any{"as_owner": true},
				}); err != nil {
					return err
				}
			}
		}
		if body.Visibility != nil && *body.Visibility != wasVisibility {
			err := logAdminActivity(r.Context(), tx, boardID, me.ID, "admin_visibility", map[string]any{"from": wasVisibility, "to": *body.Visibility})
			if err != nil {
				return err
			}
		}
		_, err = tx.Exec(r.Context(),
			`UPDATE boards SET archived = coalesce($2, archived), visibility = coalesce($3, visibility) WHERE id = $1`,
			boardID, body.Archived, body.Visibility)
		if err != nil {
			return err
		}
		if err := recordBoardSettingChanges(r.Context(), tx, boardID, before, true); err != nil {
			return err
		}
		updated, err = loadAdminBoard(r.Context(), tx, me.ID, boardID)
		if err != nil {
			return err
		}
		return notifyBoardAccessChanged(r, tx, boardID)
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, updated)
	return nil
}

func (s *Server) deleteAdminBoard(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	err = s.deleteBoardAfter(r, boardID, func(tx pgx.Tx) error { return requireActiveAdminTx(r, tx, me) })
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// joinAdminBoard makes the admin an editor of the board, which is the only way for an instance
// admin to read a board's content, and records that in the board's activity so that its members
// can see it happened. An admin who is already a member changes nothing.
func (s *Server) joinAdminBoard(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var joined adminBoard
	var hasJoined bool
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		if err := requireActiveAdminTx(r, tx, me); err != nil {
			return err
		}
		if err := lockBoard(r.Context(), tx, boardID); err != nil {
			return err
		}
		role, err := boardRoleOf(r.Context(), tx, me.ID, boardID)
		if err != nil {
			return err
		}
		if hasJoined = role < roleEditor; hasJoined {
			if err := addBoardEditor(r.Context(), tx, boardID, me.ID); err != nil {
				return err
			}
			if err := logAdminActivity(r.Context(), tx, boardID, me.ID, "admin_joined", struct{}{}); err != nil {
				return err
			}
			if err := recordAudit(r.Context(), tx, auditEntry{Kind: auditBoardAdminJoined, TargetType: auditTargetBoard, TargetID: boardID}); err != nil {
				return err
			}
		}
		joined, err = loadAdminBoard(r.Context(), tx, me.ID, boardID)
		if err != nil || !hasJoined {
			return err
		}
		if err := notify(r, tx, event{BoardID: boardID, Type: "members.changed"}); err != nil {
			return err
		}
		return notifyChannelsChanged(r, tx, me.ID)
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, joined)
	return nil
}
