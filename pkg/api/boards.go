package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const defaultBackground = "color:#5c5878"

// defaultLabelColors are created, unnamed, on every new board (like Trello does).
var defaultLabelColors = []string{"green", "yellow", "orange", "red", "purple", "blue"}

type board struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Slug is the board's short name, the LT in LT-42; see "Card numbers and board slugs" in docs/design.md.
	Slug string `json:"slug" doc:"Two to ten upper-case letters and digits, unique on the instance; the board's cards are LT-42 after it."`
	// The owner is an account or a team: exactly one of the two is set.
	OwnerUserID *string `json:"owner_user_id"`
	OwnerTeamID *string `json:"owner_team_id"`
	CreatedBy   *string `json:"created_by" doc:"The account that made the board; null once that account is gone."`
	Visibility  string  `json:"visibility" enum:"members,instance,world" doc:"members: only the members; instance: every logged-in account can read; world: anyone with the link, without login."`
	Background  string  `json:"background" doc:"A colour or gradient key, or an image reference."`
	// ColorTheme is the board's own colour theme (see theme.go) for people who use board themes; empty is none.
	ColorTheme string `json:"color_theme"`
	Archived   bool   `json:"archived"`
	// IsTemplate marks the board as a template for new boards, see "Templates" in docs/design.md.
	IsTemplate bool `json:"is_template"`
	// ShowArchiveLane makes the board show its archived cards and lists as a last lane, for everybody.
	ShowArchiveLane bool `json:"show_archive_lane"`
	// ShowCovers is whether the board's cards show their cover image and colour, see "Hiding covers" under "Attachments" in docs/design.md.
	ShowCovers bool `json:"show_covers"`
	// LinkPreviewsEnabled is whether the board's cards get link previews, see "Link previews" in docs/design.md.
	LinkPreviewsEnabled bool `json:"link_previews_enabled"`
	// ActivityVisibility is who sees the board's recorded changes besides the owner, who always does.
	ActivityVisibility activityVisibility `json:"activity_visibility"`
	CreatedAt          time.Time          `json:"created_at"`
	Starred            bool               `json:"starred"`
}

type boardMember struct {
	UserID      string  `json:"user_id"`
	Name        string  `json:"name"`
	Email       string  `json:"email,omitempty"`
	AvatarColor string  `json:"avatar_color"`
	AvatarURL   *string `json:"avatar_url"`
	IsBot       bool    `json:"is_bot"`
	// Bot is set for a bot: whose it is, to show it with its owner's avatar.
	Bot      *botBadge `json:"bot"`
	BotOwner string    `json:"bot_owner,omitempty"`
	// BotOwnerKind is you, person, your_team or team, see botOwnerColumns.
	BotOwnerKind string `json:"bot_owner_kind,omitempty" enum:"you,person,your_team,team"`
	// Role is the effective role: owner, editor or viewer.
	Role string `json:"role" enum:"owner,editor,viewer"`
	// Source says where the person is managed: "owner" (the owning account), "board" (an
	// explicit row, which editors can change or remove) or "team" (only through the owning
	// team or a member team).
	Source string `json:"source" enum:"owner,board,team" doc:"team: member only through a team (managed on the team page)."`
	// ExplicitRole is the role of the explicit row, if any; Role may be stronger because of a team.
	ExplicitRole *string `json:"explicit_role" enum:"editor,viewer" doc:"The role of the explicit board row, if any; role may be stronger because of a team."`
}

// boardTeam is a team that owns a board or is a member of it.
type boardTeam struct {
	TeamID string `json:"team_id"`
	Name   string `json:"name"`
	Role   string `json:"role" enum:"editor,viewer"`
	// Source is "owner" for the owning team (all its members edit) or "board" for a member team.
	Source string `json:"source" enum:"owner,board"`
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
	// HasAutomation and AutomationPaused are set by the board response and the list update: the
	// list has an automation, and it does not run because its owner lost the right to edit.
	HasAutomation    bool `json:"has_automation" db:"-"`
	AutomationPaused bool `json:"automation_paused" db:"-"`
	// CleanupDays and CleanupPaused are set by the same responses: cards left in the list this many
	// days are archived (null: no clean-up), and the clean-up does not run.
	CleanupDays   *int `json:"cleanup_days" db:"-" doc:"Cards that have been in the list for more than this many days are archived; null: the list has no clean-up."`
	CleanupPaused bool `json:"cleanup_paused" db:"-"`
}

// boardView is everything the board page needs in one response.
type boardView struct {
	Board  board  `json:"board"`
	MyRole string `json:"my_role" enum:"owner,editor,viewer,reader" doc:"reader: reads an instance or world board without being a member."`
	// CanSeeActivity says whether the viewer may read the board's recorded changes (the activity panel).
	CanSeeActivity bool `json:"can_see_activity"`
	// CanSeeLog says whether the viewer may read the board's log: the activity setting shows them
	// the changes and they are a member (see "Board log").
	CanSeeLog bool          `json:"can_see_log"`
	Members   []boardMember `json:"members"`
	Teams     []boardTeam   `json:"teams"`
	// Watching tells whether the viewer watches the board.
	Watching bool `json:"watching"`
	// SlugAliases are the board's old slugs, which still lead to it; only its owner sees them.
	SlugAliases []string      `json:"slug_aliases"`
	Labels      []label       `json:"labels"`
	Lists       []list        `json:"lists"`
	Cards       []cardSummary `json:"cards"`
}

// boardListing is the home page: boards grouped by where they live.
type boardListing struct {
	Personal []board      `json:"personal"`
	Teams    []teamBoards `json:"teams"`
	Shared   []board      `json:"shared"`
	Starred  []board      `json:"starred"`
	// Recent are the boards the user opened last, newest first, see recentBoardsShown.
	Recent []board `json:"recent"`
	// Templates are the boards marked as templates; they are not repeated in the other groups.
	Templates []board `json:"templates"`
}

type teamBoards struct {
	Team   team    `json:"team"`
	Boards []board `json:"boards"`
}

const boardColumns = `b.id, b.title, ` + currentSlugSQL + `, b.owner_user_id, b.owner_team_id, b.created_by, b.visibility, b.background, b.color_theme,
	b.archived, b.is_template, b.show_archive_lane, b.show_covers, b.link_previews_enabled, b.activity_editors, b.activity_viewers, b.activity_readers, b.created_at,
	EXISTS (SELECT 1 FROM board_stars bs WHERE bs.board_id = b.id AND bs.user_id = $1::uuid)`

func scanBoard(row pgx.Row) (board, error) {
	var b board
	err := row.Scan(&b.ID, &b.Title, &b.Slug, &b.OwnerUserID, &b.OwnerTeamID, &b.CreatedBy, &b.Visibility, &b.Background, &b.ColorTheme,
		&b.Archived, &b.IsTemplate, &b.ShowArchiveLane, &b.ShowCovers, &b.LinkPreviewsEnabled,
		&b.ActivityVisibility.Editors, &b.ActivityVisibility.Viewers, &b.ActivityVisibility.Readers, &b.CreatedAt, &b.Starred)
	return b, err
}

func (s *Server) registerBoardRoutes() {
	s.routeAuthed("GET /api/boards", s.listBoards)
	s.routeAuthed("GET /api/boards/archived", s.listArchivedBoards)
	s.routeAuthed("POST /api/boards", s.createBoard)
	s.routePublicRead("GET /api/boards/{id}", s.gateAnonymousBoardRead(s.getBoard))
	s.routeAuthed("PATCH /api/boards/{id}", s.patchBoard)
	s.routeAuthed("DELETE /api/boards/{id}", s.deleteBoard)
	s.routeAuthed("PUT /api/boards/{id}/star", s.starBoard)
	s.routeAuthed("DELETE /api/boards/{id}/star", s.unstarBoard)
	s.routeAuthed("DELETE /api/boards/{id}/slugs/{slug}", s.dropBoardSlugAlias)

	s.routeAuthed("POST /api/boards/{id}/members", s.addBoardMember)
	s.routeAuthed("PATCH /api/boards/{id}/members/{userId}", s.patchBoardMember)
	s.routeAuthed("DELETE /api/boards/{id}/members/{userId}", s.deleteBoardMember)
	s.routeAuthed("POST /api/boards/{id}/teams", s.addBoardTeam)
	s.routeAuthed("PATCH /api/boards/{id}/teams/{teamId}", s.patchBoardTeam)
	s.routeAuthed("DELETE /api/boards/{id}/teams/{teamId}", s.deleteBoardTeam)

	s.routeAuthed("POST /api/boards/{id}/labels", s.createLabel)
	s.routeAuthed("PATCH /api/labels/{id}", s.patchLabel)
	s.routeAuthed("DELETE /api/labels/{id}", s.deleteLabel)
}

// listBoards returns the boards the user can open from the home page: boards the user owns,
// boards owned by the user's teams, and boards others shared with the user (explicitly or
// through a member team). Boards the user only reads (instance and world) and closed
// (archived) boards are left out.
func (s *Server) listBoards(w http.ResponseWriter, r *http.Request, me *user) error {
	teams, err := s.listTeamsOf(r.Context(), me)
	if err != nil {
		return err
	}
	boardsByTeam := make(map[string][]board)
	listing := boardListing{Personal: []board{}, Teams: []teamBoards{}, Shared: []board{}, Starred: []board{}, Recent: []board{}, Templates: []board{}}

	rows, err := s.db.Query(r.Context(),
		`SELECT `+boardColumns+`
		 FROM boards b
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
		case b.IsTemplate:
			listing.Templates = append(listing.Templates, b)
		case b.OwnerTeamID != nil && isMyTeam[*b.OwnerTeamID]:
			boardsByTeam[*b.OwnerTeamID] = append(boardsByTeam[*b.OwnerTeamID], b)
		case b.OwnerUserID != nil && *b.OwnerUserID == me.ID:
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
	if listing.Recent, err = s.recentBoards(r.Context(), me.ID); err != nil {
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

// archivedBoard is a closed board with what the caller may do to it (editors restore it, only
// the owner deletes it).
type archivedBoard struct {
	board
	MyRole string `json:"my_role"`
}

// listArchivedBoards returns the closed boards the user belongs to, for restoring or deleting.
func (s *Server) listArchivedBoards(w http.ResponseWriter, r *http.Request, me *user) error {
	rows, err := s.db.Query(r.Context(),
		`SELECT `+boardColumns+`, board_access_level(b.id, $1::uuid)
		 FROM boards b
		 WHERE b.archived AND `+isMemberOfBoard+`
		 ORDER BY lower(b.title)`, me.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	boards := []archivedBoard{}
	for rows.Next() {
		var b archivedBoard
		var role boardRole
		err := rows.Scan(&b.ID, &b.Title, &b.Slug, &b.OwnerUserID, &b.OwnerTeamID, &b.CreatedBy, &b.Visibility, &b.Background, &b.ColorTheme,
			&b.Archived, &b.IsTemplate, &b.ShowArchiveLane, &b.ShowCovers, &b.LinkPreviewsEnabled,
			&b.ActivityVisibility.Editors, &b.ActivityVisibility.Viewers, &b.ActivityVisibility.Readers, &b.CreatedAt, &b.Starred, &role)
		if err != nil {
			return err
		}
		b.MyRole = role.String()
		boards = append(boards, b)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, boards)
	return nil
}

type createBoardRequest struct {
	Title       string  `json:"title"`
	OwnerTeamID *string `json:"owner_team_id" doc:"The team that owns the board; omit to own it yourself."`
	Visibility  string  `json:"visibility" enum:"members,instance,world" doc:"Defaults to members."`
	Background  string  `json:"background" doc:"Defaults to the template's background, else to the default one."`
	// TemplateID makes the board a copy of a template board the caller can read.
	TemplateID string `json:"template_id" doc:"A board marked as a template: its labels, open lists and open cards are copied. Title and background default to the template's."`
	// KeepDueDates keeps the due and start dates of the copied cards; they are dropped otherwise.
	KeepDueDates bool `json:"keep_due_dates"`
}

func (s *Server) createBoard(w http.ResponseWriter, r *http.Request, me *user) (result error) {
	var body createBoardRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	title, ownerUserID, err := s.checkCreateBoard(r.Context(), me, &body)
	if err != nil {
		return err
	}

	// A template the caller cannot read is a 404; the board is share-locked, and the access checked again, in the transaction.
	var templateID string
	var plan txPlan
	if body.TemplateID != "" {
		var err error
		if templateID, err = parseID(body.TemplateID); err != nil {
			return err
		}
		if _, err := s.requireBoardRole(r.Context(), me, templateID, roleReader); err != nil {
			return err
		}
		var finish func(error)
		if r, finish, err = s.admitBoardCopy(r, me); err != nil {
			return err
		}
		defer func() { finish(result) }()
		plan.SharedBoards = []string{templateID}
	}
	// Creating a board shows whether the slug its title suggests is free, so every create costs one
	// attempt of the slug budget; over it the board still gets made, with a random slug.
	hasSlugBudget := s.slugRenames.allow(me.ID, 1)
	var created board
	plan.Teams = rowLocks{}
	if body.OwnerTeamID != nil {
		plan.Teams.raise(*body.OwnerTeamID, lockShare)
	}
	err = s.inTxPlanned(r.Context(), plan, func(tx pgx.Tx) error {
		if body.OwnerTeamID != nil {
			if _, err := requireTeamRoleIn(r.Context(), tx, me, *body.OwnerTeamID, teamRoleMember); err != nil {
				return err
			}
		}
		boardID, err := s.insertBoard(r.Context(), tx, me, body, title, ownerUserID, templateID, hasSlugBudget)
		if err != nil {
			return err
		}
		if err := autoWatch(r.Context(), tx, settingWatchCreatedBoards, me.ID, "board", boardID, boardID); err != nil {
			return err
		}
		if created, err = s.loadBoard(r.Context(), tx, me.ID, boardID); err != nil {
			return err
		}
		who := overviewAudience{UserIDs: []string{me.ID}}
		if body.OwnerTeamID != nil {
			who = overviewAudience{TeamID: *body.OwnerTeamID}
		}
		if err := emitOverviewHints(r.Context(), tx, eventOverviewChanged, who); err != nil {
			return err
		}
		if body.OwnerTeamID != nil {
			return notifyChannelsChanged(r, tx, "")
		}
		return notifyChannelsChanged(r, tx, me.ID)
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, created)
	return nil
}

// checkCreateBoard validates the request without touching the database but for the team role,
// fills in the defaults and the normalised team id, and returns the title (empty when a
// template supplies it) and who owns the board: the creator unless a team does.
func (s *Server) checkCreateBoard(ctx context.Context, me *user, body *createBoardRequest) (title string, ownerUserID *string, err error) {
	title = strings.TrimSpace(body.Title)
	if title == "" && body.TemplateID == "" {
		return "", nil, badRequest("title is required")
	}
	if err := checkTitle("title", title); err != nil {
		return "", nil, err
	}
	if body.Visibility == "" {
		body.Visibility = visibilityMembers
	}
	if strings.HasPrefix(body.Background, photoPrefix) {
		return "", nil, badRequest("a photo background is set by uploading the photo")
	}
	// An empty background takes the template's or the default one further down.
	if body.Background != "" {
		if err := checkBackground(body.Background); err != nil {
			return "", nil, err
		}
	}
	if err := checkVisibility(body.Visibility); err != nil {
		return "", nil, err
	}
	// Without a team the board is owned by its creator, which a bot can never be.
	if me.IsBot && body.OwnerTeamID == nil {
		return "", nil, errBotsCannot
	}
	ownerUserID = &me.ID
	if body.OwnerTeamID != nil {
		teamID, err := parseID(*body.OwnerTeamID)
		if err != nil {
			return "", nil, err
		}
		body.OwnerTeamID = &teamID
		ownerUserID = nil
		if _, err := s.requireTeamRole(ctx, me, *body.OwnerTeamID, teamRoleMember); err != nil {
			return "", nil, err
		}
	}
	return title, ownerUserID, nil
}

// insertBoard inserts the board row and fills it: a copy of the template when there is one,
// the default labels otherwise.
func (s *Server) insertBoard(ctx context.Context, tx pgx.Tx, me *user, body createBoardRequest, title string, ownerUserID *string, templateID string, isSlugSuggested bool) (boardID string, err error) {
	background := body.Background
	showCovers := true
	if templateID != "" {
		template, err := readTemplateBoard(ctx, tx, templateID)
		if err != nil {
			return "", err
		}
		if !template.isTemplate {
			return "", badRequest("template_id must be a board that is marked as a template")
		}
		if title == "" {
			title = template.title
		}
		showCovers = template.showCovers
		if background == "" {
			background, err = ownedPhotoOrDefault(ctx, tx, template.background, ownerUserID, body.OwnerTeamID)
			if err != nil {
				return "", err
			}
		}
	}
	if background == "" {
		background = defaultBackground
	}
	err = tx.QueryRow(ctx,
		`INSERT INTO boards (title, owner_user_id, owner_team_id, created_by, visibility, background, show_covers)
		 VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`,
		title, ownerUserID, body.OwnerTeamID, me.ID, body.Visibility, background, showCovers).Scan(&boardID)
	if err != nil {
		return "", err
	}
	slugTitle := title
	if !isSlugSuggested {
		slugTitle = randomSlugTitle()
	}
	if err := claimBoardSlug(ctx, tx, boardID, slugTitle); err != nil {
		return "", err
	}
	if templateID == "" {
		for _, color := range defaultLabelColors {
			if _, err := tx.Exec(ctx, `INSERT INTO labels (board_id, color) VALUES ($1, $2)`, boardID, color); err != nil {
				return "", err
			}
		}
		return boardID, nil
	}
	if err := s.copyTemplateBoard(ctx, tx, templateID, boardID, me.ID, body.KeepDueDates); err != nil {
		return "", err
	}
	// Neither the title nor the id of the template is recorded: whoever reads the new board's
	// activity may not read the template, and the id of a world board is a link to it.
	err = recordActivity(ctx, tx, activityEntry{
		BoardID: &boardID, ActorID: me.ID, Kind: activityBoardCreatedFromTemplate, Data: map[string]any{},
	})
	if err != nil {
		return "", err
	}
	return boardID, nil
}

// The visibility of a board says who besides its members may read it.
const (
	visibilityMembers  = "members"  // only members
	visibilityInstance = "instance" // every logged-in account, shown as "Public"
	visibilityWorld    = "world"    // anyone with the link, also without an account
)

func checkVisibility(visibility string) error {
	switch visibility {
	case visibilityMembers, visibilityInstance, visibilityWorld:
		return nil
	}
	return badRequest("visibility must be members, instance or world")
}

// loadBoard reads the board row; viewerID may be empty (logged out) and only affects "starred".
// A change calls it with its transaction, so that the answer is what the access check saw.
func (s *Server) loadBoard(ctx context.Context, db querier, viewerID, boardID string) (board, error) {
	var viewerParam *string
	if viewerID != "" {
		viewerParam = &viewerID
	}
	return scanBoard(db.QueryRow(ctx, `SELECT `+boardColumns+` FROM boards b WHERE b.id = $2`, viewerParam, boardID))
}

func (s *Server) getBoard(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	role, err := s.requireBoardRole(r.Context(), me, boardID, roleReader)
	if err != nil {
		return err
	}
	viewerID := ""
	if me != nil {
		viewerID = me.ID
	}
	view := boardView{MyRole: role.String()}
	if view.Board, err = s.loadBoard(r.Context(), s.db, viewerID, boardID); err != nil {
		return err
	}
	view.CanSeeActivity = view.Board.ActivityVisibility.shownTo(role)
	view.CanSeeLog = view.CanSeeActivity && role >= roleViewer
	s.recordBoardVisit(r.Context(), me, boardID)
	if view.Members, err = boardMembers(r.Context(), s.db, boardID, nil); err != nil {
		return err
	}
	if view.Teams, err = boardTeams(r.Context(), s.db, boardID); err != nil {
		return err
	}
	// Only members see e-mail addresses, not those who merely read a public board.
	if role < roleViewer {
		for i := range view.Members {
			view.Members[i].Email = ""
		}
	}
	view.SlugAliases = []string{}
	if role == roleOwner {
		if view.SlugAliases, err = boardSlugAliases(r.Context(), s.db, boardID); err != nil {
			return err
		}
	}
	if view.Labels, err = s.boardLabels(r.Context(), boardID); err != nil {
		return err
	}
	if view.Lists, err = s.boardLists(r.Context(), boardID, false); err != nil {
		return err
	}
	if err = attachListAutomations(r.Context(), s.db, view.Lists); err != nil {
		return err
	}
	if err = attachListCleanups(r.Context(), s.db, view.Lists); err != nil {
		return err
	}
	view.Cards, err = queryCards(r.Context(), s.db, `c.board_id = $1 AND NOT c.archived AND NOT l.archived`, boardID)
	if err != nil {
		return err
	}
	if me != nil {
		var watchedLists map[string]bool
		view.Watching, watchedLists, err = s.watchedByMe(r.Context(), me.ID, boardID)
		if err != nil {
			return err
		}
		for i := range view.Lists {
			view.Lists[i].Watching = watchedLists[view.Lists[i].ID]
		}
	}
	writeJSON(w, http.StatusOK, view)
	return nil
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

// patchBoardRequest: editors rename the board, change its background and close or restore it;
// the visibility and the template mark are the owner's to change.
type patchBoardRequest struct {
	Title      *string `json:"title"`
	Visibility *string `json:"visibility" enum:"members,instance,world"`
	Background *string `json:"background"`
	ColorTheme *string `json:"color_theme" doc:"A colour theme string (a preset id or 2 or 3 #rrggbb colours) for everybody who uses board themes; empty is none."`
	Archived   *bool   `json:"archived"`
	// IsTemplate marks or unmarks the board as a template; the owner's to change.
	IsTemplate *bool `json:"is_template"`
	// ShowArchiveLane shows or hides the board's archive lane.
	ShowArchiveLane *bool `json:"show_archive_lane"`
	// ShowCovers shows or hides the covers of the board's cards; the covers are kept.
	ShowCovers *bool `json:"show_covers"`
	// LinkPreviewsEnabled turns the link previews of the board's cards on or off; off hides them at once and deletes the cached ones in the background.
	LinkPreviewsEnabled *bool `json:"link_previews_enabled"`
	// ActivityVisibility switches who sees the recorded changes; the owner's to change, like the visibility.
	ActivityVisibility *activityVisibilityPatch `json:"activity_visibility"`
	// Slug renames the board's slug; the old one stays an alias. The owner's to change.
	Slug *string `json:"slug" doc:"Two to ten letters and digits, starting with a letter, in any case; 409 when taken, 400 when the board has 10 old slugs."`
}

// patchBoard renames the board, changes its background and closes or restores it, which every
// editor may do. The visibility is the owner's to change.
func (s *Server) patchBoard(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var body patchBoardRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	minRole := roleEditor
	if body.Visibility != nil || body.ActivityVisibility != nil || body.IsTemplate != nil || body.Slug != nil {
		minRole = roleOwner
	}
	if _, err := s.requireBoardRole(r.Context(), me, boardID, minRole); err != nil {
		return err
	}
	if body.Title != nil && strings.TrimSpace(*body.Title) == "" {
		return badRequest("title must not be empty")
	}
	if err := checkOptionalTitle("title", body.Title); err != nil {
		return err
	}
	if body.Visibility != nil {
		if err := checkVisibility(*body.Visibility); err != nil {
			return err
		}
	}
	var newSlug string
	if body.Slug != nil {
		var err error
		if newSlug, err = normalizeSlug(*body.Slug); err != nil {
			return err
		}
		if !s.slugRenames.allow(me.ID, 1) {
			return errTooManySlugRenames
		}
	}
	if body.ColorTheme != nil {
		colorTheme, err := normalizeColorTheme(*body.ColorTheme)
		if err != nil {
			return err
		}
		body.ColorTheme = &colorTheme
	}
	var activity activityVisibilityPatch
	if body.ActivityVisibility != nil {
		activity = *body.ActivityVisibility
	}
	isPublishing := body.Visibility != nil && *body.Visibility == visibilityWorld
	// A photo background must be one of the photos of the board's owner, which is checked under the lock.
	var photoID string
	background := body.Background // a photo's is rewritten under the lock
	if body.Background != nil && strings.HasPrefix(*body.Background, photoPrefix) {
		if photoID, err = parseID(strings.TrimPrefix(*body.Background, photoPrefix)); err != nil {
			return badRequest("the photo is not one of the board's photos")
		}
	} else if body.Background != nil {
		if err := checkBackground(*body.Background); err != nil {
			return err
		}
	}

	var updated board
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		if isPublishing {
			if err := requireSudoTx(r, tx, me); err != nil {
				return err
			}
		}
		if photoID != "" {
			// The share lock keeps the photo from being deleted before the board uses it.
			// The background is stored with the id as the database spells it, whatever case the
			// client used, so that comparing backgrounds finds the photo.
			var canonicalID string
			err := tx.QueryRow(r.Context(),
				`SELECT p.id::text FROM background_photos p JOIN boards b ON b.id = $2
				   AND (p.owner_user_id = b.owner_user_id OR p.owner_team_id = b.owner_team_id)
				 WHERE p.id = $1 FOR SHARE OF p`, photoID, boardID).Scan(&canonicalID)
			if errors.Is(err, pgx.ErrNoRows) {
				return badRequest("the photo is not one of the board owner's photos")
			}
			if err != nil {
				return err
			}
			photoBackground := photoPrefix + canonicalID
			background = &photoBackground
		}
		before, err := readBoardSettings(r.Context(), tx, boardID)
		if err != nil {
			return err
		}
		var colorThemeBefore string
		if err := tx.QueryRow(r.Context(), `SELECT color_theme FROM boards WHERE id = $1`, boardID).Scan(&colorThemeBefore); err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(),
			`UPDATE boards SET title = coalesce($2, title), visibility = coalesce($3, visibility),
			        background = coalesce($4, background), archived = coalesce($5, archived),
			        show_archive_lane = coalesce($6, show_archive_lane),
			        activity_editors = coalesce($7, activity_editors), activity_viewers = coalesce($8, activity_viewers),
			        activity_readers = coalesce($9, activity_readers), is_template = coalesce($10, is_template),
			        color_theme = coalesce($11, color_theme), link_previews_enabled = coalesce($12, link_previews_enabled),
			        show_covers = coalesce($13, show_covers)
			 WHERE id = $1`,
			boardID, body.Title, body.Visibility, background, body.Archived, body.ShowArchiveLane,
			activity.Editors, activity.Viewers, activity.Readers, body.IsTemplate, body.ColorTheme, body.LinkPreviewsEnabled, body.ShowCovers)
		if err != nil {
			return err
		}
		if body.ColorTheme != nil && *body.ColorTheme != colorThemeBefore {
			err = recordActivity(r.Context(), tx, activityEntry{
				BoardID: &boardID, ActorID: me.ID, Kind: activityBoardThemeChanged,
				Data: map[string]any{"from": colorThemeBefore, "to": *body.ColorTheme},
			})
			if err != nil {
				return err
			}
		}
		if body.Slug != nil {
			if err := renameBoardSlug(r.Context(), tx, boardID, me.ID, newSlug); err != nil {
				return err
			}
		}
		if err := recordBoardSettingChanges(r.Context(), tx, boardID, before, false); err != nil {
			return err
		}
		if err := recordBoardLogChanges(r.Context(), tx, boardID, me.ID, before); err != nil {
			return err
		}
		if updated, err = s.loadBoard(r.Context(), tx, me.ID, boardID); err != nil {
			return err
		}
		if body.Visibility != nil && *body.Visibility != before.Visibility {
			// Widened, the board joins the recent boards of those who visited it.
			if err := emitOverviewHints(r.Context(), tx, eventOverviewChanged, overviewAudience{VisitedBoardID: boardID}); err != nil {
				return err
			}
		}
		if err := notify(r, tx, event{BoardID: boardID, Type: eventBoardUpdated}); err != nil {
			return err
		}
		return notifyChannelsChanged(r, tx, "")
	})
	if err != nil {
		return err
	}
	switch {
	case body.LinkPreviewsEnabled == nil:
	case *body.LinkPreviewsEnabled:
		s.queueBoardPreviews(r.Context(), boardID)
	default:
		// The cached previews are hidden at once; the sweep deletes them in batches.
		s.previews.requestSweep()
	}
	writeJSON(w, http.StatusOK, updated)
	return nil
}

// deleteBoard is for the owner only.
func (s *Server) deleteBoard(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.requireBoardRole(r.Context(), me, boardID, roleOwner); err != nil {
		return err
	}
	// deleteBoardAfter locks the board, which checks the owner's access again.
	if err := s.deleteBoardAfter(r, boardID, nil); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// deleteBoardAfter deletes the board with its attachments and tells its viewers. recheck, when
// given, runs first inside the transaction (the admin panel re-checks its admin there, which is
// also how the audit log tells the admin's delete from the owner's).
func (s *Server) deleteBoardAfter(r *http.Request, boardID string, recheck func(tx pgx.Tx) error) error {
	var keys []string
	err := s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		if recheck != nil {
			if err := recheck(tx); err != nil {
				return err
			}
		}
		if err := requireOrdinaryBoard(r.Context(), tx, boardID); err != nil {
			return err
		}
		var title string
		if err := tx.QueryRow(r.Context(), `SELECT title FROM boards WHERE id = $1`, boardID).Scan(&title); err != nil {
			return err
		}
		// Its members and the recent visitors who can still read it, listed, since the servers resolve a hint after the commit,
		// when the board is gone.
		members, err := queryIDs(r.Context(), tx,
			`SELECT m.user_id::text FROM boards b, LATERAL (`+boardMemberIDsSQL+`) m WHERE b.id = $1 AND m.user_id IS NOT NULL
			 UNION SELECT user_id::text FROM board_visits WHERE board_id = $1 AND `+boardRoleAtLeastSQL("board_id", "user_id", roleReader), boardID)
		if err != nil {
			return err
		}
		if err := emitOverviewHints(r.Context(), tx, eventOverviewChanged, overviewAudience{UserIDs: members}); err != nil {
			return err
		}
		if keys, err = deleteAttachmentRows(r.Context(), tx, `board_id = $1`, boardID); err != nil {
			return err
		}
		chatKeys, err := deleteChatFileRows(r.Context(), tx, `channel_id IN (SELECT id FROM chat_channels WHERE board_id = $1)`, boardID)
		if err != nil {
			return err
		}
		keys = append(keys, chatKeys...)
		if _, err = tx.Exec(r.Context(), `DELETE FROM boards WHERE id = $1`, boardID); err != nil {
			return err
		}
		// The title is kept, since the board is gone.
		err = recordAudit(r.Context(), tx, auditEntry{
			Kind: auditBoardDeleted, TargetType: auditTargetBoard, TargetID: boardID,
			Details: map[string]any{"title": title, "as_admin": recheck != nil},
		})
		if err != nil {
			return err
		}
		if err := notify(r, tx, event{BoardID: boardID, Type: eventBoardDeleted}); err != nil {
			return err
		}
		return notifyChannelsChanged(r, tx, "")
	})
	if err != nil {
		return err
	}
	s.removeFiles(r.Context(), keys)
	return nil
}

func (s *Server) starBoard(w http.ResponseWriter, r *http.Request, me *user) error {
	boardID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.requireBoardRole(r.Context(), me, boardID, roleViewer); err != nil {
		return err
	}
	err = s.inBoardTx(r.Context(), boardID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(),
			`INSERT INTO board_stars (board_id, user_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, boardID, me.ID)
		return err
	})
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
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `DELETE FROM board_stars WHERE board_id = $1 AND user_id = $2`, boardID, me.ID)
		return err
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
