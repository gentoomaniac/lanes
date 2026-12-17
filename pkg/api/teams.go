package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	teamRoleOwner  = "owner"
	teamRoleAdmin  = "admin"
	teamRoleMember = "member"
)

type team struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	CreatedAt   time.Time    `json:"created_at"`
	MyRole      string       `json:"my_role" enum:"owner,admin,member"`
	Members     []teamMember `json:"members,omitempty"`
}

type teamMember struct {
	UserID      string  `json:"user_id"`
	Name        string  `json:"name"`
	Email       string  `json:"email"`
	AvatarColor string  `json:"avatar_color"`
	AvatarURL   *string `json:"avatar_url"`
	// Bot is set for a bot: whose it is, to show it with its owner's avatar.
	Bot      *botBadge `json:"bot"`
	IsBot    bool      `json:"is_bot"`
	BotOwner string    `json:"bot_owner,omitempty"`
	// BotOwnerKind is you, person, your_team or team, see botOwnerColumns.
	BotOwnerKind string `json:"bot_owner_kind,omitempty" enum:"you,person,your_team,team"`
	Role         string `json:"role" enum:"owner,admin,member"`
	// ViaSSO says that the groups of the person's sign-in gave the membership.
	ViaSSO bool `json:"via_sso"`
}

func (s *Server) registerTeamRoutes() {
	s.routeAuthed("GET /api/teams", s.listTeams)
	s.routeAuthed("POST /api/teams", peopleOnly(s.createTeam))
	s.routeAuthed("GET /api/teams/{id}", s.getTeam)
	s.routeAuthed("PATCH /api/teams/{id}", s.patchTeam)
	s.routeAuthed("DELETE /api/teams/{id}", s.deleteTeam)
	s.routeAuthed("POST /api/teams/{id}/members", s.addTeamMember)
	s.routeAuthed("PATCH /api/teams/{id}/members/{userId}", s.patchTeamMember)
	s.routeAuthed("DELETE /api/teams/{id}/members/{userId}", s.deleteTeamMember)
}

func teamRank(role string) int {
	switch role {
	case teamRoleOwner:
		return 3
	case teamRoleAdmin:
		return 2
	case teamRoleMember:
		return 1
	}
	return 0
}

// requireTeamRole returns the user's role in the team. Non-members get a 404 so that team
// ids do not leak; members below minRole get a 403.
func (s *Server) requireTeamRole(ctx context.Context, me *user, teamID, minRole string) (string, error) {
	return requireTeamRoleIn(ctx, s.db, me, teamID, minRole)
}

// requireTeamRoleIn is requireTeamRole on the pool or inside a transaction. Inside a transaction
// that holds the team lock (txPlan.Teams), it is the check a concurrent removal cannot get around.
func requireTeamRoleIn(ctx context.Context, q querier, me *user, teamID, minRole string) (string, error) {
	var role string
	err := q.QueryRow(ctx, `SELECT role FROM team_members WHERE team_id = $1 AND user_id = $2`,
		teamID, me.ID).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errNotFound
	}
	if err != nil {
		return "", err
	}
	if teamRank(role) < teamRank(minRole) {
		return "", errForbidden
	}
	return role, nil
}

// teamChangePlan is the lock plan of a change of the team or its members: the team row
// FOR UPDATE, so that the team's changes take turns. The actor's role is checked under it with
// requireTeamRoleIn, because the check made before the body was read may be outdated: the
// actor may have been demoted or removed while the request waited.
func teamChangePlan(teamID string) txPlan {
	return txPlan{Teams: rowLocks{teamID: lockUpdate}}
}

// The sets of rows that a change of a team locks besides the team. They are read first, without
// a lock, to plan the locks, and checked with requireSameIDs under them.
const (
	teamBoardsQuery      = `SELECT b.id FROM boards b WHERE ` + boardsOfTeamSQL // owned or shared
	teamOwnedBoardsQuery = `SELECT id FROM boards WHERE owner_team_id = $1`
	teamBotsQuery        = `SELECT id FROM users WHERE bot_owner_team_id = $1`
)

func (s *Server) listTeams(w http.ResponseWriter, r *http.Request, me *user) error {
	teams, err := s.listTeamsOf(r.Context(), me)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, teams)
	return nil
}

func (s *Server) listTeamsOf(ctx context.Context, me *user) ([]team, error) {
	rows, err := s.db.Query(ctx,
		`SELECT t.id, t.name, t.description, t.created_at, tm.role
		 FROM teams t JOIN team_members tm ON tm.team_id = t.id
		 WHERE tm.user_id = $1 ORDER BY lower(t.name)`, me.ID)
	if err != nil {
		return nil, err
	}
	teams, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (team, error) {
		var t team
		err := row.Scan(&t.ID, &t.Name, &t.Description, &t.CreatedAt, &t.MyRole)
		return t, err
	})
	if teams == nil {
		teams = []team{}
	}
	return teams, err
}

type createTeamRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (s *Server) createTeam(w http.ResponseWriter, r *http.Request, me *user) error {
	var body createTeamRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		return badRequest("name is required")
	}
	if err := checkTitle("name", name); err != nil {
		return err
	}
	if err := checkText("description", body.Description); err != nil {
		return err
	}

	var created team
	err := s.inTx(r.Context(), func(tx pgx.Tx) error {
		err := tx.QueryRow(r.Context(),
			`INSERT INTO teams (name, description) VALUES ($1, $2) RETURNING id, name, description, created_at`,
			name, body.Description).Scan(&created.ID, &created.Name, &created.Description, &created.CreatedAt)
		if err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(),
			`INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'owner')`, created.ID, me.ID)
		if err != nil {
			return err
		}
		err = recordAudit(r.Context(), tx, auditEntry{
			Kind: auditTeamCreated, TargetType: auditTargetTeam, TargetID: created.ID,
			Details: map[string]any{"name": created.Name},
		})
		if err != nil {
			return err
		}
		if err := emitOverviewHints(r.Context(), tx, eventTeamChanged, overviewAudience{TeamID: created.ID}); err != nil {
			return err
		}
		return notifyChannelsChanged(r, tx, me.ID)
	})
	if err != nil {
		return err
	}
	created.MyRole = teamRoleOwner
	writeJSON(w, http.StatusCreated, created)
	return nil
}

func (s *Server) getTeam(w http.ResponseWriter, r *http.Request, me *user) error {
	teamID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	role, err := s.requireTeamRole(r.Context(), me, teamID, teamRoleMember)
	if err != nil {
		return err
	}
	saved, err := loadTeam(r.Context(), s.db, teamID, role)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, saved)
	return nil
}

// loadTeam reads the team with its members as the viewer in ctx may see them. A mutation calls it
// in its transaction, which checked that the user may still change the team, so that the answer
// is what was committed and nothing is read after the access was lost.
func loadTeam(ctx context.Context, db querier, teamID, myRole string) (team, error) {
	t := team{MyRole: myRole}
	err := db.QueryRow(ctx, `SELECT id, name, description, created_at FROM teams WHERE id = $1`,
		teamID).Scan(&t.ID, &t.Name, &t.Description, &t.CreatedAt)
	if err != nil {
		return team{}, err
	}
	rows, err := db.Query(ctx,
		`SELECT u.id, u.name, u.email, u.avatar_color, `+avatarURLColumn("u.")+`, u.is_bot, `+botOwnerColumns("u.", "$2::uuid", true)+`, tm.role, tm.oidc_granted
		 FROM team_members tm JOIN users u ON u.id = tm.user_id
		 WHERE tm.team_id = $1 ORDER BY lower(u.name)`, teamID, viewerOf(ctx))
	if err != nil {
		return team{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var m teamMember
		if err := rows.Scan(&m.UserID, &m.Name, &m.Email, &m.AvatarColor, &m.AvatarURL, &m.IsBot, &m.BotOwnerKind, &m.BotOwner, &m.Role, &m.ViaSSO); err != nil {
			return team{}, err
		}
		t.Members = append(t.Members, m)
	}
	if err := rows.Err(); err != nil {
		return team{}, err
	}
	err = attachBotBadges(ctx, db, viewerOf(ctx), t.Members, func(m *teamMember) (string, **botBadge) {
		return m.UserID, &m.Bot
	})
	if err != nil {
		return team{}, err
	}
	return t, nil
}

type patchTeamRequest struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
}

func (s *Server) patchTeam(w http.ResponseWriter, r *http.Request, me *user) error {
	teamID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var body patchTeamRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if body.Name != nil && strings.TrimSpace(*body.Name) == "" {
		return badRequest("name must not be empty")
	}
	if err := checkOptionalTitle("name", body.Name); err != nil {
		return err
	}
	if err := checkOptionalText("description", body.Description); err != nil {
		return err
	}
	var saved team
	err = s.inTxPlanned(r.Context(), teamChangePlan(teamID), func(tx pgx.Tx) error {
		var role string
		var err error
		if role, err = requireTeamRoleIn(r.Context(), tx, me, teamID, teamRoleAdmin); err != nil {
			return err
		}
		var wasName, wasDescription string
		err = tx.QueryRow(r.Context(), `SELECT name, description FROM teams WHERE id = $1`, teamID).Scan(&wasName, &wasDescription)
		if err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(),
			`UPDATE teams SET name = coalesce($2, name), description = coalesce($3, description) WHERE id = $1`,
			teamID, body.Name, body.Description)
		if err != nil {
			return err
		}
		changes := map[string]any{}
		if body.Name != nil && *body.Name != wasName {
			changes["name"] = auditChange(wasName, *body.Name)
		}
		if body.Description != nil && *body.Description != wasDescription {
			changes["description"] = auditChange(wasDescription, *body.Description)
		}
		if len(changes) > 0 {
			err = recordAudit(r.Context(), tx, auditEntry{Kind: auditTeamUpdated, TargetType: auditTargetTeam, TargetID: teamID, Details: changes})
			if err != nil {
				return err
			}
		}
		if err := emitOverviewHints(r.Context(), tx, eventTeamChanged, overviewAudience{TeamID: teamID}); err != nil {
			return err
		}
		if err := notifyChannelsChanged(r, tx, ""); err != nil { // channel names follow the team name
			return err
		}
		saved, err = loadTeam(r.Context(), tx, teamID, role)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, saved)
	return nil
}

// boardsOfTeamSQL selects the boards b on which the team $1 matters: the boards it owns and the
// boards it is a member of.
const boardsOfTeamSQL = `(b.owner_team_id = $1 OR EXISTS (SELECT 1 FROM board_member_teams bt WHERE bt.board_id = b.id AND bt.team_id = $1))`

// teamMemberBoardIDs lists the boards the team is a member of (not those it owns).
func teamMemberBoardIDs(ctx context.Context, tx pgx.Tx, teamID string) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT board_id FROM board_member_teams WHERE team_id = $1`, teamID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// notifyTeamMembersChanged tells the viewers of the team's boards that their members changed, the
// team's members (and userID, who may have just left it) that the team did, and the chat streams
// of userID that their channels may have.
func notifyTeamMembersChanged(r *http.Request, tx pgx.Tx, teamID, userID string) error {
	if err := notifyTeamBoards(r, tx, teamID, eventMembersChanged); err != nil {
		return err
	}
	if err := emitOverviewHints(r.Context(), tx, eventTeamChanged, overviewAudience{TeamID: teamID, UserIDs: []string{userID}}); err != nil {
		return err
	}
	return notifyChannelsChanged(r, tx, userID)
}

// deleteTeam also deletes the team's boards and tells their viewers once both are gone.
func (s *Server) deleteTeam(w http.ResponseWriter, r *http.Request, me *user) error {
	teamID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.requireTeamRole(r.Context(), me, teamID, teamRoleOwner); err != nil {
		return err
	}
	var deleted teamDeletion
	// The team's bots are locked in user order and before the team, like manageBot locks its bot
	// before the team. Nothing adds a bot or a board once the team is locked, so the sets read
	// here are the ones to lock, if they are still the same under the locks. The team's boards,
	// owned and shared, are locked (in id order, like everything that locks several boards) so
	// that no upload lands after the keys are collected and no change of a member team waits for
	// a lock the deletion takes in the opposite order.
	var botIDs, lockedBoardIDs []string
	plan := func() (txPlan, error) {
		var err error
		if botIDs, err = queryIDs(r.Context(), s.db, teamBotsQuery, teamID); err != nil {
			return txPlan{}, err
		}
		if lockedBoardIDs, err = queryIDs(r.Context(), s.db, teamBoardsQuery, teamID); err != nil {
			return txPlan{}, err
		}
		plan := teamChangePlan(teamID)
		plan.Users = rowLocks{}
		for _, botID := range botIDs {
			plan.Users.raise(botID, lockUpdate)
		}
		return plan.readBoards(lockedBoardIDs...), nil
	}
	err = s.inTxReplanned(r.Context(), plan, func(tx pgx.Tx) error {
		if _, err := requireTeamRoleIn(r.Context(), tx, me, teamID, teamRoleOwner); err != nil {
			return err
		}
		if err := requireSameIDs(r.Context(), tx, botIDs, teamBotsQuery, teamID); err != nil {
			return err
		}
		if err := requireSameIDs(r.Context(), tx, lockedBoardIDs, teamBoardsQuery, teamID); err != nil {
			return err
		}
		// Named one by one: the servers resolve a team after the commit, when it is gone. The team's
		// members lose the team; the others (members of its boards through other teams or by
		// themselves, and visitors who can still read them) only their boards, which frames them
		// if their set changes.
		members, err := queryIDs(r.Context(), tx, `SELECT user_id::text FROM team_members WHERE team_id = $1`, teamID)
		if err != nil {
			return err
		}
		outsiders, err := queryIDs(r.Context(), tx,
			`SELECT m.user_id::text FROM boards b, LATERAL (`+boardMemberIDsSQL+`) m WHERE b.owner_team_id = $1 AND m.user_id IS NOT NULL
			 UNION SELECT v.user_id::text FROM board_visits v JOIN boards b ON b.id = v.board_id
			       WHERE b.owner_team_id = $1 AND `+boardRoleAtLeastSQL("v.board_id", "v.user_id", roleReader), teamID)
		if err != nil {
			return err
		}
		if err := emitOverviewHints(r.Context(), tx, eventTeamChanged, overviewAudience{UserIDs: members}); err != nil {
			return err
		}
		if err := emitOverviewHints(r.Context(), tx, eventOverviewChanged, overviewAudience{UserIDs: outsiders}); err != nil {
			return err
		}
		if deleted, err = deleteTeamRows(r.Context(), tx, teamID); err != nil {
			return err
		}
		for _, boardID := range deleted.boardIDs {
			if err := notify(r, tx, event{BoardID: boardID, Type: eventBoardDeleted}); err != nil {
				return err
			}
		}
		for _, boardID := range deleted.memberBoardIDs {
			if err := notify(r, tx, event{BoardID: boardID, Type: eventMembersChanged}); err != nil {
				return err
			}
		}
		if err := notifyRetired(r, tx, deleted.retired); err != nil {
			return err
		}
		return notifyChannelsChanged(r, tx, "")
	})
	if err != nil {
		return err
	}
	s.removeFiles(r.Context(), deleted.fileKeys)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// teamDeletion is what deleteTeamRows removed or changed, for what deleteTeam does after it.
type teamDeletion struct {
	// fileKeys are the stored files of the rows that are gone, to remove after the commit.
	fileKeys []string
	// boardIDs are the team's own boards, deleted with it.
	boardIDs []string
	// memberBoardIDs are the boards the team was only a member of.
	memberBoardIDs []string
	retired        retiredBots
}

// deleteTeamRows deletes the team with its boards and the files of both, writes the audit entry
// and retires the team's bots. The caller holds the locks of its plan.
func deleteTeamRows(ctx context.Context, tx pgx.Tx, teamID string) (teamDeletion, error) {
	var deleted teamDeletion
	var err error
	deleted.fileKeys, err = deleteAttachmentRows(ctx, tx, `board_id IN (SELECT id FROM boards WHERE owner_team_id = $1)`, teamID)
	if err != nil {
		return teamDeletion{}, err
	}
	// The team's channel and those of its boards go with them.
	chatKeys, err := deleteChatFileRows(ctx, tx,
		`channel_id IN (SELECT id FROM chat_channels WHERE team_id = $1 OR board_id IN (SELECT id FROM boards WHERE owner_team_id = $1))`, teamID)
	if err != nil {
		return teamDeletion{}, err
	}
	deleted.fileKeys = append(deleted.fileKeys, chatKeys...)
	photoKeys, err := deletePhotoRows(ctx, tx, `owner_team_id = $1`, teamID)
	if err != nil {
		return teamDeletion{}, err
	}
	deleted.fileKeys = append(deleted.fileKeys, photoKeys...)
	rows, err := tx.Query(ctx, `DELETE FROM boards WHERE owner_team_id = $1 RETURNING id`, teamID)
	if err != nil {
		return teamDeletion{}, err
	}
	deleted.boardIDs, err = pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return teamDeletion{}, err
	}
	// The boards the team was only a member of lose its people.
	deleted.memberBoardIDs, err = teamMemberBoardIDs(ctx, tx, teamID)
	if err != nil {
		return teamDeletion{}, err
	}
	// Its bots stay as deleted rows: the comments and messages they wrote, and the replies of
	// people under them, must not go with the team.
	if deleted.retired, err = retireBots(ctx, tx, `bot_owner_team_id = $1`, teamID); err != nil {
		return teamDeletion{}, err
	}
	var teamName string
	if err = tx.QueryRow(ctx, `SELECT name FROM teams WHERE id = $1`, teamID).Scan(&teamName); err != nil {
		return teamDeletion{}, err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM teams WHERE id = $1`, teamID); err != nil {
		return teamDeletion{}, err
	}
	err = recordAudit(ctx, tx, auditEntry{
		Kind: auditTeamDeleted, TargetType: auditTargetTeam, TargetID: teamID,
		Details: map[string]any{"name": teamName, "boards_deleted": len(deleted.boardIDs)},
	})
	if err != nil {
		return teamDeletion{}, err
	}
	if err := dropWatchesWithoutMembership(ctx, tx, `b.id = ANY($1::uuid[])`, deleted.memberBoardIDs); err != nil {
		return teamDeletion{}, err
	}
	return deleted, nil
}

func (s *Server) addTeamMember(w http.ResponseWriter, r *http.Request, me *user) error {
	teamID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if _, err := s.requireTeamRole(r.Context(), me, teamID, teamRoleAdmin); err != nil {
		return err
	}
	var body memberRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if teamRank(body.Role) == 0 {
		return badRequest("role must be owner, admin or member")
	}
	userID, err := s.resolveUser(r.Context(), body)
	if err != nil {
		return err
	}
	var saved team
	plan := teamChangePlan(teamID)
	plan.Users = rowLocks{me.ID: lockKeyShare, userID: lockShare}
	err = s.inTxPlanned(r.Context(), plan, func(tx pgx.Tx) error {
		if body.Role != teamRoleMember {
			if err := requireSudoTx(r, tx, me); err != nil {
				return err
			}
			if err := refuseBotInCharge(r.Context(), tx, userID); err != nil {
				return err
			}
		}
		var err error
		actorRole, err := requireTeamRoleIn(r.Context(), tx, me, teamID, teamRoleAdmin)
		if err != nil {
			return err
		}
		if err := refuseRetiredBot(r.Context(), tx, userID); err != nil {
			return err
		}
		if body.Role == teamRoleOwner && actorRole != teamRoleOwner {
			return errForbidden
		}
		if err := insertTeamMember(r, tx, teamID, userID, body.Role, me.ID, false); err != nil {
			return err
		}
		err = recordAudit(r.Context(), tx, auditEntry{
			Kind: auditTeamMemberAdded, TargetType: auditTargetTeam, TargetID: teamID,
			Details: map[string]any{"user_id": userID, "role": body.Role},
		})
		if err != nil {
			return err
		}
		saved, err = loadTeam(r.Context(), tx, teamID, actorRole)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, saved)
	return nil
}

type patchTeamMemberRequest struct {
	Role string `json:"role" enum:"owner,admin,member"`
}

func (s *Server) patchTeamMember(w http.ResponseWriter, r *http.Request, me *user) error {
	teamID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	targetID, err := pathID(r, "userId")
	if err != nil {
		return err
	}
	var body patchTeamMemberRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if teamRank(body.Role) == 0 {
		return badRequest("role must be owner, admin or member")
	}
	// Outsiders are turned away before they can lock the team and its boards.
	if _, err := s.requireTeamRole(r.Context(), me, teamID, teamRoleMember); err != nil {
		return err
	}

	// The role decides who owns the team's boards: they are locked before it changes, like for
	// every change of a board's access.
	var ownedBoardIDs []string
	plan := func() (txPlan, error) {
		var err error
		if ownedBoardIDs, err = queryIDs(r.Context(), s.db, teamOwnedBoardsQuery, teamID); err != nil {
			return txPlan{}, err
		}
		plan := teamChangePlan(teamID)
		plan.Users = rowLocks{me.ID: lockKeyShare, targetID: lockKeyShare}
		return plan.readBoards(ownedBoardIDs...), nil
	}
	var saved team
	err = s.inTxReplanned(r.Context(), plan, func(tx pgx.Tx) error {
		// Admin and owner rights are handed out only with a recently confirmed password.
		if body.Role != teamRoleMember {
			if err := requireSudoTx(r, tx, me); err != nil {
				return err
			}
			if err := refuseBotInCharge(r.Context(), tx, targetID); err != nil {
				return err
			}
		}
		actorRole, targetRole, err := teamRolesOf(r.Context(), tx, teamID, me.ID, targetID)
		if err != nil {
			return err
		}
		if err := requireSameIDs(r.Context(), tx, ownedBoardIDs, teamOwnedBoardsQuery, teamID); err != nil {
			return err
		}
		if teamRank(actorRole) < teamRank(teamRoleAdmin) {
			return errForbidden
		}
		touchesOwner := targetRole == teamRoleOwner || body.Role == teamRoleOwner
		if touchesOwner && actorRole != teamRoleOwner {
			return errForbidden
		}
		if targetRole == teamRoleOwner && body.Role != teamRoleOwner {
			if err := requireAnotherOwner(r.Context(), tx, teamID, targetID); err != nil {
				return err
			}
		}
		if err := setTeamMemberRole(r, tx, teamID, targetID, body.Role, false); err != nil {
			return err
		}
		err = recordAudit(r.Context(), tx, auditEntry{
			Kind: auditTeamMemberRole, TargetType: auditTargetTeam, TargetID: teamID,
			Details: map[string]any{"user_id": targetID, "role": auditChange(targetRole, body.Role)},
		})
		if err != nil {
			return err
		}
		saved, err = loadTeam(r.Context(), tx, teamID, actorRole)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, saved)
	return nil
}

// deleteTeamMember removes a member; members may remove themselves (leave the team).
func (s *Server) deleteTeamMember(w http.ResponseWriter, r *http.Request, me *user) error {
	teamID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	targetID, err := pathID(r, "userId")
	if err != nil {
		return err
	}
	// Outsiders are turned away before they can lock the team and all its boards.
	if _, err := s.requireTeamRole(r.Context(), me, teamID, teamRoleMember); err != nil {
		return err
	}
	var removedIDs []string // the member and the bots that went with them
	// Watches on the team's boards are dropped below, which locks those boards.
	var teamBoards []string
	plan := func() (txPlan, error) {
		var err error
		if teamBoards, err = queryIDs(r.Context(), s.db, teamBoardsQuery, teamID); err != nil {
			return txPlan{}, err
		}
		plan := teamChangePlan(teamID)
		// The exclusion of a removed group-given member refers to their row.
		plan.Users = rowLocks{targetID: lockKeyShare}
		return plan.readBoards(teamBoards...), nil
	}
	err = s.inTxReplanned(r.Context(), plan, func(tx pgx.Tx) error {
		actorRole, targetRole, err := teamRolesOf(r.Context(), tx, teamID, me.ID, targetID)
		if err != nil {
			return err
		}
		if err := requireSameIDs(r.Context(), tx, teamBoards, teamBoardsQuery, teamID); err != nil {
			return err
		}
		if targetID != me.ID {
			if teamRank(actorRole) < teamRank(teamRoleAdmin) || (targetRole == teamRoleOwner && actorRole != teamRoleOwner) {
				return errForbidden
			}
		}
		if targetRole == teamRoleOwner {
			if err := requireAnotherOwner(r.Context(), tx, teamID, targetID); err != nil {
				return err
			}
		}
		if removedIDs, err = removeTeamMember(r, tx, teamID, targetID, false); err != nil {
			return err
		}
		return recordAudit(r.Context(), tx, auditEntry{
			Kind: auditTeamMemberRemoved, TargetType: auditTargetTeam, TargetID: teamID,
			Details: map[string]any{"user_id": targetID, "role": targetRole, "removed_with": len(removedIDs) - 1},
		})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// teamRolesOf reads the roles of the acting and the affected member, under the lock of
// teamChangePlan: the decision to allow the change depends on them.
// A missing actor is a 404 like in requireTeamRole, a missing target a pgx.ErrNoRows (404).
func teamRolesOf(ctx context.Context, tx pgx.Tx, teamID, actorID, targetID string) (actorRole, targetRole string, err error) {
	err = tx.QueryRow(ctx, `SELECT role FROM team_members WHERE team_id = $1 AND user_id = $2`,
		teamID, actorID).Scan(&actorRole)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", errNotFound
	}
	if err != nil {
		return "", "", err
	}
	err = tx.QueryRow(ctx, `SELECT role FROM team_members WHERE team_id = $1 AND user_id = $2`,
		teamID, targetID).Scan(&targetRole)
	return actorRole, targetRole, err
}

// hasAnotherOwner tells whether the team keeps an owner when leavingUserID is not one.
func hasAnotherOwner(ctx context.Context, q querier, teamID, leavingUserID string) (bool, error) {
	var otherOwners int
	err := q.QueryRow(ctx, `SELECT count(*) FROM team_members WHERE team_id = $1 AND role = 'owner' AND user_id <> $2`,
		teamID, leavingUserID).Scan(&otherOwners)
	return otherOwners > 0, err
}

func requireAnotherOwner(ctx context.Context, tx pgx.Tx, teamID, leavingUserID string) error {
	hasOther, err := hasAnotherOwner(ctx, tx, teamID, leavingUserID)
	if err != nil {
		return err
	}
	if !hasOther {
		return newError(http.StatusConflict, "the team needs at least one owner")
	}
	return nil
}

// The changes of a team's membership that the team handlers share with other writers (the group
// sync of a login). The caller holds the team lock of teamChangePlan, has checked who may do the
// change (and that a leaving owner is not the last one, requireAnotherOwner) and writes its own
// audit row. byGroups is true for a change of the group sync of a login, which is the only writer
// of the oidc_granted flag; a person's own change (byGroups false) takes the row over from the
// sync, see "Origin of a grant" in docs/design.md.

// teamMemberViaGroups is the "via" of the activity row of a membership that the group sync made.
const teamMemberViaGroups = "groups"

// insertTeamMember adds the user to the team and tells them and the team's boards. actorID is the
// person who did it, empty for a change that no person made.
func insertTeamMember(r *http.Request, tx pgx.Tx, teamID, userID, role, actorID string, byGroups bool) error {
	if _, err := tx.Exec(r.Context(), `INSERT INTO team_members (team_id, user_id, role, oidc_granted) VALUES ($1, $2, $3, $4)`,
		teamID, userID, role, byGroups); err != nil {
		return err
	}
	data := map[string]any{"user_id": userID, "role": role}
	if byGroups {
		// The notice says so: nobody added the person, their sign-in groups did.
		data["via"] = teamMemberViaGroups
	}
	err := recordActivity(r.Context(), tx, activityEntry{
		TeamID: &teamID, ActorID: actorID, Kind: activityTeamMemberAdded, Data: data, Direct: []string{userID},
	})
	if err != nil {
		return err
	}
	// The team's boards are the new member's now.
	if err := emitOverviewHints(r.Context(), tx, eventOverviewChanged, overviewAudience{UserIDs: []string{userID}}); err != nil {
		return err
	}
	return notifyTeamMembersChanged(r, tx, teamID, userID)
}

// setTeamMemberRole gives the member another role. A role set by hand is a manual one from then
// on (the sync leaves the row alone); the sync's own change keeps the row its own, and a role it
// can now give needs no more "kept" mark.
func setTeamMemberRole(r *http.Request, tx pgx.Tx, teamID, userID, role string, byGroups bool) error {
	_, err := tx.Exec(r.Context(),
		`UPDATE team_members SET role = $3, oidc_granted = oidc_granted AND $4, oidc_kept = false WHERE team_id = $1 AND user_id = $2`,
		teamID, userID, role, byGroups)
	if err != nil {
		return err
	}
	return notifyTeamMembersChanged(r, tx, teamID, userID)
}

// removeTeamMember removes the member with their bots, drops the watches on the team's boards
// that nobody may read any more (the caller has these boards in its plan, see
// txPlan.readBoards) and returns the ids removed. A person who takes away a right the groups gave
// leaves an exclusion, so that the next login does not give it again; the caller then holds the
// user FOR KEY SHARE (lockKeyShare in the plan), which the foreign key of the exclusion needs.
func removeTeamMember(r *http.Request, tx pgx.Tx, teamID, userID string, byGroups bool) ([]string, error) {
	// A person's bots go with them: a team that took in a bot because of its owner has no
	// reason to keep it once the owner is gone.
	rows, err := tx.Query(r.Context(),
		`WITH removed AS (
		   DELETE FROM team_members WHERE team_id = $1
		     AND (user_id = $2 OR user_id IN (SELECT id FROM users WHERE bot_owner_user_id = $2))
		   RETURNING user_id, oidc_granted
		 ), excluded AS (
		   INSERT INTO oidc_group_exclusions (user_id, team_id)
		   SELECT user_id, $1 FROM removed WHERE oidc_granted AND NOT $3
		   ON CONFLICT DO NOTHING
		 )
		 SELECT user_id FROM removed`, teamID, userID, byGroups)
	if err != nil {
		return nil, err
	}
	removedIDs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	if err := dropWatchesWithoutMembership(r.Context(), tx, boardsOfTeamSQL, teamID); err != nil {
		return nil, err
	}
	if err := notifyTeamMembersChanged(r, tx, teamID, userID); err != nil {
		return nil, err
	}
	// The bots that went with the person lose the team too.
	if err := emitOverviewHints(r.Context(), tx, eventTeamChanged, overviewAudience{UserIDs: removedIDs}); err != nil {
		return nil, err
	}
	// The bots that went with the person have their channels changed too.
	for _, removedID := range removedIDs {
		if removedID != userID {
			if err := notifyChannelsChanged(r, tx, removedID); err != nil {
				return nil, err
			}
		}
	}
	return removedIDs, nil
}

// memberRequest names the user to add to a team or board, by id or by email.
type memberRequest struct {
	UserID string `json:"user_id"`
	Email  string `json:"email"`
	Role   string `json:"role" doc:"Board roles: editor, viewer. Team roles: owner, admin, member."`
}

func (s *Server) resolveUser(ctx context.Context, req memberRequest) (string, error) {
	var userID string
	var err error
	switch {
	case req.UserID != "":
		id, idErr := parseID(req.UserID)
		if idErr != nil {
			return "", badRequest("no such user")
		}
		err = s.db.QueryRow(ctx, `SELECT id FROM users WHERE id = $1 AND NOT deactivated AND NOT bot_deleted`, id).Scan(&userID)
	case req.Email != "":
		err = s.db.QueryRow(ctx, `SELECT id FROM users WHERE lower(email) = $1 AND NOT deactivated AND NOT bot_deleted`, normalizeEmail(req.Email)).Scan(&userID)
	default:
		return "", badRequest("user_id or email is required")
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return "", badRequest("no such user")
	}
	return userID, err
}
