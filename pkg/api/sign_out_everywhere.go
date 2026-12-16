package api

import (
	"context"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/lanes/pkg/mail/templates"
)

// signOutMailsPerUserPerHour limits the notification mail, not the sign-out.
const signOutMailsPerUserPerHour = 3

func (s *Server) registerSignOutEverywhereRoutes() {
	s.routeAuthed("POST /api/me/sign-out-everywhere", s.signOutEverywhere)
}

type signOutEverywhereRequest struct {
	// UnlinkProviders also removes the linked Google, GitHub and single sign-on logins.
	UnlinkProviders bool `json:"unlink_providers"`
}

// signOutEverywhere is the button for a suspected breach: it ends every session of the user,
// this one included, their API tokens, the tokens of their personal bots and the invite links
// they made, which is what a password reset does apart from the password and, unless asked, the
// linked logins. It needs the password confirmed (sudo mode), so a stolen session cannot lock
// the owner out.
func (s *Server) signOutEverywhere(w http.ResponseWriter, r *http.Request, me *user) error {
	var body signOutEverywhereRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	var email, name string
	// The session of this request is deleted below, so it is locked for writing from the start.
	err := s.inTxPlanned(withSessionWrite(r.Context()), txPlan{Users: rowLocks{me.ID: lockNoKeyUpdate}}, func(tx pgx.Tx) error {
		if err := requireSudoTx(r, tx, me); err != nil {
			return err
		}
		var hasPassword bool
		err := tx.QueryRow(r.Context(), `SELECT password_hash <> $2, email, name FROM users WHERE id = $1`, me.ID, noPasswordHash).Scan(&hasPassword, &email, &name)
		if err != nil {
			return err
		}
		details := map[string]any{"tokens_revoked": true, "bot_tokens_revoked": true}
		if body.UnlinkProviders {
			if !hasPassword {
				return newError(http.StatusConflict, "set a password first, or you could not log in any more")
			}
			unlinked, err := tx.Query(r.Context(), `DELETE FROM external_identities WHERE user_id = $1 RETURNING provider`, me.ID)
			if err != nil {
				return err
			}
			details["identities_unlinked"], err = pgx.CollectRows(unlinked, pgx.RowTo[string])
			if err != nil {
				return err
			}
		}
		sessions, err := tx.Exec(r.Context(), `DELETE FROM sessions WHERE user_id = $1`, me.ID)
		if err != nil {
			return err
		}
		details["sessions_ended"] = sessions.RowsAffected()
		if err := revokeAPITokens(r.Context(), tx, me.ID); err != nil {
			return err
		}
		if err := revokeBotTokensOf(r.Context(), tx, me.ID); err != nil {
			return err
		}
		invites, err := tx.Exec(r.Context(), `UPDATE invites SET revoked_at = now() WHERE created_by = $1 AND revoked_at IS NULL`, me.ID)
		if err != nil {
			return err
		}
		details["invites_revoked"] = invites.RowsAffected()
		// A reset link issued earlier would let whoever holds it set a new password: a redemption
		// rechecks its token under the user lock, so it fails once this commits. Links mailed
		// afterwards are the way back in.
		if _, err := tx.Exec(r.Context(), `DELETE FROM password_resets WHERE user_id = $1`, me.ID); err != nil {
			return err
		}
		if err := recordAudit(r.Context(), tx, auditEntry{Kind: auditSignedOutEverywhere, TargetType: auditTargetUser, TargetID: me.ID, Details: details}); err != nil {
			return err
		}
		return notifyUserRevoked(r.Context(), tx, me.ID)
	})
	if err != nil {
		return err
	}
	// Sudo mode can be opened again and again through a provider login, so the mail is limited;
	// the sign-out itself never is.
	if s.signOutMails.allow(me.ID, 1) {
		s.workers.start("sign out everywhere mail", func() { s.mailSignedOutEverywhere(email, name, body.UnlinkProviders) })
	}
	s.setSessionCookie(w, "", time.Unix(0, 0))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// mailSignedOutEverywhere tells the owner of the address what happened, so that a sign-out they
// did not make is noticed. It does nothing while mail is off, and a failure is only logged: the
// sign-out stands.
func (s *Server) mailSignedOutEverywhere(email, name string, unlinkedProviders bool) {
	ctx, cancel := context.WithTimeout(s.ctx, mailSendTimeout)
	defer cancel()
	m, err := s.loadMailer(ctx)
	if err != nil {
		log.Error().Err(err).Msg("load the mail settings for the sign-out mail")
		return
	}
	if m == nil {
		return
	}
	msg, err := templates.SignedOutEverywhere(m.site(), name, unlinkedProviders, m.link("/login"))
	if err == nil {
		msg.To = email
		err = m.Send(ctx, msg)
	}
	if err != nil {
		log.Warn().Err(err).Msg("sign-out mail failed")
	}
}
