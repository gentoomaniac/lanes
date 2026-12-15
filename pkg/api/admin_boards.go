package api

import (
	"context"
	"encoding/json"
	"errors"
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
	ID           string    `json:"id"`
	Title        string    `json:"title"`
	Team         *namedRef `json:"team"`
	Owner        namedRef  `json:"owner"`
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
const adminBoardSelect = `
	SELECT b.id, b.title, t.id AS team_id, t.name AS team_name, o.id AS owner_id, o.name AS owner_name,
	       b.visibility, b.archived,
	       (SELECT count(*) FROM (
	            SELECT user_id FROM board_members WHERE board_id = b.id
	            UNION
	            SELECT user_id FROM team_members WHERE team_id = b.team_id AND b.visibility = 'team') members) AS member_count,
	       (SELECT count(*) FROM cards c WHERE c.board_id = b.id AND NOT c.archived) AS card_count,
	       greatest(b.created_at,
	                (SELECT max(a.created_at) FROM activity a WHERE a.board_id = b.id),
	                (SELECT max(c.updated_at) FROM cards c WHERE c.board_id = b.id)) AS last_activity,
	       b.created_at,
	       (bm.user_id IS NOT NULL OR (tm.user_id IS NOT NULL AND b.visibility = 'team')) AS is_member
	FROM boards b
	JOIN users o ON o.id = b.owner_id
	LEFT JOIN teams t ON t.id = b.team_id` + memberOfBoardJoin

func scanAdminBoard(row pgx.Row) (adminBoard, error) {
	var b adminBoard
	var teamID, teamName *string
	err := row.Scan(&b.ID, &b.Title, &teamID, &teamName, &b.Owner.ID, &b.Owner.Name, &b.Visibility, &b.Archived,
		&b.MemberCount, &b.CardCount, &b.LastActivity, &b.CreatedAt, &b.IsMember)
	if teamID != nil && teamName != nil {
		b.Team = &namedRef{ID: *teamID, Name: *teamName}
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

// listAdminBoards pages through all boards, newest activity first. Filters: q (title), team_id
// (an id, or "personal"), visibility and archived (true or false).
func (s *Server) listAdminBoards(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	query := r.URL.Query()
	var filter adminBoardsFilter
	if q := strings.TrimSpace(query.Get("q")); q != "" {
		filter.add(`b.title ILIKE '%' || ? || '%'`, escapeLike(q))
	}
	switch teamID := query.Get("team_id"); teamID {
	case "":
	case "personal":
		filter.conditions = append(filter.conditions, `b.team_id IS NULL`)
	default:
		teamID, err := parseID(teamID)
		if err != nil {
			return err
		}
		filter.add(`b.team_id = ?`, teamID)
	}
	switch visibility := query.Get("visibility"); visibility {
	case "":
	case "private", "team", "public":
		filter.add(`b.visibility = ?`, visibility)
	default:
		return badRequest("visibility must be private, team or public")
	}
	if userID := query.Get("user_id"); userID != "" {
		userID, err := parseID(userID)
		if err != nil {
			return err
		}
		// The same access rule as member_count: explicit members, plus the team's members on
		// team-visible boards.
		const isOwner = `b.owner_id = ?`
		const isMember = `(EXISTS (SELECT 1 FROM board_members m WHERE m.board_id = b.id AND m.user_id = ?)
			OR (b.visibility = 'team' AND EXISTS (SELECT 1 FROM team_members t WHERE t.team_id = b.team_id AND t.user_id = ?)))`
		switch relation := query.Get("relation"); relation {
		case "owner":
			filter.add(isOwner, userID)
		case "member":
			filter.add(isMember, userID)
		case "":
			filter.add(`(`+isOwner+` OR `+isMember+`)`, userID)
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

// makeBoardAdmin gives the user the explicit board admin role (also upgrading a lower one).
func makeBoardAdmin(ctx context.Context, tx pgx.Tx, boardID, userID string) error {
	_, err := tx.Exec(ctx,
		`INSERT INTO board_members (board_id, user_id, role) VALUES ($1, $2, 'admin')
		 ON CONFLICT (board_id, user_id) DO UPDATE SET role = 'admin'`, boardID, userID)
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

// lockUsersInOrder takes shared locks on the admin and the new owner together, in id order like
// patchUser's exclusive locks, so that two transactions cannot wait for each other's user row.
// Lock order of patchAdminBoard: users (this), team, board.
func lockUsersInOrder(ctx context.Context, tx pgx.Tx, userIDs ...string) error {
	_, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = ANY($1::uuid[]) ORDER BY id FOR SHARE`, userIDs)
	return err
}

// patchAdminBoard archives or restores a board, changes its visibility, moves it into a team or
// makes it personal, and transfers it to another owner. Making a board personal names the owner
// in the same call. A new owner must be an active user and becomes a board admin.
func (s *Server) patchAdminBoard(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var body struct {
		Archived   *bool            `json:"archived"`
		Visibility *string          `json:"visibility"`
		TeamID     optional[string] `json:"team_id"`
		OwnerID    *string          `json:"owner_id"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if body.OwnerID != nil {
		if _, err := parseID(*body.OwnerID); err != nil {
			return badRequest("owner_id is not a user id")
		}
	}
	if body.TeamID.Set && body.TeamID.Value != nil {
		if _, err := parseID(*body.TeamID.Value); err != nil {
			return badRequest("team_id is not a team id")
		}
	}

	var updated adminBoard
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		if body.OwnerID != nil {
			if err := lockUsersInOrder(r.Context(), tx, me.ID, *body.OwnerID); err != nil {
				return err
			}
		}
		if err := requireActiveAdminTx(r, tx, me); err != nil {
			return err
		}
		if body.TeamID.Set && body.TeamID.Value != nil {
			if err := lockTeam(r.Context(), tx, *body.TeamID.Value); err != nil {
				return err
			}
		}
		if err := lockBoard(r.Context(), tx, boardID); err != nil {
			return err
		}
		var visibility, ownerID string
		var teamID *string
		err := tx.QueryRow(r.Context(), `SELECT visibility, team_id, owner_id FROM boards WHERE id = $1`, boardID).
			Scan(&visibility, &teamID, &ownerID)
		if err != nil {
			return err
		}
		wasVisibility, wasTeamID, wasOwnerID := visibility, teamID, ownerID
		if body.Visibility != nil {
			visibility = *body.Visibility
		}
		if body.TeamID.Set {
			teamID = body.TeamID.Value
		}
		if err := checkBoardPlacement(visibility, teamID); err != nil {
			return err
		}
		if wasTeamID != nil && teamID == nil && body.OwnerID == nil {
			return badRequest("making a board personal needs an owner_id")
		}
		if body.OwnerID != nil {
			var isActive bool
			err := tx.QueryRow(r.Context(), `SELECT id, NOT deactivated FROM users WHERE id = $1 FOR SHARE`, *body.OwnerID).Scan(&ownerID, &isActive)
			if errors.Is(err, pgx.ErrNoRows) || (err == nil && !isActive) {
				return badRequest("the owner must be an active user")
			}
			if err != nil {
				return err
			}
			if err := makeBoardAdmin(r.Context(), tx, boardID, ownerID); err != nil {
				return err
			}
			err = logAdminActivity(r.Context(), tx, boardID, me.ID, "admin_transferred", map[string]any{"from": wasOwnerID, "to": ownerID})
			if err != nil {
				return err
			}
			// Making oneself the owner is joining by another way.
			if ownerID == me.ID {
				if err := logAdminActivity(r.Context(), tx, boardID, me.ID, "admin_joined", struct{}{}); err != nil {
					return err
				}
			}
		}
		if isTeamChanged := (wasTeamID == nil) != (teamID == nil) || (teamID != nil && !strings.EqualFold(*wasTeamID, *teamID)); isTeamChanged {
			err := logAdminActivity(r.Context(), tx, boardID, me.ID, "admin_moved", map[string]any{"from_team": wasTeamID, "to_team": teamID})
			if err != nil {
				return err
			}
		}
		if visibility != wasVisibility {
			err := logAdminActivity(r.Context(), tx, boardID, me.ID, "admin_visibility", map[string]any{"from": wasVisibility, "to": visibility})
			if err != nil {
				return err
			}
		}
		_, err = tx.Exec(r.Context(),
			`UPDATE boards SET archived = coalesce($2, archived), visibility = $3, team_id = $4, owner_id = $5 WHERE id = $1`,
			boardID, body.Archived, visibility, teamID, ownerID)
		if err != nil {
			return err
		}
		updated, err = loadAdminBoard(r.Context(), tx, me.ID, boardID)
		return err
	})
	if err != nil {
		return err
	}
	s.notify(r, event{BoardID: boardID, Type: "board.updated"})
	s.notify(r, event{BoardID: boardID, Type: "members.changed"})
	s.notifyChannelsChanged(r, "")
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

// joinAdminBoard makes the admin a board admin, which is the only way for an instance admin to
// read a board's content, and records that in the board's activity so that its members can see
// it happened. An admin who already administers the board changes nothing.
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
		if hasJoined = role < roleAdmin; hasJoined {
			if err := makeBoardAdmin(r.Context(), tx, boardID, me.ID); err != nil {
				return err
			}
			if err := logAdminActivity(r.Context(), tx, boardID, me.ID, "admin_joined", struct{}{}); err != nil {
				return err
			}
		}
		joined, err = loadAdminBoard(r.Context(), tx, me.ID, boardID)
		return err
	})
	if err != nil {
		return err
	}
	if hasJoined {
		s.notify(r, event{BoardID: boardID, Type: "members.changed"})
		s.notifyChannelsChanged(r, me.ID)
	}
	writeJSON(w, http.StatusOK, joined)
	return nil
}
