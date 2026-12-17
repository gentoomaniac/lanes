package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/lanes/pkg/config"
	"github.com/gentoomaniac/lanes/pkg/mail"
	"github.com/gentoomaniac/lanes/pkg/mail/templates"
)

const (
	defaultInviteHours = 7 * 24
	maxInviteHours     = 365 * 24
	defaultInviteUses  = 1
	maxInviteUses      = 1000
	inviteListLimit    = 200
	maxInviteEmails    = 20
)

// invite is a link that lets people register in the mode "invite". Token is only set in the
// response that creates it: the database keeps just its hash.
type invite struct {
	ID            string    `json:"id"`
	Token         string    `json:"token,omitempty" doc:"Only in the response that creates the invite."`
	TeamID        *string   `json:"team_id"`
	TeamName      *string   `json:"team_name"`
	CreatedByName *string   `json:"created_by_name"`
	CreatedAt     time.Time `json:"created_at"`
	ExpiresAt     time.Time `json:"expires_at"`
	MaxUses       int       `json:"max_uses"`
	Uses          int       `json:"uses"`
	// Status is active, expired, used (all uses taken) or revoked.
	Status string `json:"status" enum:"active,expired,used,revoked"`
}

const inviteSelect = `
	SELECT i.id, i.team_id, t.name, u.name, i.created_at, i.expires_at, i.max_uses, i.uses,
	       CASE WHEN i.revoked_at IS NOT NULL THEN 'revoked'
	            WHEN i.expires_at <= now() THEN 'expired'
	            WHEN i.uses >= i.max_uses THEN 'used'
	            ELSE 'active' END
	FROM invites i
	LEFT JOIN teams t ON t.id = i.team_id
	LEFT JOIN users u ON u.id = i.created_by`

// createdInvite is the response of creating an invite: the invite with its token, and which of
// the requested emails went out. Failures are only named by address; the reason is logged.
type createdInvite struct {
	invite
	Mailed     []string `json:"mailed,omitempty"`
	MailFailed []string `json:"mail_failed,omitempty"`
}

func scanInvite(row pgx.CollectableRow) (invite, error) {
	var inv invite
	err := row.Scan(&inv.ID, &inv.TeamID, &inv.TeamName, &inv.CreatedByName, &inv.CreatedAt,
		&inv.ExpiresAt, &inv.MaxUses, &inv.Uses, &inv.Status)
	return inv, err
}

func (s *Server) registerInviteRoutes() {
	s.routeAuthed("POST /api/invites", s.createInvite)
	s.routeAuthed("GET /api/invites", s.listInvites)
	s.routeAuthed("DELETE /api/invites/{id}", s.revokeInvite)
	s.routeOpen("GET /api/invites/{token}", s.getInviteInfo)
}

// requireInviteManager allows instance admins for every invite and team admins for the invites
// of their team. Invites for the whole instance (no team) are for instance admins only. An admin
// whose right a group gave is no team admin by that when creating: an invite into a team gives
// lasting access to its boards, which the end of the group would not take back. Listing and
// revoking invites, which only take away, stay theirs (isCreating false).
func (s *Server) requireInviteManager(ctx context.Context, me *user, teamID *string, isCreating bool) error {
	switch {
	case teamID == nil:
		return requireInstanceAdmin(me)
	case me.IsAdmin && !(me.IsAdminViaSSO && isCreating):
		var exists bool
		if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM teams WHERE id = $1)`, *teamID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return errNotFound
		}
		return nil
	default:
		_, err := s.requireTeamRole(ctx, me, *teamID, teamRoleAdmin)
		return err
	}
}

// inviteManagerPlan locks the team of an invite for a manager who is not an instance admin, which
// requireInviteManagerTx needs for the role check.
func inviteManagerPlan(me *user, teamID *string, isCreating bool) txPlan {
	if teamID == nil || (me.IsAdmin && !(me.IsAdminViaSSO && isCreating)) {
		return txPlan{}
	}
	return txPlan{Teams: rowLocks{*teamID: lockUpdate}}
}

// requireInviteManagerTx repeats the check of requireInviteManager inside the write's
// transaction: the instance admin rights, or the role of team admin under the team lock of
// inviteManagerPlan.
func (s *Server) requireInviteManagerTx(r *http.Request, tx pgx.Tx, me *user, teamID *string, isCreating bool) error {
	if teamID == nil || (me.IsAdmin && !(me.IsAdminViaSSO && isCreating)) {
		return s.requireActiveAdminTx(r, tx, me)
	}
	_, err := requireTeamRoleIn(r.Context(), tx, me, *teamID, teamRoleAdmin)
	return err
}

type createInviteRequest struct {
	TeamID         *string `json:"team_id"`
	ExpiresInHours *int    `json:"expires_in_hours"`
	MaxUses        *int    `json:"max_uses"`
	// Emails get the link by mail; needs email to be set up.
	Emails []string `json:"emails"`
}

func (s *Server) createInvite(w http.ResponseWriter, r *http.Request, me *user) error {
	var body createInviteRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	if body.TeamID != nil {
		teamID, err := parseID(*body.TeamID)
		if err != nil {
			return err
		}
		body.TeamID = &teamID
	}
	hours, uses := defaultInviteHours, defaultInviteUses
	if body.ExpiresInHours != nil {
		hours = *body.ExpiresInHours
	}
	if body.MaxUses != nil {
		uses = *body.MaxUses
	}
	if hours < 1 || hours > maxInviteHours {
		return badRequest("expires_in_hours must be between 1 and 8760")
	}
	if uses < 1 || uses > maxInviteUses {
		return badRequest("max_uses must be between 1 and 1000")
	}
	emails, err := cleanInviteEmails(body.Emails)
	if err != nil {
		return err
	}
	if err := s.requireInviteManager(r.Context(), me, body.TeamID, true); err != nil {
		return err
	}
	var inviteMailer *mailer
	if len(emails) > 0 {
		if inviteMailer, err = s.requireMailer(r.Context()); err != nil {
			return err
		}
		if !s.mailLimit.allow(me.ID, len(emails)) {
			return errTooManyMails
		}
	}

	token, err := newToken()
	if err != nil {
		return err
	}
	var id string
	err = s.inTxPlanned(r.Context(), inviteManagerPlan(me, body.TeamID, true), func(tx pgx.Tx) error {
		if err := s.requireInviteManagerTx(r, tx, me, body.TeamID, true); err != nil {
			return err
		}
		err := tx.QueryRow(r.Context(),
			`INSERT INTO invites (token_hash, team_id, created_by, expires_at, max_uses)
			 VALUES ($1, $2, $3, now() + make_interval(hours => $4), $5) RETURNING id`,
			hashToken(token), body.TeamID, me.ID, hours, uses).Scan(&id)
		if err != nil {
			return err
		}
		// The addresses the link is mailed to are not kept, only how many.
		return recordAudit(r.Context(), tx, auditEntry{
			Kind: auditInviteCreated, TargetType: auditTargetInvite, TargetID: id,
			Details: map[string]any{"team_id": body.TeamID, "expires_in_hours": hours, "max_uses": uses, "emails": len(emails)},
		})
	})
	if err != nil {
		return err
	}
	created, err := s.loadInvite(r.Context(), id)
	if err != nil {
		return err
	}
	created.Token = token
	response := createdInvite{invite: created}
	if len(emails) > 0 {
		response.Mailed, response.MailFailed = s.mailInvite(r.Context(), inviteMailer, me, created, emails)
	}
	writeJSON(w, http.StatusCreated, response)
	return nil
}

// cleanInviteEmails validates the addresses an invite is mailed to and drops duplicates.
func cleanInviteEmails(raw []string) ([]string, error) {
	if len(raw) > maxInviteEmails {
		return nil, badRequest(fmt.Sprintf("an invite can be mailed to at most %d addresses", maxInviteEmails))
	}
	var emails []string
	seen := map[string]bool{}
	for _, email := range raw {
		email, err := mail.ValidateAddress(email)
		if err != nil {
			return nil, badRequest(err.Error())
		}
		if !seen[strings.ToLower(email)] {
			seen[strings.ToLower(email)] = true
			emails = append(emails, email)
		}
	}
	return emails, nil
}

// mailInvite sends the link to each address, after the invite is committed. It returns who got
// the mail and who did not.
func (s *Server) mailInvite(ctx context.Context, m *mailer, sender *user, inv invite, emails []string) (mailed, failed []string) {
	ctx, cancel := context.WithTimeout(ctx, mailSendTimeout)
	defer cancel()
	link := m.link("/register?invite=" + url.QueryEscape(inv.Token))
	teamName := ""
	if inv.TeamName != nil {
		teamName = *inv.TeamName
	}
	msg, err := templates.Invite(m.site(), sender.Name, teamName, link, inv.ExpiresAt)
	if err != nil {
		log.Error().Err(err).Str("invite", inv.ID).Msg("render the invite mail")
		return nil, emails
	}
	for _, email := range emails {
		msg.To = email
		if err := m.Send(ctx, msg); err != nil {
			log.Warn().Err(err).Str("invite", inv.ID).Msg("invite mail failed")
			failed = append(failed, email)
			continue
		}
		mailed = append(mailed, email)
	}
	return mailed, failed
}

func (s *Server) loadInvite(ctx context.Context, id string) (invite, error) {
	rows, err := s.db.Query(ctx, inviteSelect+` WHERE i.id = $1`, id)
	if err != nil {
		return invite{}, err
	}
	return pgx.CollectExactlyOneRow(rows, scanInvite)
}

// listInvites lists the invites of one team (?team_id=, for team admins) or, for instance
// admins without the filter, all invites, newest first.
func (s *Server) listInvites(w http.ResponseWriter, r *http.Request, me *user) error {
	var teamID *string
	if raw := r.URL.Query().Get("team_id"); raw != "" {
		parsed, err := parseID(raw)
		if err != nil {
			return err
		}
		teamID = &parsed
	} else if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	if teamID != nil {
		if err := s.requireInviteManager(r.Context(), me, teamID, false); err != nil {
			return err
		}
	}
	rows, err := s.db.Query(r.Context(),
		inviteSelect+` WHERE $1::uuid IS NULL OR i.team_id = $1 ORDER BY i.created_at DESC LIMIT $2`,
		teamID, inviteListLimit)
	if err != nil {
		return err
	}
	invites, err := pgx.CollectRows(rows, scanInvite)
	if err != nil {
		return err
	}
	if invites == nil {
		invites = []invite{}
	}
	writeJSON(w, http.StatusOK, invites)
	return nil
}

// revokeInvite makes the link unusable; the row stays, so the list keeps showing what happened.
func (s *Server) revokeInvite(w http.ResponseWriter, r *http.Request, me *user) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var teamID *string
	if err := s.db.QueryRow(r.Context(), `SELECT team_id FROM invites WHERE id = $1`, id).Scan(&teamID); err != nil {
		return err
	}
	if err := s.requireInviteManager(r.Context(), me, teamID, false); err != nil {
		return err
	}
	err = s.inTxPlanned(r.Context(), inviteManagerPlan(me, teamID, false), func(tx pgx.Tx) error {
		if err := s.requireInviteManagerTx(r, tx, me, teamID, false); err != nil {
			return err
		}
		tag, err := tx.Exec(r.Context(), `UPDATE invites SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL`, id)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return recordAudit(r.Context(), tx, auditEntry{
			Kind: auditInviteRevoked, TargetType: auditTargetInvite, TargetID: id,
			Details: map[string]any{"team_id": teamID},
		})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type inviteInfo struct {
	Valid    bool    `json:"valid"`
	TeamName *string `json:"team_name"`
}

// getInviteInfo is public: the register page shows where the link leads before the visitor
// signs up. Unknown, expired, used and revoked links all answer {"valid": false}.
func (s *Server) getInviteInfo(w http.ResponseWriter, r *http.Request, _ *user) error {
	var info inviteInfo
	err := s.db.QueryRow(r.Context(),
		`SELECT t.name FROM invites i LEFT JOIN teams t ON t.id = i.team_id
		 WHERE i.token_hash = $1 AND i.revoked_at IS NULL AND i.expires_at > now() AND i.uses < i.max_uses`,
		hashToken(r.PathValue("token"))).Scan(&info.TeamName)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	info.Valid = err == nil
	writeJSON(w, http.StatusOK, info)
	return nil
}

// inviteHash is what the database stores of an invite link's token; nil for no token.
func inviteHash(token string) []byte {
	if token == "" {
		return nil
	}
	return hashToken(token)
}

// signupPlan is the lock plan of a sign-up that may bring an invite: the team of the invite is
// locked first, before the new account is added to it (lock order team, then invite, like
// revoking an invite). The invite is read here without a lock only to find its team and is
// checked again under the lock by claimInvite.
func (s *Server) signupPlan(ctx context.Context, tokenHash []byte) (txPlan, error) {
	if tokenHash == nil {
		return txPlan{}, nil
	}
	var teamID *string
	err := s.db.QueryRow(ctx, `SELECT team_id FROM invites WHERE token_hash = $1`, tokenHash).Scan(&teamID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return txPlan{}, err
	}
	if teamID == nil {
		return txPlan{}, nil
	}
	return txPlan{Teams: rowLocks{*teamID: lockShare}}, nil
}

// claimInvite decides whether a sign-up is allowed in the registration mode and takes one use of
// the invite the visitor brings, if any, and records it in the audit log. It returns the
// invite, whose ID is empty for none. Callers run it in the sign-up transaction, so a failed
// sign-up gives the use back. tokenHash is inviteHash of the link's token, nil for none.
func claimInvite(ctx context.Context, tx pgx.Tx, mode string, tokenHash []byte) (claimed claimedInvite, err error) {
	switch {
	case mode == config.RegistrationAdmin:
		return claimedInvite{}, errRegistrationClosed
	case tokenHash == nil && mode == config.RegistrationInvite:
		return claimedInvite{}, newError(http.StatusForbidden, "registration needs an invite link")
	case tokenHash == nil:
		return claimedInvite{}, nil
	}
	// The team of the invite is locked by the plan of the transaction (see signupPlan), and the
	// invite checked by the update below, under that lock.
	errInvalid := newError(http.StatusForbidden, "this invite link is invalid, expired or used up")
	err = tx.QueryRow(ctx,
		`UPDATE invites SET uses = uses + 1
		 WHERE token_hash = $1 AND revoked_at IS NULL AND expires_at > now() AND uses < max_uses
		 RETURNING id, team_id`, tokenHash).Scan(&claimed.ID, &claimed.TeamID)
	if errors.Is(err, pgx.ErrNoRows) {
		return claimedInvite{}, errInvalid
	}
	if err != nil {
		return claimedInvite{}, err
	}
	err = recordAudit(ctx, tx, auditEntry{
		Kind: auditInviteClaimed, TargetType: auditTargetInvite, TargetID: claimed.ID,
		Details: map[string]any{"team_id": claimed.TeamID},
	})
	return claimed, err
}

// claimedInvite is the invite a sign-up used: ID is empty when it used none, TeamID is the team
// the invite adds the new account to, nil for none.
type claimedInvite struct {
	ID     string
	TeamID *string
}
