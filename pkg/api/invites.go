package api

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/lanes/pkg/config"
	"github.com/gentoomaniac/lanes/pkg/mail"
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
// of their team. Invites for the whole instance (no team) are for instance admins only.
func (s *Server) requireInviteManager(ctx context.Context, me *user, teamID *string) error {
	switch {
	case teamID == nil:
		return requireInstanceAdmin(me)
	case me.IsAdmin:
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

// requireInviteManagerTx repeats the check of requireInviteManager inside the write's
// transaction: the instance admin rights, or the role of team admin under the team lock.
func requireInviteManagerTx(r *http.Request, tx pgx.Tx, me *user, teamID *string) error {
	if teamID == nil || me.IsAdmin {
		return requireActiveAdminTx(r, tx, me)
	}
	_, err := lockTeamAsRole(r.Context(), tx, me, *teamID, teamRoleAdmin)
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
	if err := s.requireInviteManager(r.Context(), me, body.TeamID); err != nil {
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
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		if err := requireInviteManagerTx(r, tx, me, body.TeamID); err != nil {
			return err
		}
		return tx.QueryRow(r.Context(),
			`INSERT INTO invites (token_hash, team_id, created_by, expires_at, max_uses)
			 VALUES ($1, $2, $3, now() + make_interval(hours => $4), $5) RETURNING id`,
			hashToken(token), body.TeamID, me.ID, hours, uses).Scan(&id)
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
	where := "Lanes"
	if inv.TeamName != nil {
		where = "the team " + *inv.TeamName + " on Lanes"
	}
	text := fmt.Sprintf("%s invited you to join %s.\n\nCreate your account here:\n%s\n\nThe link works until %s.\n",
		sender.Name, where, link, inv.ExpiresAt.UTC().Format("2006-01-02 15:04 MST"))
	htmlBody := fmt.Sprintf(`<p>%s invited you to join %s.</p><p><a href="%s">Create your account</a></p><p>The link works until %s.</p>`,
		html.EscapeString(sender.Name), html.EscapeString(where), html.EscapeString(link), inv.ExpiresAt.UTC().Format("2006-01-02 15:04 MST"))
	for _, email := range emails {
		err := m.Send(ctx, mail.Message{To: email, Subject: sender.Name + " invited you to Lanes", Text: text, HTML: htmlBody})
		if err != nil {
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
		if err := s.requireInviteManager(r.Context(), me, teamID); err != nil {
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
	if err := s.requireInviteManager(r.Context(), me, teamID); err != nil {
		return err
	}
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		if err := requireInviteManagerTx(r, tx, me, teamID); err != nil {
			return err
		}
		_, err := tx.Exec(r.Context(), `UPDATE invites SET revoked_at = coalesce(revoked_at, now()) WHERE id = $1`, id)
		return err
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

// claimInvite decides whether a sign-up is allowed in the registration mode and takes one use of
// the invite the visitor brings, if any. It returns the invite's team, nil for none. Callers
// run it in the sign-up transaction, so a failed sign-up gives the use back.
func claimInvite(ctx context.Context, tx pgx.Tx, mode, token string) (teamID *string, err error) {
	switch {
	case mode == config.RegistrationAdmin:
		return nil, errRegistrationClosed
	case token == "" && mode == config.RegistrationInvite:
		return nil, newError(http.StatusForbidden, "registration needs an invite link")
	case token == "":
		return nil, nil
	}
	// Lock order is team, then invite, like revoking an invite (the membership row written
	// after this needs the team too). The invite is read first only to find its team and checked
	// again by the update below, under the locks.
	errInvalid := newError(http.StatusForbidden, "this invite link is invalid, expired or used up")
	err = tx.QueryRow(ctx, `SELECT team_id FROM invites WHERE token_hash = $1`, hashToken(token)).Scan(&teamID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errInvalid
	}
	if err != nil {
		return nil, err
	}
	if teamID != nil {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM teams WHERE id = $1 FOR SHARE`, *teamID); err != nil {
			return nil, err
		}
	}
	err = tx.QueryRow(ctx,
		`UPDATE invites SET uses = uses + 1
		 WHERE token_hash = $1 AND revoked_at IS NULL AND expires_at > now() AND uses < max_uses
		 RETURNING team_id`, hashToken(token)).Scan(&teamID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errInvalid
	}
	return teamID, err
}
