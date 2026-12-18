package api

import (
	"context"
	"crypto/cipher"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

// adminUser is a user as instance admins see them in the user list.
type adminUser struct {
	user
	Deactivated bool       `json:"deactivated"`
	LastLoginAt *time.Time `json:"last_login_at"`
	// LastActiveAt is the last authenticated request, accurate to the lastActiveInterval.
	LastActiveAt *time.Time `json:"last_active_at"`
	// Bot is set for a bot: whose it is, to show it with its owner's avatar.
	Bot *botBadge `json:"bot"`
	// BotOwner names the person or team that owns a bot, empty for people.
	BotOwner string `json:"bot_owner"`
	// StorageLimitMB is the user's own quota in MiB: null follows the server setting, 0 is none.
	StorageLimitMB   *int  `json:"storage_limit_mb"`
	StorageUsedBytes int64 `json:"storage_used_bytes"`
	// AdminViaSSO marks an admin whose right a group of the OIDC provider gave.
	AdminViaSSO bool `json:"admin_via_sso"`
	// TwoFactorEnabled says the account has two-step verification on, which an admin may turn off for it.
	TwoFactorEnabled bool `json:"two_factor_enabled"`
}

// adminUserColumns reads the stored admin right, group-given or not, as the list is for the admins
// who manage it (userColumns leaves out a group-given right, see there).
var adminUserColumns = userColumnsWith("is_admin") + `, deactivated, last_login_at, last_active_at, ` + botOwnerNameForAdmins("users.") + `, storage_limit_mb, ` + uploadedBytesSQL("users.") + `, admin_from_groups,
	EXISTS (SELECT 1 FROM user_two_factor WHERE user_id = users.id AND enabled_at IS NOT NULL)`

func scanAdminUser(row pgx.Row) (adminUser, error) {
	var u adminUser
	err := row.Scan(append(u.scanTargets(),
		&u.Deactivated, &u.LastLoginAt, &u.LastActiveAt, &u.BotOwner, &u.StorageLimitMB, &u.StorageUsedBytes, &u.AdminViaSSO, &u.TwoFactorEnabled)...)
	return u, err
}

func (s *Server) registerAdminUserRoutes() {
	s.routeAuthed("GET /api/admin/users", s.listUsers)
	s.routeAuthed("POST /api/admin/users", s.createUser)
	s.routeAuthed("PATCH /api/admin/users/{id}", s.patchUser)
	s.routeAuthed("DELETE /api/admin/users/{id}/two-factor", s.resetTwoFactor)
}

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	rows, err := s.db.Query(r.Context(), `SELECT `+adminUserColumns+` FROM users WHERE NOT bot_deleted ORDER BY lower(name)`)
	if err != nil {
		return err
	}
	users, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (adminUser, error) { return scanAdminUser(row) })
	if err != nil {
		return err
	}
	err = attachBotBadges(r.Context(), s.db, &me.ID, users, func(u *adminUser) (string, **botBadge) {
		return u.ID, &u.Bot
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, users)
	return nil
}

// requireActiveAdminTx is the admin check for mutations, run first inside their transaction: the
// check at the top of a handler ran before the body was read, and the caller may have been
// demoted, deactivated or logged out since. The transaction holds the admin's row FOR SHARE (the
// plan of inTxPlanned always locks the actor), which makes a concurrent demotion wait for us.
// patchUser does the same with its own, stronger locks. An admin right that a group sync gave
// counts only in a session of the OIDC provider (see groupAdminApplies).
func (s *Server) requireActiveAdminTx(r *http.Request, tx pgx.Tx, me *user) error {
	_, err := s.checkAdminTx(r, tx, me)
	return err
}

// requireLocalAdminTx is requireActiveAdminTx for what a group-given admin may not do: change who
// is a permanent admin or their credentials, or the sign-in settings. The right that the
// provider gives is revocable by the provider, so what it could use to outlast that is reserved
// for admins that no provider can take away (see "Privilege retention" in docs/design.md).
// action finishes "only a local admin can ...".
func (s *Server) requireLocalAdminTx(r *http.Request, tx pgx.Tx, me *user, action string) error {
	isFromGroups, err := s.checkAdminTx(r, tx, me)
	if err == nil && isFromGroups {
		return newError(http.StatusForbidden, "only a local admin can "+action)
	}
	return err
}

// checkAdminTx is the check of requireActiveAdminTx; it also says whether the admin right the
// request uses is a group-given one.
func (s *Server) checkAdminTx(r *http.Request, tx pgx.Tx, me *user) (isFromGroups bool, err error) {
	var isAdmin, isDeactivated bool
	err = tx.QueryRow(r.Context(), `SELECT is_admin, admin_from_groups, deactivated FROM users WHERE id = $1`, me.ID).
		Scan(&isAdmin, &isFromGroups, &isDeactivated)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, errForbidden
	}
	if err != nil {
		return false, err
	}
	hasLiveSession, err := hasSession(r, tx, me.ID)
	if err != nil {
		return false, err
	}
	if isDeactivated || !hasLiveSession {
		return false, errForbidden
	}
	isActiveAdmin, err := s.adminRightApplies(r, tx, me.ID, isAdmin, isFromGroups)
	if err != nil {
		return false, err
	}
	if !isActiveAdmin {
		return false, errForbidden
	}
	return isFromGroups, nil
}

// createUser makes an account with a password the admin chose; the user must replace it on the
// first login. This is how accounts come to exist in the registration mode "admin".
func (s *Server) createUser(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	var body struct {
		Email    string `json:"email"`
		Name     string `json:"name"`
		Password string `json:"password"`
	}
	if err := readJSON(r, &body); err != nil {
		return err
	}
	signup, err := s.newAccount(r.Context(), body.Email, body.Name, body.Password)
	if err != nil {
		return err
	}
	var created adminUser
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		if err := s.requireActiveAdminTx(r, tx, me); err != nil {
			return err
		}
		created, err = scanAdminUser(tx.QueryRow(r.Context(),
			`INSERT INTO users (email, name, password_hash, must_change_password) VALUES ($1, $2, $3, true)
			 RETURNING `+adminUserColumns, signup.email, signup.name, signup.passwordHash))
		if err != nil {
			return err
		}
		return recordAudit(r.Context(), tx, auditEntry{
			Kind: auditUserCreated, TargetType: auditTargetUser, TargetID: created.ID,
			Details: map[string]any{"email": created.Email, "name": created.Name},
		})
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, created)
	return nil
}

// notifyUserRevoked tells every server process to end the user's open event streams. Inside the
// transaction, NOTIFY is only sent once the sessions are really gone.
func notifyUserRevoked(ctx context.Context, tx pgx.Tx, userID string) error {
	return notifyUser(ctx, tx, userEvent{Type: eventUserRevoked, UserID: userID})
}

func notifyUser(ctx context.Context, tx execer, e userEvent) error {
	payload, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `SELECT pg_notify($1, $2)`, userNotifyChannel, string(payload))
	return err
}

// patchUserLockSet selects the users patchUser locks ($1 the target, $2 whether the target's
// active personal bots are deactivated with it). The admins are the local ones: an admin right
// that a group sync gave never counts for the last-admin rule, so the instance keeps one that no
// provider can take away (the sync changes those rows without this lock set, see "Privilege
// retention" in docs/design.md).
const patchUserLockSet = `((is_admin AND NOT admin_from_groups AND NOT deactivated) OR id = $1 OR ($2 AND bot_owner_user_id = $1 AND NOT deactivated))`

// patchUserRequest is the body of patchUser. It is an alias of an unnamed struct on purpose: the
// type error readJSON returns names the struct, and clients see that text.
type patchUserRequest = struct {
	IsAdmin     *bool   `json:"is_admin"`
	Deactivated *bool   `json:"deactivated"`
	Password    *string `json:"password"`
	// StorageLimitMB: null goes back to the server setting, 0 is unlimited.
	StorageLimitMB optionalLimit `json:"storage_limit_mb"`
	// Code is a current code of the admin's own second step, asked while they have two-step on for
	// a change that could give them another local-admin identity (see requireFreshFactorTx).
	Code string `json:"code"`
}

// patchUser changes admin rights, deactivates or reactivates a user, or resets the password
// (which forces the user to choose a new one). Deactivating and resetting end the user's sessions.
func (s *Server) patchUser(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	targetID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var body patchUserRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if err := body.StorageLimitMB.validate(); err != nil {
		return err
	}
	var newHash *string
	if body.Password != nil {
		if err := checkPassword(*body.Password); err != nil {
			return err
		}
		hash, err := s.hashPassword(r.Context(), *body.Password)
		if err != nil {
			return err
		}
		newHash = &hash
	}

	aead, err := s.twoFactorCipher(r.Context())
	if err != nil {
		return err
	}
	guess, err := s.startCodeGuess(r, me.ID, "admin", body.Code != "")
	if err != nil {
		return err
	}

	var updated adminUser
	// The users to lock are known only by reading them: every active admin (concurrent demotions
	// take turns, so the count of remaining admins below cannot be outdated), the target and, when
	// a person is deactivated, their active personal bots. The bots are locked up front, with
	// everybody else in id order, because a bot's own requests lock the bot and then its owner,
	// and a bot may sort before its owner (see "Global lock order and the lock plan" in
	// docs/design.md). Under the locks the set is read again and the request plans anew if it
	// changed.
	isDeactivating := body.Deactivated != nil && *body.Deactivated
	var plannedIDs []string
	plan := func() (txPlan, error) {
		lockedIDs, err := queryIDs(r.Context(), s.db, `SELECT id FROM users WHERE `+patchUserLockSet, targetID, isDeactivating)
		if err != nil {
			return txPlan{}, err
		}
		plan := txPlan{Users: make(rowLocks, len(lockedIDs))}
		for _, id := range lockedIDs {
			plan.Users[id] = lockUpdate
		}
		plannedIDs = lockedIDs
		return plan, nil
	}
	err = s.inTxReplanned(r.Context(), plan, func(tx pgx.Tx) error {
		if err := requireSameIDs(r.Context(), tx, plannedIDs, `SELECT id FROM users WHERE `+patchUserLockSet, targetID, isDeactivating); err != nil {
			return err
		}
		locked, err := loadLockedUsers(r.Context(), tx, targetID, isDeactivating)
		if err != nil {
			return err
		}
		if err := s.checkUserPatch(r, tx, me, targetID, body, newHash, locked, aead); err != nil {
			return err
		}
		var wasStorageLimitMB *int
		err = tx.QueryRow(r.Context(), `SELECT storage_limit_mb FROM users WHERE id = $1`, targetID).Scan(&wasStorageLimitMB)
		if err != nil {
			return err
		}
		isAdmin, isDeactivated := locked.wasAdmin, locked.wasDeactivated
		if body.IsAdmin != nil {
			isAdmin = *body.IsAdmin
		}
		if body.Deactivated != nil {
			isDeactivated = *body.Deactivated
		}
		isLastAdmin := len(locked.activeAdmins) == 1 && locked.activeAdmins[0] == targetID
		if isLastAdmin && (!isAdmin || isDeactivated) {
			return newError(http.StatusConflict, "there must be at least one active instance admin")
		}

		// Any admin change by hand makes the right a manual one: promoting a group-given admin
		// keeps it for good, demoting one also leaves an exclusion, so the sync does not give it
		// again while a group still does.
		isAdminFromGroups := locked.wasAdminFromGroups && body.IsAdmin == nil
		updated, err = scanAdminUser(tx.QueryRow(r.Context(),
			`UPDATE users SET is_admin = $2, deactivated = $3, password_hash = coalesce($4, password_hash),
			        must_change_password = must_change_password OR $4::text IS NOT NULL,
			        bot_admin_disabled = CASE WHEN $5::boolean IS NULL THEN bot_admin_disabled ELSE is_bot AND $5 END,
			        storage_limit_mb = CASE WHEN $6 THEN $7 ELSE storage_limit_mb END,
			        admin_from_groups = $8
			 WHERE id = $1 RETURNING `+adminUserColumns, targetID, isAdmin, isDeactivated, newHash, body.Deactivated,
			body.StorageLimitMB.isSet, body.StorageLimitMB.value, isAdminFromGroups))
		if err != nil {
			return err
		}
		changes := map[string]any{}
		if isAdmin != locked.wasAdmin {
			changes["is_admin"] = auditChange(locked.wasAdmin, isAdmin)
		}
		if isAdminFromGroups != locked.wasAdminFromGroups {
			changes["admin_from_groups"] = auditChange(locked.wasAdminFromGroups, isAdminFromGroups)
			if !isAdmin {
				_, err = tx.Exec(r.Context(), `INSERT INTO oidc_group_exclusions (user_id, team_id) VALUES ($1, NULL) ON CONFLICT DO NOTHING`, targetID)
				if err != nil {
					return err
				}
			}
		}
		if isDeactivated != locked.wasDeactivated {
			changes["deactivated"] = auditChange(locked.wasDeactivated, isDeactivated)
		}
		if body.StorageLimitMB.isSet {
			changes["storage_limit_mb"] = auditChange(wasStorageLimitMB, body.StorageLimitMB.value)
		}
		if newHash != nil {
			// The password itself is never kept; setting it ends the sessions and tokens.
			changes["password_set"] = true
		}
		if isDeactivated != locked.wasDeactivated || newHash != nil {
			changes["sessions_revoked"], changes["tokens_revoked"] = true, true
		}
		if len(changes) > 0 {
			err = recordAudit(r.Context(), tx, auditEntry{Kind: auditUserUpdated, TargetType: auditTargetUser, TargetID: targetID, Details: changes})
			if err != nil {
				return err
			}
		}
		// Reactivating deletes too: cookies that raced the deactivation must not come back to life.
		if isDeactivated == locked.wasDeactivated && newHash == nil {
			return nil
		}
		return endUserSessions(r.Context(), tx, targetID, isDeactivated && !locked.wasDeactivated)
	})
	if err := guess.finish(err); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, updated)
	return nil
}

// lockedUsers is what patchUser reads under the locks of its plan.
type lockedUsers struct {
	// activeAdmins are the local ones: see patchUserLockSet.
	activeAdmins []string
	// The target as it was: wasAdmin is the stored right, group-given or not.
	wasAdmin, wasAdminFromGroups, wasDeactivated, isBot bool
}

// loadLockedUsers reads the users patchUser has locked: the active admins and the state of the
// target. A target that does not exist or is a deleted bot is pgx.ErrNoRows.
func loadLockedUsers(ctx context.Context, tx pgx.Tx, targetID string, isDeactivating bool) (lockedUsers, error) {
	rows, err := tx.Query(ctx,
		`SELECT id, is_admin, admin_from_groups, deactivated, is_bot, bot_deleted FROM users WHERE `+patchUserLockSet+` ORDER BY id`,
		targetID, isDeactivating)
	if err != nil {
		return lockedUsers{}, err
	}
	var locked lockedUsers
	var isDeleted, isTargetFound bool
	for rows.Next() {
		var rowID string
		var isAdminRow, isFromGroupsRow, isDeactivatedRow, isBotRow, isDeletedRow bool
		if err := rows.Scan(&rowID, &isAdminRow, &isFromGroupsRow, &isDeactivatedRow, &isBotRow, &isDeletedRow); err != nil {
			return lockedUsers{}, err
		}
		if isAdminRow && !isFromGroupsRow && !isDeactivatedRow {
			locked.activeAdmins = append(locked.activeAdmins, rowID)
		}
		if rowID == targetID {
			locked.wasAdmin, locked.wasAdminFromGroups, locked.wasDeactivated, locked.isBot, isDeleted, isTargetFound =
				isAdminRow, isFromGroupsRow, isDeactivatedRow, isBotRow, isDeletedRow, true
		}
	}
	if err := rows.Err(); err != nil {
		return lockedUsers{}, err
	}
	if !isTargetFound || isDeleted {
		return lockedUsers{}, pgx.ErrNoRows
	}
	return locked, nil
}

// checkUserPatch refuses a change the acting admin may not make to the target: the admin must
// still be an active admin, a bot has its own restrictions, and the sensitive changes need a
// recently confirmed password, and those that give an account a local-admin login a code as well.
func (s *Server) checkUserPatch(r *http.Request, tx pgx.Tx, me *user, targetID string, body patchUserRequest, newHash *string, locked lockedUsers, aead cipher.AEAD) error {
	// The admin check at the top ran before the body was read and may be outdated: an admin who
	// was demoted or deactivated meanwhile, or whose session ended, must not go on. The acting
	// admin may be group-given, who is no member of activeAdmins, so the right is checked as the
	// request's session has it.
	// What would let a group-given admin outlast the group is reserved for local admins: making
	// admins, the passwords of other people and the sessions of other admins.
	switch {
	case body.IsAdmin != nil:
		if err := s.requireLocalAdminTx(r, tx, me, "grant or remove admin rights"); err != nil {
			return err
		}
	case targetID != me.ID && (newHash != nil || (body.Deactivated != nil && locked.wasAdmin)):
		if err := s.requireLocalAdminTx(r, tx, me, "set the password of another person or deactivate another admin"); err != nil {
			return err
		}
	default:
		if err := s.requireActiveAdminTx(r, tx, me); err != nil {
			return err
		}
	}
	// A bot has no password and is never an instance admin; an admin can only disable it.
	if locked.isBot && (newHash != nil || (body.IsAdmin != nil && *body.IsAdmin)) {
		return badRequest("a bot has no password and cannot be an instance admin")
	}
	if locked.isBot && body.Deactivated != nil && !*body.Deactivated && locked.wasDeactivated {
		var isOwnerDeactivated bool
		err := tx.QueryRow(r.Context(),
			`SELECT coalesce(bool_or(o.deactivated), false) FROM users b JOIN users o ON o.id = b.bot_owner_user_id WHERE b.id = $1`,
			targetID).Scan(&isOwnerDeactivated)
		if err != nil {
			return err
		}
		if isOwnerDeactivated {
			return newError(http.StatusConflict, "the bot's owner is deactivated, reactivate the owner first")
		}
	}
	// A stolen admin cookie must not be able to make another admin, set a password or bring an
	// account back; those need a recently confirmed password.
	// Taking over a group-given admin right by hand, in either direction, is such a change too.
	isGrantingAdmin := body.IsAdmin != nil && (*body.IsAdmin != locked.wasAdmin || locked.wasAdminFromGroups)
	isReactivating := locked.wasDeactivated && body.Deactivated != nil && !*body.Deactivated
	if !isGrantingAdmin && !isReactivating && newHash == nil {
		return nil
	}
	if err := requireSudoTx(r, tx, me); err != nil {
		return err
	}
	// What gives another account a local-admin login could let a stolen session make an identity
	// that resets the admin's own second step: an admin with two-step on proves it again.
	isMakingLocalAdmin := body.IsAdmin != nil && *body.IsAdmin && (!locked.wasAdmin || locked.wasAdminFromGroups)
	isSettingLocalAdminPassword := newHash != nil && locked.wasAdmin && !locked.wasAdminFromGroups
	isReactivatingAdmin := isReactivating && locked.wasAdmin
	if isMakingLocalAdmin || isSettingLocalAdminPassword || isReactivatingAdmin {
		_, err := s.requireFreshFactorTx(r, tx, me, body.Code, aead)
		return err
	}
	return nil
}

// endUserSessions ends everything the user is signed in with. A reset link must not outlive the
// password or the account state it was issued for. When the user is being deactivated, their
// bots are disabled and their Trello imports stopped.
func endUserSessions(ctx context.Context, tx pgx.Tx, userID string, isDeactivating bool) error {
	if _, err := tx.Exec(ctx, `DELETE FROM password_resets WHERE user_id = $1`, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, userID); err != nil {
		return err
	}
	if err := deleteLoginChallenges(ctx, tx, userID); err != nil {
		return err
	}
	if err := dropPushSubscriptions(ctx, tx, userID); err != nil {
		return err
	}
	if err := revokeAPITokens(ctx, tx, userID); err != nil {
		return err
	}
	if isDeactivating {
		if err := disableBotsOf(ctx, tx, userID); err != nil {
			return err
		}
		if err := stopTrelloImportsOf(ctx, tx, userID); err != nil {
			return err
		}
	}
	return notifyUserRevoked(ctx, tx, userID)
}
