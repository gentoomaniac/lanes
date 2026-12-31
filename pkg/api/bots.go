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
	maxBotsPerOwner = 20
	maxBotName      = 100
)

var (
	errBotsCannot = newError(http.StatusForbidden, "bots cannot do this")
	errBotLocked  = newError(http.StatusForbidden, "an instance admin disabled this bot, only an admin can enable it")
)

// bot is an account that exists for API tokens only, as its owner sees it. It belongs to the
// person or the team that made it: a personal bot is managed by that person, a team bot by the
// team's owners and admins. See "Bot accounts" in docs/design.md.
type bot struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	AvatarColor string `json:"avatar_color"`
	// AvatarURL is the uploaded icon; without one the UI draws a default from the colour.
	AvatarURL *string `json:"avatar_url"`
	// Disabled bots have no working tokens. DisabledByAdmin says an instance admin did it, so
	// the owner cannot enable the bot again.
	Disabled        bool      `json:"disabled"`
	DisabledByAdmin bool      `json:"disabled_by_admin"`
	OwnerUserID     *string   `json:"owner_user_id"`
	OwnerTeamID     *string   `json:"owner_team_id"`
	CreatedAt       time.Time `json:"created_at"`
}

// botColumns is a var because the avatar URL is built by SQL; see avatarURLColumn.
var botColumns = `id, name, avatar_color, ` + avatarURLColumn("") + `, deactivated, bot_admin_disabled, bot_owner_user_id, bot_owner_team_id, created_at`

// managedBotIDsSQL selects the ids of the bots the user in $1 manages, by the rule of manageBot:
// their own bots and those of the teams they own or administer.
const managedBotIDsSQL = `SELECT id FROM users
	WHERE is_bot AND NOT bot_deleted AND (bot_owner_user_id = $1 OR bot_owner_team_id IN (
	  SELECT team_id FROM team_members WHERE user_id = $1 AND role IN ('` + teamRoleOwner + `', '` + teamRoleAdmin + `')))`

func scanBot(row pgx.Row) (bot, error) {
	var b bot
	err := row.Scan(&b.ID, &b.Name, &b.AvatarColor, &b.AvatarURL, &b.Disabled, &b.DisabledByAdmin, &b.OwnerUserID, &b.OwnerTeamID, &b.CreatedAt)
	return b, err
}

func (s *Server) registerBotRoutes() {
	s.routeAuthed("GET /api/bots", s.listBots)
	s.routeAuthed("POST /api/bots", s.createBot)
	s.routeAuthed("PATCH /api/bots/{id}", s.patchBot)
	s.routeAuthed("DELETE /api/bots/{id}", s.deleteBot)
	s.routeUploadUpTo("PUT /api/bots/{id}/avatar", s.uploadBotAvatar, maxAvatarUploadBytes)
	s.routeAuthed("DELETE /api/bots/{id}/avatar", s.deleteBotAvatar)
	s.routeAuthed("GET /api/bots/{id}/tokens", s.listBotTokens)
	s.routeAuthed("POST /api/bots/{id}/tokens", s.createBotToken)
	s.routeAuthed("DELETE /api/bots/{id}/tokens/{tokenId}", s.revokeBotToken)
}

// peopleOnly refuses bots: they never own boards or teams, so the routes that make some are not
// theirs, whatever the token's scope.
func peopleOnly(h handler) handler {
	return func(w http.ResponseWriter, r *http.Request, me *user) error {
		if me != nil && me.IsBot {
			return errBotsCannot
		}
		return h(w, r, me)
	}
}

// refuseBotInCharge is for the places that give an account a role over a team: a bot only ever
// gets what people give it, as a plain team member or a board editor or viewer.
func refuseBotInCharge(ctx context.Context, q querier, userID string) error {
	var isBot bool
	err := q.QueryRow(ctx, `SELECT is_bot FROM users WHERE id = $1`, userID).Scan(&isBot)
	if err != nil {
		return err
	}
	if isBot {
		return badRequest("a bot can only be a plain team member")
	}
	return nil
}

// refuseRetiredBot is the check of every change that gives an account a place somewhere, in the
// transaction that holds the account's row FOR SHARE (planned in txPlan.Users). The plan of whoever
// calls retireBots locks the bots FOR UPDATE before it removes their memberships, so this either
// runs first and the memberships are removed afterwards, or sees the bot as deleted.
func refuseRetiredBot(ctx context.Context, q querier, userID string) error {
	var isRetired bool
	err := q.QueryRow(ctx, `SELECT bot_deleted FROM users WHERE id = $1`, userID).Scan(&isRetired)
	if err != nil {
		return err
	}
	if isRetired {
		return badRequest("no such user")
	}
	return nil
}

// botOwnerNameForAdmins is the SQL for the name of the person or team that owns the bot in the
// row of the given alias, empty for people. Only for instance admins, who see every team.
func botOwnerNameForAdmins(alias string) string {
	return `coalesce((SELECT o.name FROM users o WHERE o.id = ` + alias + `bot_owner_user_id),
	                 (SELECT t.name FROM teams t WHERE t.id = ` + alias + `bot_owner_team_id), '')`
}

// Who owns a bot, as the viewer may know it (bot_owner_kind).
const (
	botOwnerYou      = "you"       // the viewer
	botOwnerPerson   = "person"    // another person
	botOwnerYourTeam = "your_team" // a team the viewer is a member of
	botOwnerTeam     = "team"      // another team, which is not named
)

// botOwnerColumns is the SQL for two columns, the kind and the label of the owner of the bot in
// the row of the given alias, as the viewer (the uuid in the placeholder, null for a visitor who
// is not logged in) may know them. Anyone can make a bot with any name, so the person who adds
// one must see whose it is, but a team's name is private to its members: others get "a team".
// A visitor learns nothing. The label of a person is their name, with the email when
// withEmail: where the viewer can see emails anyway, it is what tells two people of one name apart.
func botOwnerColumns(alias, viewer string, withEmail bool) string {
	personLabel := `o.name`
	if withEmail {
		personLabel = `o.name || ' <' || o.email || '>'`
	}
	return `CASE WHEN NOT ` + alias + `is_bot OR ` + viewer + ` IS NULL THEN ''
	             WHEN ` + alias + `bot_owner_user_id = ` + viewer + ` THEN '` + botOwnerYou + `'
	             WHEN ` + alias + `bot_owner_user_id IS NOT NULL THEN '` + botOwnerPerson + `'
	             WHEN EXISTS (SELECT 1 FROM team_members tm WHERE tm.team_id = ` + alias + `bot_owner_team_id AND tm.user_id = ` + viewer + `)
	                  THEN '` + botOwnerYourTeam + `'
	             ELSE '` + botOwnerTeam + `' END,
	        CASE WHEN NOT ` + alias + `is_bot OR ` + viewer + ` IS NULL THEN ''
	             WHEN ` + alias + `bot_owner_user_id IS NOT NULL
	                  THEN (SELECT ` + personLabel + ` FROM users o WHERE o.id = ` + alias + `bot_owner_user_id)
	             ELSE coalesce((SELECT t.name FROM teams t JOIN team_members tm ON tm.team_id = t.id
	                            WHERE t.id = ` + alias + `bot_owner_team_id AND tm.user_id = ` + viewer + `), 'a team') END`
}

// viewerOf is the account that asks, nil for a visitor who is not logged in.
func viewerOf(ctx context.Context) *string {
	if user := authOf(ctx).user; user != nil {
		return &user.ID
	}
	return nil
}

// retiredBots is what retireBots changed, for the events that follow the transaction.
type retiredBots struct {
	boardIDs, teamIDs []string
}

// retireBots deletes the bots matching the condition (on the users table, with one argument): they
// stay as disabled rows, so that their comments, messages and the replies under them keep their
// place, but lose their tokens, memberships and card assignments. Contract: the caller's plan must
// hold the matching bots FOR UPDATE (manageBot, deleteTeam), which waits for every transaction
// that is putting a bot somewhere (they hold the row FOR SHARE, see refuseRetiredBot). Nothing
// here checks that, and the guard of plannedTx cannot see a missing row.
func retireBots(ctx context.Context, tx pgx.Tx, condition string, arg any) (retiredBots, error) {
	rows, err := tx.Query(ctx,
		`UPDATE users SET deactivated = true, bot_deleted = true WHERE is_bot AND NOT bot_deleted AND `+condition+` RETURNING id`, arg)
	if err != nil {
		return retiredBots{}, err
	}
	botIDs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(botIDs) == 0 {
		return retiredBots{}, err
	}
	var retired retiredBots
	for _, botID := range botIDs {
		if err := revokeAPITokens(ctx, tx, botID); err != nil {
			return retired, err
		}
		if err := notifyUserRevoked(ctx, tx, botID); err != nil {
			return retired, err
		}
	}
	rows, err = tx.Query(ctx, `DELETE FROM board_members WHERE user_id = ANY($1::uuid[]) RETURNING board_id, user_id, role`, botIDs)
	if err != nil {
		return retired, err
	}
	type botSeat struct{ BoardID, BotID, Role string }
	seats, err := pgx.CollectRows(rows, pgx.RowToStructByPos[botSeat])
	if err != nil {
		return retired, err
	}
	for _, seat := range seats {
		retired.boardIDs = append(retired.boardIDs, seat.BoardID)
		// Nobody removed the bot, so the row has no actor.
		err = recordActivity(ctx, tx, activityEntry{
			BoardID: &seat.BoardID, Kind: activityBoardMemberRemoved,
			Data: map[string]any{"user_id": seat.BotID, "role": seat.Role, "reason": "bot_retired"},
		})
		if err != nil {
			return retired, err
		}
	}
	rows, err = tx.Query(ctx, `DELETE FROM team_members WHERE user_id = ANY($1::uuid[]) RETURNING team_id`, botIDs)
	if err != nil {
		return retired, err
	}
	if retired.teamIDs, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
		return retired, err
	}
	for _, statement := range []string{
		`DELETE FROM card_members WHERE user_id = ANY($1::uuid[])`,
		`DELETE FROM watches WHERE user_id = ANY($1::uuid[])`,
	} {
		if _, err := tx.Exec(ctx, statement, botIDs); err != nil {
			return retired, err
		}
	}
	return retired, nil
}

// revokeBotTokensOf ends the tokens of the personal bots of a person, when their account is
// taken back with a password reset: the bots stay, and their owner makes new tokens.
func revokeBotTokensOf(ctx context.Context, tx pgx.Tx, ownerID string) error {
	rows, err := tx.Query(ctx, `SELECT id FROM users WHERE bot_owner_user_id = $1`, ownerID)
	if err != nil {
		return err
	}
	botIDs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, botID := range botIDs {
		if err := revokeAPITokens(ctx, tx, botID); err != nil {
			return err
		}
		if err := notifyUserRevoked(ctx, tx, botID); err != nil {
			return err
		}
	}
	return nil
}

// notifyRetired refreshes the boards and teams a retired bot was a member of, in the transaction.
func notifyRetired(r *http.Request, tx pgx.Tx, retired retiredBots) error {
	for _, boardID := range retired.boardIDs {
		if err := notify(r, tx, event{BoardID: boardID, Type: eventMembersChanged}); err != nil {
			return err
		}
	}
	for _, teamID := range retired.teamIDs {
		if err := notifyTeamBoards(r, tx, teamID, eventMembersChanged); err != nil {
			return err
		}
	}
	return nil
}

// disableBotsOf disables the personal bots of a person who was deactivated, and ends their
// tokens: a bot answers to its owner. Reactivating the person does not enable them again. The
// caller's plan holds the bots' rows already (patchUserLockSet), so this takes no lock of its own.
func disableBotsOf(ctx context.Context, tx pgx.Tx, ownerID string) error {
	rows, err := tx.Query(ctx,
		`UPDATE users SET deactivated = true WHERE bot_owner_user_id = $1 AND NOT deactivated RETURNING id`, ownerID)
	if err != nil {
		return err
	}
	botIDs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, botID := range botIDs {
		if err := revokeAPITokens(ctx, tx, botID); err != nil {
			return err
		}
		if err := notifyUserRevoked(ctx, tx, botID); err != nil {
			return err
		}
	}
	return nil
}

// listBots lists the bots the user manages: their own, or those of the team named by team_id
// (team owners and admins only).
func (s *Server) listBots(w http.ResponseWriter, r *http.Request, me *user) error {
	owner, ownerColumn := me.ID, "bot_owner_user_id"
	if teamID := r.URL.Query().Get("team_id"); teamID != "" {
		teamID, err := parseID(teamID)
		if err != nil {
			return err
		}
		if _, err := s.requireTeamRole(r.Context(), me, teamID, teamRoleAdmin); err != nil {
			return err
		}
		owner, ownerColumn = teamID, "bot_owner_team_id"
	}
	rows, err := s.db.Query(r.Context(),
		`SELECT `+botColumns+` FROM users WHERE `+ownerColumn+` = $1 AND NOT bot_deleted ORDER BY lower(name), id`, owner)
	if err != nil {
		return err
	}
	bots, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (bot, error) { return scanBot(row) })
	if bots == nil {
		bots = []bot{}
	}
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, bots)
	return nil
}

type createBotRequest struct {
	Name   string  `json:"name" doc:"At most 100 bytes."`
	TeamID *string `json:"team_id" doc:"Makes a team bot, managed by the team's owners and admins; absent or null makes a personal bot."`
}

func validBotName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > maxBotName {
		return "", badRequest("name is required and at most 100 bytes")
	}
	return name, nil
}

func (s *Server) createBot(w http.ResponseWriter, r *http.Request, me *user) error {
	var body createBotRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	name, err := validBotName(body.Name)
	if err != nil {
		return err
	}
	var ownerUserID, ownerTeamID *string
	if body.TeamID != nil {
		teamID, err := parseID(*body.TeamID)
		if err != nil {
			return err
		}
		ownerTeamID = &teamID
	} else {
		ownerUserID = &me.ID
	}
	var created bot
	plan := txPlan{Users: rowLocks{me.ID: lockNoKeyUpdate}}
	if ownerTeamID != nil {
		plan.Teams = rowLocks{*ownerTeamID: lockUpdate}
	}
	err = s.inTxPlanned(r.Context(), plan, func(tx pgx.Tx) error {
		hasLiveSession, err := hasSession(r, tx, me.ID)
		if err != nil {
			return err
		}
		if !hasLiveSession {
			return errUnauthorized
		}
		// The lock on the owner makes the count below exact and keeps the owner's rights as
		// checked: the person's own row, locked by the transaction, or the team's admin role.
		if ownerTeamID != nil {
			if _, err := requireTeamRoleIn(r.Context(), tx, me, *ownerTeamID, teamRoleAdmin); err != nil {
				return err
			}
		}
		var existing int
		err = tx.QueryRow(r.Context(),
			`SELECT count(*) FROM users WHERE NOT bot_deleted AND (bot_owner_user_id = $1 OR bot_owner_team_id = $2)`, ownerUserID, ownerTeamID).Scan(&existing)
		if err != nil {
			return err
		}
		if existing >= maxBotsPerOwner {
			return newError(http.StatusConflict, "too many bots, delete one first")
		}
		// The password hash can never match a password, and the address cannot receive mail.
		created, err = scanBot(tx.QueryRow(r.Context(),
			`INSERT INTO users (id, email, name, password_hash, is_bot, bot_owner_user_id, bot_owner_team_id)
			 SELECT id, 'bot-' || id || '@bots.invalid', $1, '!', true, $2, $3 FROM gen_random_uuid() id
			 RETURNING `+botColumns, name, ownerUserID, ownerTeamID))
		if err != nil {
			return err
		}
		return recordAudit(r.Context(), tx, auditEntry{
			Kind: auditBotCreated, TargetType: auditTargetUser, TargetID: created.ID,
			Details: map[string]any{"name": created.Name, "owner_user_id": ownerUserID, "owner_team_id": ownerTeamID},
		})
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, created)
	return nil
}

// manageBot runs fn with the bot's row locked, once the user is known to manage the bot: the
// owner of a personal bot, an owner or admin of the team of a team bot. Anybody else gets a 404.
// Everything is checked inside the transaction, so a demotion or a logout that happened while
// the request waited is honoured. Admin rights do not count here; admins disable bots through
// the user list.
func (s *Server) manageBot(r *http.Request, me *user, botID string, fn func(tx pgx.Tx, b bot) error) error {
	// The bot's row is taken with the lock it is changed under, so that two calls on the same bot
	// (a double click, two team admins) take turns instead of upgrading their locks into a deadlock;
	// FOR UPDATE also waits for transactions that are putting the bot somewhere (refuseRetiredBot).
	// The team of the bot is read first to lock it too, and checked again under the locks.
	var plannedTeamID *string
	plan := func() (txPlan, error) {
		err := s.db.QueryRow(r.Context(), `SELECT bot_owner_team_id FROM users WHERE id = $1 AND is_bot AND NOT bot_deleted`, botID).Scan(&plannedTeamID)
		if errors.Is(err, pgx.ErrNoRows) {
			return txPlan{}, errNotFound
		}
		plan := txPlan{Users: rowLocks{botID: lockUpdate}}
		if plannedTeamID != nil {
			plan.Teams = rowLocks{*plannedTeamID: lockUpdate}
		}
		return plan, err
	}
	return s.inTxReplanned(r.Context(), plan, func(tx pgx.Tx) error {
		hasLiveSession, err := hasSession(r, tx, me.ID)
		if err != nil {
			return err
		}
		if !hasLiveSession {
			return errUnauthorized
		}
		b, err := scanBot(tx.QueryRow(r.Context(),
			`SELECT `+botColumns+` FROM users WHERE id = $1 AND is_bot AND NOT bot_deleted`, botID))
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if !equalIDs(b.OwnerTeamID, plannedTeamID) {
			return errPlanStale
		}
		switch {
		case b.OwnerTeamID != nil:
			if _, err := requireTeamRoleIn(r.Context(), tx, me, *b.OwnerTeamID, teamRoleAdmin); err != nil {
				return err
			}
		case *b.OwnerUserID != me.ID:
			return errNotFound
		}
		return fn(tx, b)
	})
}

type patchBotRequest struct {
	Name     *string `json:"name"`
	Disabled *bool   `json:"disabled" doc:"true ends the bot's tokens for good; false lets the owner issue new ones."`
}

func (s *Server) patchBot(w http.ResponseWriter, r *http.Request, me *user) error {
	botID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var body patchBotRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if body.Name != nil {
		name, err := validBotName(*body.Name)
		if err != nil {
			return err
		}
		body.Name = &name
	}
	var updated bot
	err = s.manageBot(r, me, botID, func(tx pgx.Tx, b bot) error {
		isDisabling := body.Disabled != nil && *body.Disabled && !b.Disabled
		isEnabling := body.Disabled != nil && !*body.Disabled && b.Disabled
		if isEnabling && b.DisabledByAdmin {
			return errBotLocked
		}
		var err error
		updated, err = scanBot(tx.QueryRow(r.Context(),
			`UPDATE users SET name = coalesce($2, name), deactivated = coalesce($3, deactivated) WHERE id = $1
			 RETURNING `+botColumns, b.ID, body.Name, body.Disabled))
		if err != nil {
			return err
		}
		changes := map[string]any{}
		if body.Name != nil && *body.Name != b.Name {
			changes["name"] = auditChange(b.Name, *body.Name)
		}
		if isDisabling || isEnabling {
			changes["disabled"] = auditChange(b.Disabled, !b.Disabled)
		}
		if len(changes) > 0 {
			err = recordAudit(r.Context(), tx, auditEntry{Kind: auditBotUpdated, TargetType: auditTargetUser, TargetID: b.ID, Details: changes})
			if err != nil {
				return err
			}
		}
		if !isDisabling {
			return nil
		}
		// Disabling ends the tokens for good, like deactivating a person: enabling the bot
		// again does not bring them back.
		if err := revokeAPITokens(r.Context(), tx, b.ID); err != nil {
			return err
		}
		return notifyUserRevoked(r.Context(), tx, b.ID)
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, updated)
	return nil
}

func (s *Server) uploadBotAvatar(w http.ResponseWriter, r *http.Request, me *user) error {
	botID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	// Strangers must not spend a decoding slot or write a file; replaceBotAvatar checks again,
	// since the rights may change while the body is read.
	if err := s.manageBot(r, me, botID, func(pgx.Tx, bot) error { return nil }); err != nil {
		return err
	}
	key, err := s.storeUploadedAvatar(w, r, me)
	if err != nil {
		return err
	}
	return s.replaceBotAvatar(w, r, me, botID, &key)
}

func (s *Server) deleteBotAvatar(w http.ResponseWriter, r *http.Request, me *user) error {
	botID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	return s.replaceBotAvatar(w, r, me, botID, nil)
}

// replaceBotAvatar makes newKey (or none) the icon of the bot, for whoever manages it, and
// answers with the bot. Like replaceAvatar it deletes the previous file once the change is
// committed, and a new file whose change failed.
func (s *Server) replaceBotAvatar(w http.ResponseWriter, r *http.Request, me *user, botID string, newKey *string) error {
	var oldKey *string
	var updated bot
	err := s.manageBot(r, me, botID, func(tx pgx.Tx, b bot) error {
		err := tx.QueryRow(r.Context(), `SELECT avatar_key FROM users WHERE id = $1`, b.ID).Scan(&oldKey)
		if err != nil {
			return err
		}
		updated, err = scanBot(tx.QueryRow(r.Context(),
			`UPDATE users SET avatar_key = $2::text, avatar_updated_at = CASE WHEN $2::text IS NULL THEN NULL ELSE now() END
			 WHERE id = $1 RETURNING `+botColumns, b.ID, newKey))
		return err
	})
	if err != nil {
		if newKey != nil {
			s.removeFiles(r.Context(), []string{*newKey})
		}
		return err
	}
	if oldKey != nil {
		s.removeFiles(r.Context(), []string{*oldKey})
	}
	writeJSON(w, http.StatusOK, updated)
	return nil
}

// deleteBot retires the bot (see retireBots): it is gone from every list and loses its tokens
// and memberships, while what it wrote stays.
func (s *Server) deleteBot(w http.ResponseWriter, r *http.Request, me *user) error {
	botID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	err = s.manageBot(r, me, botID, func(tx pgx.Tx, b bot) error {
		retired, err := retireBots(r.Context(), tx, `id = $1`, b.ID)
		if err != nil {
			return err
		}
		err = recordAudit(r.Context(), tx, auditEntry{
			Kind: auditBotDeleted, TargetType: auditTargetUser, TargetID: b.ID,
			Details: map[string]any{"name": b.Name},
		})
		if err != nil {
			return err
		}
		return notifyRetired(r, tx, retired)
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) listBotTokens(w http.ResponseWriter, r *http.Request, me *user) error {
	botID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var tokens []apiToken
	err = s.manageBot(r, me, botID, func(tx pgx.Tx, b bot) error {
		tokens, err = listAPITokensOf(r.Context(), tx, b.ID)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, tokens)
	return nil
}

// createBotToken issues a token that acts as the bot. Like a person's token it needs a recently
// confirmed password of the manager, and a disabled bot gets none.
func (s *Server) createBotToken(w http.ResponseWriter, r *http.Request, me *user) error {
	botID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var body createAPITokenRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	token, err := body.validate()
	if err != nil {
		return err
	}
	var created apiToken
	err = s.manageBot(r, me, botID, func(tx pgx.Tx, b bot) error {
		if err := requireSudoTx(r, tx, me); err != nil {
			return err
		}
		if err := requireFactorSessionTx(r, tx, me); err != nil {
			return err
		}
		if b.Disabled {
			return newError(http.StatusConflict, "the bot is disabled, enable it first")
		}
		created, err = insertAPIToken(r.Context(), tx, b.ID, token)
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, createdAPIToken{created, token.secret})
	return nil
}

func (s *Server) revokeBotToken(w http.ResponseWriter, r *http.Request, me *user) error {
	botID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	tokenID, err := pathID(r, "tokenId")
	if err != nil {
		return err
	}
	err = s.manageBot(r, me, botID, func(tx pgx.Tx, b bot) error {
		return revokeAPITokenOf(r.Context(), tx, b.ID, tokenID)
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
