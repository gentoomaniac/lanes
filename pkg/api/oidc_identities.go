package api

import (
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

// identity is a linked external account, as the profile shows it.
type identity struct {
	Provider string    `json:"provider"`
	Name     string    `json:"name" doc:"The provider's name on the login button."`
	Email    string    `json:"email" doc:"The email the provider gave at the last login."`
	LinkedAt time.Time `json:"linked_at"`
	// IsCurrent is false for an account linked at an issuer Lanes no longer uses: it cannot log in.
	IsCurrent bool `json:"is_current"`
	// CanConfirmIdentity is false for GitHub, which cannot prove a recent sign-in, so it never opens sudo mode.
	CanConfirmIdentity bool `json:"can_confirm_identity"`
}

type identitiesResponse struct {
	Identities []identity `json:"identities"`
	// HasPassword is false for an account that only signs in through a provider; such an account
	// cannot unlink its last identity.
	HasPassword bool `json:"has_password"`
}

func (s *Server) listIdentities(w http.ResponseWriter, r *http.Request, me *user) error {
	response := identitiesResponse{Identities: []identity{}}
	err := s.db.QueryRow(r.Context(), `SELECT `+hasPasswordSQL+` FROM users WHERE id = $1`, me.ID).Scan(&response.HasPassword)
	if err != nil {
		return err
	}
	rows, err := s.db.Query(r.Context(), `SELECT provider, issuer, email, created_at FROM external_identities WHERE user_id = $1 ORDER BY created_at`, me.ID)
	if err != nil {
		return err
	}
	type linkedIdentity struct {
		identity
		issuer string
	}
	linked, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (linkedIdentity, error) {
		var l linkedIdentity
		err := row.Scan(&l.Provider, &l.issuer, &l.Email, &l.LinkedAt)
		return l, err
	})
	if err != nil {
		return err
	}
	providers := map[string]providerSettings{}
	for _, l := range linked {
		if err := s.describeIdentity(r.Context(), providers, &l.identity, l.issuer); err != nil {
			return err
		}
		response.Identities = append(response.Identities, l.identity)
	}
	writeJSON(w, http.StatusOK, response)
	return nil
}

// unlinkIdentity removes the linked accounts of the provider, those of earlier issuers too: they
// log nobody in any more, and the person asked to be rid of the provider. It is refused when the
// person could then no longer log in.
func (s *Server) unlinkIdentity(w http.ResponseWriter, r *http.Request, me *user) error {
	provider := r.PathValue("provider")
	err := s.inTxPlanned(r.Context(), txPlan{Users: rowLocks{me.ID: lockNoKeyUpdate}}, func(tx pgx.Tx) error {
		var hasPassword bool
		if err := tx.QueryRow(r.Context(), `SELECT `+hasPasswordSQL+` FROM users WHERE id = $1`, me.ID).Scan(&hasPassword); err != nil {
			return err
		}
		if !hasPassword {
			return newError(http.StatusConflict, "set a password first, or you could not log in any more")
		}
		tag, err := tx.Exec(r.Context(), `DELETE FROM external_identities WHERE user_id = $1 AND provider = $2`, me.ID, provider)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errNotFound
		}
		return recordAudit(r.Context(), tx, auditEntry{
			Kind: auditIdentityUnlinked, TargetType: auditTargetUser, TargetID: me.ID,
			Details: map[string]any{"provider": provider},
		})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
