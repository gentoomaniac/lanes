package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const defaultBackground = "color:#0079bf"

// defaultLabelColors are created, unnamed, on every new board (like Trello does).
var defaultLabelColors = []string{"green", "yellow", "orange", "red", "purple", "blue"}

type board struct {
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	TeamID     *string   `json:"team_id"`
	OwnerID    string    `json:"owner_id"`
	Visibility string    `json:"visibility" enum:"private,team,public"`
	Background string    `json:"background" doc:"A colour or gradient key, or an image reference."`
	Archived   bool      `json:"archived"`
	CreatedAt  time.Time `json:"created_at"`
	Starred    bool      `json:"starred"`
}

type boardMember struct {
	UserID      string `json:"user_id"`
	Name        string `json:"name"`
	Email       string `json:"email,omitempty"`
	AvatarColor string `json:"avatar_color"`
	Role        string `json:"role" enum:"observer,member,admin"`
	// Source is "board" for an explicit board_members row and "team" for members that only
	// come from the team's visibility; the latter are managed on the team page.
	Source string `json:"source" enum:"board,team" doc:"team: member only through the team (managed on the team page)."`
}

type label struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

type list struct {
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	Position float64 `json:"position" doc:"Order among the lists; use the move endpoint to change it."`
	Archived bool    `json:"archived"`
	// IsDone marks a "Done list": its cards count as done (see "Card links" in docs/design.md).
	IsDone bool `json:"is_done"`
	// Watching is set by the board response, for the viewer.
	Watching bool `json:"watching" db:"-"`
}

// boardView is everything the board page needs in one response.
type boardView struct {
	Board   board         `json:"board"`
	MyRole  string        `json:"my_role" enum:"observer,member,admin"`
	Members []boardMember `json:"members"`
	// Watching tells whether the viewer watches the board.
	Watching bool          `json:"watching"`
	Labels   []label       `json:"labels"`
	Lists    []list        `json:"lists"`
	Cards    []cardSummary `json:"cards"`
}

// boardListing is the home page: boards grouped by where they live.
type boardListing struct {
	Personal []board      `json:"personal"`
	Teams    []teamBoards `json:"teams"`
	Shared   []board      `json:"shared"`
	Starred  []board      `json:"starred"`
}

type teamBoards struct {
	Team   team    `json:"team"`
	Boards []board `json:"boards"`
}

const boardColumns = `b.id, b.title, b.team_id, b.owner_id, b.visibility, b.background, b.archived, b.created_at,
	EXISTS (SELECT 1 FROM board_stars bs WHERE bs.board_id = b.id AND bs.user_id = $1::uuid)`

// memberOfBoardJoin and isMemberOfBoard select the boards a user belongs to: explicit board
// members and, for team-visible boards, team members. Public boards are readable by everybody
// but do not "belong" to anyone, so they are not part of it. Needs the board as b and the user
// id as $1.
const memberOfBoardJoin = `
	LEFT JOIN board_members bm ON bm.board_id = b.id AND bm.user_id = $1::uuid
	LEFT JOIN team_members tm ON tm.team_id = b.team_id AND tm.user_id = $1::uuid`

const isMemberOfBoard = `(bm.user_id IS NOT NULL OR (tm.user_id IS NOT NULL AND b.visibility = 'team'))`

func scanBoard(row pgx.Row) (board, error) {
	var b board
	err := row.Scan(&b.ID, &b.Title, &b.TeamID, &b.OwnerID, &b.Visibility, &b.Background, &b.Archived, &b.CreatedAt, &b.Starred)
	return b, err
}

func (s *Server) registerBoardRoutes() {
	s.routeAuthed("GET /api/boards", s.listBoards)
	s.routeAuthed("GET /api/boards/archived", s.listArchivedBoards)
	s.routeAuthed("POST /api/boards", s.createBoard)
	s.routeOpen("GET /api/boards/{id}", s.getBoard)
	s.routeAuthed("PATCH /api/boards/{id}", s.patchBoard)
	s.routeAuthed("DELETE /api/boards/{id}", s.deleteBoard)
	s.routeAuthed("PUT /api/boards/{id}/star", s.starBoard)
	s.routeAuthed("DELETE /api/boards/{id}/star", s.unstarBoard)

	s.routeAuthed("POST /api/boards/{id}/members", s.addBoardMember)
	s.routeAuthed("PATCH /api/boards/{id}/members/{userId}", s.patchBoardMember)
	s.routeAuthed("DELETE /api/boards/{id}/members/{userId}", s.deleteBoardMember)

	s.routeAuthed("POST /api/boards/{id}/labels", s.createLabel)
	s.routeAuthed("PATCH /api/labels/{id}", s.patchLabel)
	s.routeAuthed("DELETE /api/labels/{id}", s.deleteLabel)
}

// listBoards returns the boards the user can open from the home page: personal boards, boards
// of the user's teams (team-visible ones, plus those the user was added to explicitly) and
// boards others shared with the user. Closed (archived) boards are left out.
func (s *Server) listBoards(w http.ResponseWriter, r *http.Request, me *user) error {
	teams, err := s.listTeamsOf(r.Context(), me)
	if err != nil {
		return err
	}
	boardsByTeam := make(map[string][]board)
	listing := boardListing{Personal: []board{}, Teams: []teamBoards{}, Shared: []board{}, Starred: []board{}}

	rows, err := s.db.Query(r.Context(),
		`SELECT `+boardColumns+`
		 FROM boards b `+memberOfBoardJoin+`
		 WHERE NOT b.archived AND `+isMemberOfBoard+`
		 ORDER BY lower(b.title)`, me.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	isMyTeam := make(map[string]bool, len(teams))
	for _, t := range teams {
		isMyTeam[t.ID] = true
	}
	for rows.Next() {
		b, err := scanBoard(rows)
		if err != nil {
			return err
		}
		switch {
		case b.TeamID != nil && isMyTeam[*b.TeamID]:
			boardsByTeam[*b.TeamID] = append(boardsByTeam[*b.TeamID], b)
		case b.TeamID == nil && b.OwnerID == me.ID:
			listing.Personal = append(listing.Personal, b)
		default:
			listing.Shared = append(listing.Shared, b)
		}
		if b.Starred {
			listing.Starred = append(listing.Starred, b)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, t := range teams {
		boards := boardsByTeam[t.ID]
		if boards == nil {
			boards = []board{}
		}
		listing.Teams = append(listing.Teams, teamBoards{Team: t, Boards: boards})
	}
	writeJSON(w, http.StatusOK, listing)
	return nil
}

// archivedBoard is a closed board with what the caller may do to it (only admins can restore
// or delete it).
type archivedBoard struct {
	board
	MyRole string `json:"my_role"`
}

// listArchivedBoards returns the closed boards the user belongs to, for restoring or deleting.
func (s *Server) listArchivedBoards(w http.ResponseWriter, r *http.Request, me *user) error {
	rows, err := s.db.Query(r.Context(),
		`SELECT `+boardColumns+`, coalesce(bm.role, ''), coalesce(tm.role, '')
		 FROM boards b `+memberOfBoardJoin+`
		 WHERE b.archived AND `+isMemberOfBoard+`
		 ORDER BY lower(b.title)`, me.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	boards := []archivedBoard{}
	for rows.Next() {
		var b archivedBoard
		var boardRoleName, teamRoleName string
		err := rows.Scan(&b.ID, &b.Title, &b.TeamID, &b.OwnerID, &b.Visibility, &b.Background, &b.Archived, &b.CreatedAt, &b.Starred,
			&boardRoleName, &teamRoleName)
		if err != nil {
			return err
		}
		b.MyRole = effectiveBoardRole(b.Visibility, boardRoleName, teamRoleName).String()
		boards = append(boards, b)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, boards)
	return nil
}

type createBoardRequest struct {
	Title      string  `json:"title"`
	TeamID     *string `json:"team_id"`
	Visibility string  `json:"visibility" enum:"private,team,public"`
	Background string  `json:"background"`
}

func (s *Server) createBoard(w http.ResponseWriter, r *http.Request, me *user) error {
	var body createBoardRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	title := strings.TrimSpace(body.Title)
	if title == "" {
		return badRequest("title is required")
	}
	if body.Visibility == "" {
		body.Visibility = "private"
	}
	if body.Background == "" {
		body.Background = defaultBackground
	}
	if strings.HasPrefix(body.Background, photoPrefix) {
		return badRequest("a photo background is set by uploading the photo")
	}
	if err := checkBoardPlacement(body.Visibility, body.TeamID); err != nil {
		return err
	}
	if body.TeamID != nil {
		if _, err := s.requireTeamRole(r.Context(), me, *body.TeamID, teamRoleMember); err != nil {
			return err
		}
	}

	var boardID string
	err := s.inTx(r.Context(), func(tx pgx.Tx) error {
		if body.TeamID != nil {
			if err := lockTeam(r.Context(), tx, *body.TeamID); err != nil {
				return err
			}
		}
		err := tx.QueryRow(r.Context(),
			`INSERT INTO boards (title, team_id, owner_id, visibility, background) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
			title, body.TeamID, me.ID, body.Visibility, body.Background).Scan(&boardID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(), `INSERT INTO board_members (board_id, user_id, role) VALUES ($1, $2, 'admin')`, boardID, me.ID)
		if err != nil {
			return err
		}
		for _, color := range defaultLabelColors {
			if _, err := tx.Exec(r.Context(), `INSERT INTO labels (board_id, color) VALUES ($1, $2)`, boardID, color); err != nil {
				return err
			}
		}
		return autoWatch(r.Context(), tx, settingWatchCreatedBoards, me.ID, "board", boardID, boardID)
	})
	if err != nil {
		return err
	}
	created, err := s.loadBoard(r.Context(), me.ID, boardID)
	if err != nil {
		return err
	}
	if body.Visibility == "team" {
		s.notifyChannelsChanged(r, "")
	} else {
		s.notifyChannelsChanged(r, me.ID)
	}
	writeJSON(w, http.StatusCreated, created)
	return nil
}

func checkBoardPlacement(visibility string, teamID *string) error {
	switch visibility {
	case "private", "public":
	case "team":
		if teamID == nil {
			return badRequest("team visibility needs a team_id")
		}
	default:
		return badRequest("visibility must be private, team or public")
	}
	return nil
}

// loadBoard reads the board row; viewerID may be empty (logged out) and only affects "starred".
func (s *Server) loadBoard(ctx context.Context, viewerID, boardID string) (board, error) {
	var viewerParam *string
	if viewerID != "" {
		viewerParam = &viewerID
	}
	return scanBoard(s.db.QueryRow(ctx, `SELECT `+boardColumns+` FROM boards b WHERE b.id = $2`, viewerParam, boardID))
}

func (s *Server) getBoard(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	role, err := s.requireBoardRole(r.Context(), me, boardID, roleObserver)
	if err != nil {
		return err
	}
	viewerID := ""
	if me != nil {
		viewerID = me.ID
	}
	view := boardView{MyRole: role.String()}
	if view.Board, err = s.loadBoard(r.Context(), viewerID, boardID); err != nil {
		return err
	}
	if view.Members, err = s.boardMembers(r.Context(), view.Board); err != nil {
		return err
	}
	if me == nil {
		for i := range view.Members {
			view.Members[i].Email = ""
		}
	}
	if view.Labels, err = s.boardLabels(r.Context(), boardID); err != nil {
		return err
	}
	if view.Lists, err = s.boardLists(r.Context(), boardID, false); err != nil {
		return err
	}
	view.Cards, err = s.queryCards(r.Context(), `c.board_id = $1 AND NOT c.archived AND NOT l.archived`, boardID)
	if err != nil {
		return err
	}
	if me != nil {
		var watchedLists, watchedCards map[string]bool
		view.Watching, watchedLists, watchedCards, err = s.watchedByMe(r.Context(), me.ID, boardID)
		if err != nil {
			return err
		}
		for i := range view.Lists {
			view.Lists[i].Watching = watchedLists[view.Lists[i].ID]
		}
		for i := range view.Cards {
			view.Cards[i].Watching = watchedCards[view.Cards[i].ID]
		}
	}
	writeJSON(w, http.StatusOK, view)
	return nil
}

// boardMembers lists everybody with a role on the board: explicit members, plus the members
// of the team when the board is visible to the team.
func (s *Server) boardMembers(ctx context.Context, b board) ([]boardMember, error) {
	rows, err := s.db.Query(ctx,
		`SELECT u.id, u.name, u.email, u.avatar_color, bm.role
		 FROM board_members bm JOIN users u ON u.id = bm.user_id WHERE bm.board_id = $1`, b.ID)
	if err != nil {
		return nil, err
	}
	members, err := pgx.CollectRows(rows, scanBoardMember)
	if err != nil {
		return nil, err
	}
	for i := range members {
		members[i].Source = memberSourceBoard
	}
	if b.Visibility == "team" && b.TeamID != nil {
		rows, err := s.db.Query(ctx,
			`SELECT u.id, u.name, u.email, u.avatar_color, tm.role
			 FROM team_members tm JOIN users u ON u.id = tm.user_id WHERE tm.team_id = $1`, *b.TeamID)
		if err != nil {
			return nil, err
		}
		teamMembers, err := pgx.CollectRows(rows, scanBoardMember)
		if err != nil {
			return nil, err
		}
		members = mergeMembers(members, teamMembers)
	}
	sortMembersByName(members)
	return members, nil
}

const (
	memberSourceBoard = "board"
	memberSourceTeam  = "team"
)

func scanBoardMember(row pgx.CollectableRow) (boardMember, error) {
	var m boardMember
	err := row.Scan(&m.UserID, &m.Name, &m.Email, &m.AvatarColor, &m.Role)
	return m, err
}

func (s *Server) boardLabels(ctx context.Context, boardID string) ([]label, error) {
	rows, err := s.db.Query(ctx, `SELECT id, name, color FROM labels WHERE board_id = $1 ORDER BY color, id`, boardID)
	if err != nil {
		return nil, err
	}
	labels, err := pgx.CollectRows(rows, pgx.RowToStructByPos[label])
	if labels == nil {
		labels = []label{}
	}
	return labels, err
}

func (s *Server) boardLists(ctx context.Context, boardID string, archived bool) ([]list, error) {
	rows, err := s.db.Query(ctx,
		`SELECT id, title, position, archived, is_done FROM lists WHERE board_id = $1 AND archived = $2 ORDER BY position`,
		boardID, archived)
	if err != nil {
		return nil, err
	}
	lists, err := pgx.CollectRows(rows, pgx.RowToStructByPos[list])
	if lists == nil {
		lists = []list{}
	}
	return lists, err
}

type patchBoardRequest struct {
	Title      *string          `json:"title"`
	Visibility *string          `json:"visibility" enum:"private,team,public"`
	Background *string          `json:"background"`
	Archived   *bool            `json:"archived"`
	TeamID     optional[string] `json:"team_id"`
}

func (s *Server) patchBoard(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.requireBoardRole(r.Context(), me, boardID, roleAdmin); err != nil {
		return err
	}
	var body patchBoardRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if body.Title != nil && strings.TrimSpace(*body.Title) == "" {
		return badRequest("title must not be empty")
	}

	if body.TeamID.Set && body.TeamID.Value != nil {
		if _, err := s.requireTeamRole(r.Context(), me, *body.TeamID.Value, teamRoleMember); err != nil {
			return err
		}
	}

	if body.Background != nil && strings.HasPrefix(*body.Background, photoPrefix) {
		return badRequest("a photo background is set by uploading the photo")
	}
	var photoKeys []string
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		if body.TeamID.Set && body.TeamID.Value != nil {
			if err := lockTeam(r.Context(), tx, *body.TeamID.Value); err != nil {
				return err
			}
		}
		if err := lockBoard(r.Context(), tx, boardID); err != nil {
			return err
		}
		// Read the placement under the lock, so that a concurrent change is not written back.
		var visibility string
		var teamID *string
		err := tx.QueryRow(r.Context(), `SELECT visibility, team_id FROM boards WHERE id = $1`, boardID).Scan(&visibility, &teamID)
		if err != nil {
			return err
		}
		if body.Visibility != nil {
			visibility = *body.Visibility
		}
		if body.TeamID.Set {
			teamID = body.TeamID.Value
		}
		if err := checkBoardPlacement(visibility, teamID); err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(),
			`UPDATE boards SET title = coalesce($2, title), visibility = $3, background = coalesce($4, background),
			        archived = coalesce($5, archived), team_id = CASE WHEN $6 THEN $7::uuid ELSE team_id END
			 WHERE id = $1`,
			boardID, body.Title, visibility, body.Background, body.Archived, body.TeamID.Set, teamID)
		if err != nil {
			return err
		}
		// Making a board private or moving it to another team can leave team members outside.
		if err := dropWatchesWithoutMembership(r.Context(), tx, `b.id = $1`, boardID); err != nil {
			return err
		}
		if body.Background == nil {
			return nil
		}
		// A photo that is no longer the background is not reachable any more.
		photoKeys, err = deleteAttachmentRows(r.Context(), tx, `board_id = $1 AND card_id IS NULL`, boardID)
		return err
	})
	if err != nil {
		return err
	}
	s.removeFiles(r.Context(), photoKeys)
	updated, err := s.loadBoard(r.Context(), me.ID, boardID)
	if err != nil {
		return err
	}
	s.notify(r, event{BoardID: boardID, Type: "board.updated"})
	s.notifyChannelsChanged(r, "")
	writeJSON(w, http.StatusOK, updated)
	return nil
}

func (s *Server) deleteBoard(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.requireBoardRole(r.Context(), me, boardID, roleAdmin); err != nil {
		return err
	}
	if err := s.deleteBoardAfter(r, boardID, nil); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// deleteBoardAfter deletes the board with its attachments and tells its viewers. recheck, when
// given, runs first inside the transaction (the admin panel re-checks its admin there).
func (s *Server) deleteBoardAfter(r *http.Request, boardID string, recheck func(tx pgx.Tx) error) error {
	var keys []string
	err := s.inTx(r.Context(), func(tx pgx.Tx) error {
		if recheck != nil {
			if err := recheck(tx); err != nil {
				return err
			}
		}
		if err := lockBoard(r.Context(), tx, boardID); err != nil {
			return err
		}
		var err error
		if keys, err = deleteAttachmentRows(r.Context(), tx, `board_id = $1`, boardID); err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(), `DELETE FROM boards WHERE id = $1`, boardID)
		return err
	})
	if err != nil {
		return err
	}
	s.removeFiles(r.Context(), keys)
	s.notify(r, event{BoardID: boardID, Type: "board.deleted"})
	s.notifyChannelsChanged(r, "")
	return nil
}

func (s *Server) starBoard(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.requireBoardRole(r.Context(), me, boardID, roleObserver); err != nil {
		return err
	}
	_, err = s.db.Exec(r.Context(),
		`INSERT INTO board_stars (board_id, user_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, boardID, me.ID)
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) unstarBoard(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.db.Exec(r.Context(), `DELETE FROM board_stars WHERE board_id = $1 AND user_id = $2`, boardID, me.ID); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
