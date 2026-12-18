package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

// meResponse is the user with their storage usage, which the profile shows.
type meResponse struct {
	*user
	// StorageUsedBytes is what the user uploaded, StorageLimitMB their quota in MiB (0: none).
	StorageUsedBytes int64 `json:"storage_used_bytes"`
	StorageLimitMB   int   `json:"storage_limit_mb"`
	// InboxCount is how many open cards the user's personal inbox holds, for the badge of its link.
	InboxCount int `json:"inbox_count"`
}

func (s *Server) getMe(w http.ResponseWriter, r *http.Request, me *user) error {
	usedBytes, limitMB, err := storageUsage(r.Context(), s.db, me.ID)
	if err != nil {
		return err
	}
	var inboxCount int
	err = s.db.QueryRow(r.Context(),
		`SELECT count(*) FROM cards c JOIN boards b ON b.id = c.board_id
		 WHERE b.kind = 'inbox' AND b.owner_user_id = $1 AND inbox_access_level(b.id, $1) > 0 AND NOT c.archived`, me.ID).Scan(&inboxCount)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, meResponse{user: me, StorageUsedBytes: usedBytes, StorageLimitMB: limitMB, InboxCount: inboxCount})
	return nil
}

type patchMeRequest struct {
	Name                 *string `json:"name"`
	Theme                *string `json:"theme" enum:"system,light,dark"`
	ColorTheme           *string `json:"color_theme" doc:"A colour theme string (a preset id or 2 or 3 #rrggbb colours); empty goes back to the instance default."`
	UseBoardThemes       *bool   `json:"use_board_themes" doc:"Off: a board's own colour theme never replaces mine."`
	ShowBoardBackgrounds *bool   `json:"show_board_backgrounds" doc:"Off: boards show the plain page background instead of their colour or photo."`
	CardsTable           *string `json:"cards_table" enum:"standard,compact" doc:"The layout of the table on the cards page."`
	AvatarColor          *string `json:"avatar_color"`
	ShowLinkPreviews     *bool   `json:"show_link_previews" doc:"false: this account's apps do not show link previews of cards."`
	Password             *string `json:"password"`
	CurrentPassword      string  `json:"current_password"`
}

func (s *Server) patchMe(w http.ResponseWriter, r *http.Request, me *user) error {
	var body patchMeRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if me.MustChangePassword && body.Password == nil {
		return newError(http.StatusForbidden, errPasswordChangeRequired)
	}
	if body.Name != nil {
		name, err := validUserName(*body.Name)
		if err != nil {
			return err
		}
		body.Name = &name
	}
	if body.Theme != nil && *body.Theme != "system" && *body.Theme != "light" && *body.Theme != "dark" {
		return badRequest("theme must be system, light or dark")
	}
	if body.CardsTable != nil && *body.CardsTable != "standard" && *body.CardsTable != "compact" {
		return badRequest("cards_table must be standard or compact")
	}
	if err := checkOptionalColor("avatar_color", body.AvatarColor); err != nil {
		return err
	}
	if body.ColorTheme != nil {
		colorTheme, err := normalizeColorTheme(*body.ColorTheme)
		if err != nil {
			return err
		}
		body.ColorTheme = &colorTheme
	}

	var newHash *string
	if body.Password != nil {
		if err := checkPassword(*body.Password); err != nil {
			return err
		}
		if err := s.takePasswordCheck(me.ID); err != nil {
			return err
		}
		// Held until the handler ends: the transaction below compares the passwords too.
		release, err := s.acquireHashSlot(r.Context())
		if err != nil {
			return err
		}
		defer release()
		hash, err := bcrypt.GenerateFromPassword([]byte(*body.Password), s.passwordCost)
		if err != nil {
			return err
		}
		hashString := string(hash)
		newHash = &hashString
	}

	var updated *user
	ctx := r.Context()
	if newHash != nil {
		ctx = withSessionWrite(ctx)
	}
	err := s.inTxPlanned(ctx, txPlan{Users: rowLocks{me.ID: lockNoKeyUpdate}}, func(tx pgx.Tx) error {
		if newHash != nil {
			if err := s.checkPasswordChange(r, tx, me, body.CurrentPassword, *body.Password); err != nil {
				return err
			}
		}
		var err error
		updated, err = scanUser(tx.QueryRow(r.Context(),
			`UPDATE users SET name = coalesce($2, name), theme = coalesce($3, theme),
			        avatar_color = coalesce($4, avatar_color), password_hash = coalesce($5, password_hash),
			        must_change_password = must_change_password AND $5::text IS NULL,
			        color_theme = coalesce($6, color_theme), use_board_themes = coalesce($7, use_board_themes),
			        show_board_backgrounds = coalesce($8, show_board_backgrounds), show_link_previews = coalesce($9, show_link_previews),
			        cards_table = coalesce($10, cards_table)
			 WHERE id = $1 RETURNING `+userColumns,
			me.ID, body.Name, body.Theme, body.AvatarColor, newHash, body.ColorTheme, body.UseBoardThemes, body.ShowBoardBackgrounds,
			body.ShowLinkPreviews, body.CardsTable))
		if err != nil {
			return err
		}
		// The row says only the local admin right; the session's own is what the page shows.
		updated.IsAdmin, updated.IsAdminViaSSO = me.IsAdmin, me.IsAdminViaSSO
		if newHash == nil {
			return nil
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM password_resets WHERE user_id = $1`, me.ID); err != nil {
			return err
		}
		// A changed password logs out every other device; the current session stays.
		secret, ok := sessionSecretOf(r)
		if !ok {
			return errUnauthorized
		}
		if _, err := endOtherSessions(r.Context(), tx, me.ID, secret); err != nil {
			return err
		}
		// The password just changed, so the window of the old one ends.
		if _, err = tx.Exec(r.Context(), `UPDATE sessions SET sudo_until = NULL WHERE `+secretMatches("$1"), hashToken(secret)); err != nil {
			return err
		}
		return recordAudit(r.Context(), tx, auditEntry{
			Kind: auditPasswordChanged, TargetType: auditTargetUser, TargetID: me.ID,
			Details: map[string]any{"other_sessions_revoked": true},
		})
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, updated)
	return nil
}

// endedOthers is what endOtherSessions took away, for the audit entry of the caller.
type endedOthers struct {
	sessions, pushSubscriptions int64
}

// endOtherSessions deletes every session of the user but the one the cookie value belongs to, and
// the push subscriptions with them: the browser that changed the password gets its own back with
// its next PUT, the other devices cannot. Their open event streams end after the commit. The
// caller holds the user's lock.
func endOtherSessions(ctx context.Context, tx pgx.Tx, userID, cookieValue string) (endedOthers, error) {
	var ended endedOthers
	keepHash := hashToken(cookieValue)
	var keepSessionID string
	err := tx.QueryRow(ctx, `SELECT id FROM sessions WHERE user_id = $1 AND `+secretMatches("$2"), userID, keepHash).Scan(&keepSessionID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return ended, err
	}
	// Locked in id order, like every statement that ends sessions.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM sessions WHERE user_id = $1 AND NOT `+secretMatches("$2")+` ORDER BY id FOR UPDATE`, userID, keepHash); err != nil {
		return ended, err
	}
	// Counted before the sessions go: the ones bound to them go with them.
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM push_subscriptions WHERE user_id = $1`, userID).Scan(&ended.pushSubscriptions); err != nil {
		return ended, err
	}
	deleted, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1 AND NOT `+secretMatches("$2"), userID, keepHash)
	if err != nil {
		return ended, err
	}
	ended.sessions = deleted.RowsAffected()
	if err := dropPushSubscriptions(ctx, tx, userID); err != nil {
		return ended, err
	}
	if err := deleteLoginChallenges(ctx, tx, userID); err != nil {
		return ended, err
	}
	return ended, notifyUser(ctx, tx, userEvent{Type: eventOtherSessionsEnded, UserID: userID, KeepSessionID: keepSessionID})
}

// checkPasswordChange runs inside the update's transaction with the user row locked, so an admin's
// password reset or deactivation cannot slip in between the checks and the update. The session
// must still exist: the reset deletes it.
func (s *Server) checkPasswordChange(r *http.Request, tx pgx.Tx, me *user, currentPassword, newPassword string) error {
	userID := me.ID
	var currentHash string
	err := tx.QueryRow(r.Context(), `SELECT password_hash FROM users WHERE id = $1 AND NOT deactivated`,
		userID).Scan(&currentHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return errUnauthorized
	}
	if err != nil {
		return err
	}
	hasLiveSession, err := hasSession(r, tx, userID)
	if err != nil {
		return err
	}
	if !hasLiveSession {
		return errUnauthorized
	}
	if currentHash == noPasswordHash {
		// An account that signs in through a provider has no password to confirm. Its first
		// password needs a fresh sign-in at the provider (sudo mode) instead: the session alone
		// must not be enough to turn a stolen cookie into a lasting password login.
		if err := requireSudoTx(r, tx, me); err != nil {
			return err
		}
	} else if bcrypt.CompareHashAndPassword([]byte(currentHash), []byte(currentPassword)) != nil {
		return newError(http.StatusForbidden, "current password is wrong")
	}
	if bcrypt.CompareHashAndPassword([]byte(currentHash), []byte(newPassword)) == nil {
		return badRequest("the new password must differ from the current one")
	}
	return nil
}

// passwordChecksPerUserPerHour caps, per account, the requests that verify the current password
// (the password change, sudo mode), so that a stolen session cannot guess it.
const passwordChecksPerUserPerHour = 10

var errTooManyPasswordChecks = newError(http.StatusTooManyRequests, "too many password attempts, try again later")

// takePasswordCheck counts one verification of the current password against the account's limit.
func (s *Server) takePasswordCheck(userID string) error {
	if !s.passwordChecks.allow(userID, 1) {
		return errTooManyPasswordChecks
	}
	return nil
}

// userSearchResult is a user as found by the search; a bot also names its owner, so that bots
// with the same name can be told apart before somebody adds the wrong one.
type userSearchResult struct {
	user
	BotOwner     string `json:"bot_owner" doc:"For a bot, whose it is: the owner's name and email, the name of one of your teams, or \"a team\"."`
	BotOwnerKind string `json:"bot_owner_kind" enum:",you,person,your_team,team" doc:"For a bot, the kind of owner as it concerns the caller."`
	// Bot is set for a bot: whose it is, to show it with its owner's avatar.
	Bot *botBadge `json:"bot"`
}

func (s *Server) searchUsers(w http.ResponseWriter, r *http.Request, _ *user) error {
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	found := []userSearchResult{}
	if query != "" {
		rows, err := s.db.Query(r.Context(),
			`SELECT `+userColumns+`, `+botOwnerColumns("users.", "$3::uuid", true)+` FROM users
			 WHERE NOT deactivated AND (name ILIKE '%' || $1 || '%' OR email ILIKE '%' || $1 || '%')
			 ORDER BY lower(name) LIMIT $2`, escapeLike(query), userSearchLimit, viewerOf(r.Context()))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var u userSearchResult
			err := rows.Scan(append(u.scanTargets(), &u.BotOwnerKind, &u.BotOwner)...)
			if err != nil {
				return err
			}
			found = append(found, u)
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	err := attachBotBadges(r.Context(), s.db, viewerOf(r.Context()), found, func(u *userSearchResult) (string, **botBadge) {
		return u.ID, &u.Bot
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, found)
	return nil
}
