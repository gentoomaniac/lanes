package api

import (
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

// The session list of the person, see "Sessions: manage your devices" in docs/design.md. Every
// statement is keyed by the user of the request, never by an id of the path or body.

func (s *Server) registerSessionRoutes() {
	s.routeAuthed("GET /api/me/sessions", s.listSessions)
	s.routeAuthed("DELETE /api/me/sessions/{id}", s.endOneSession)
	s.routeAuthed("POST /api/me/sessions/sign-out-others", s.signOutOtherSessions)
}

// sessionInfo is a live session as its owner sees it. The id is not a credential: the secret is
// the hash of the cookie and is never returned.
type sessionInfo struct {
	ID         string     `json:"id"`
	Device     string     `json:"device" doc:"Browser and system, such as Firefox on Linux; empty for a session from before it was recorded."`
	CreatedIP  string     `json:"created_ip" doc:"The client address of the sign-in."`
	LastIP     string     `json:"last_ip" doc:"The client address of the request that last updated last_used_at; empty until then."`
	AuthMethod string     `json:"auth_method" doc:"password, or the id of the provider (google, github, oidc); empty for a session from before it was recorded."`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at" doc:"Precise to about 5 minutes; null until the session was used after signing in."`
	ExpiresAt  time.Time  `json:"expires_at"`
	Current    bool       `json:"current" doc:"Whether this is the session of the request."`
}

type sessionsPage struct {
	Sessions   []sessionInfo `json:"sessions"`
	NextCursor *string       `json:"next_cursor" doc:"Pass as cursor for the next page; null on the last page."`
}

const (
	defaultSessionsPage = 50
	maxSessionsPage     = 100
)

// listSessions shows the caller's live sessions, the most recently used first. It needs no sudo
// mode: the list holds no secret, and a password prompt on every visit of the page is not worth
// what a stolen session learns from it.
func (s *Server) listSessions(w http.ResponseWriter, r *http.Request, me *user) error {
	limit, err := pageLimit(r, defaultSessionsPage, maxSessionsPage)
	if err != nil {
		return err
	}
	secret, ok := sessionSecretOf(r)
	if !ok {
		return errUnauthorized
	}
	var afterAt *time.Time
	var afterID *string
	if cursor := r.URL.Query().Get("cursor"); cursor != "" {
		at, id, err := parseTimeCursor(cursor)
		if err != nil {
			return err
		}
		if id, err = parseID(id); err != nil {
			return errBadCursor
		}
		afterAt, afterID = &at, &id
	}
	rows, err := s.db.Query(r.Context(),
		`SELECT id, device, created_ip, last_ip, auth_method, created_at, last_used_at, expires_at, `+secretMatches("$2")+`
		 FROM sessions
		 WHERE user_id = $1 AND expires_at > now()
		   AND ($3::timestamptz IS NULL OR (coalesce(last_used_at, created_at), id) < ($3, $4::uuid))
		 ORDER BY coalesce(last_used_at, created_at) DESC, id DESC LIMIT $5`,
		me.ID, hashToken(secret), afterAt, afterID, limit+1)
	if err != nil {
		return err
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[sessionInfo])
	if err != nil {
		return err
	}
	page := sessionsPage{Sessions: found}
	if len(found) > limit {
		page.Sessions = found[:limit]
		last := page.Sessions[limit-1]
		at := last.CreatedAt
		if last.LastUsedAt != nil {
			at = *last.LastUsedAt
		}
		next := formatTimeCursor(at, last.ID)
		page.NextCursor = &next
	}
	if page.Sessions == nil {
		page.Sessions = []sessionInfo{}
	}
	writeJSON(w, http.StatusOK, page)
	return nil
}

// endOneSession ends another session of the caller and the push subscriptions made from it.
// also_push names older subscriptions that have no session and so cannot be told apart from the
// ending one. A malformed id, an unknown one and another person's answer alike (404). The
// current session has Log out: it also clears the cookie and the push state of the browser.
func (s *Server) endOneSession(w http.ResponseWriter, r *http.Request, me *user) error {
	sessionID, err := pathID(r, "id")
	if err != nil {
		return err
	}
	alsoPush := make([]string, 0, len(r.URL.Query()["also_push"]))
	for _, raw := range r.URL.Query()["also_push"] {
		subscriptionID, err := parseID(raw)
		if err != nil {
			return err
		}
		alsoPush = append(alsoPush, subscriptionID)
	}
	secret, ok := sessionSecretOf(r)
	if !ok {
		return errUnauthorized
	}
	err = s.inTxPlanned(r.Context(), txPlan{Users: rowLocks{me.ID: lockNoKeyUpdate}}, func(tx pgx.Tx) error {
		if err := requireSudoTx(r, tx, me); err != nil {
			return err
		}
		var device, authMethod string
		var isCurrent bool
		err := tx.QueryRow(r.Context(),
			`SELECT device, auth_method, `+secretMatches("$3")+` FROM sessions
			 WHERE id = $1 AND user_id = $2 AND expires_at > now() FOR UPDATE`,
			sessionID, me.ID, hashToken(secret)).Scan(&device, &authMethod, &isCurrent)
		if err != nil {
			return err // no row is a 404
		}
		if isCurrent {
			return newError(http.StatusConflict, "this is the session you are using, use Log out")
		}
		if len(alsoPush) > 0 {
			if err := lockPushSubscriptions(r.Context(), tx, me.ID); err != nil {
				return err
			}
			if _, err := tx.Exec(r.Context(),
				`DELETE FROM push_subscriptions WHERE user_id = $1 AND session_id IS NULL AND id = ANY($2)`, me.ID, alsoPush); err != nil {
				return err
			}
		}
		// The push subscriptions made from the session go with it (cascade).
		if _, err := tx.Exec(r.Context(), `DELETE FROM sessions WHERE id = $1`, sessionID); err != nil {
			return err
		}
		err = recordAudit(r.Context(), tx, auditEntry{
			Kind: auditSessionEnded, TargetType: auditTargetUser, TargetID: me.ID,
			Details: map[string]any{"session_id": sessionID, "device": device, "auth_method": authMethod},
		})
		if err != nil {
			return err
		}
		return notifyUser(r.Context(), tx, userEvent{Type: eventSessionEnded, UserID: me.ID, SessionID: sessionID})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type signOutOthersResponse struct {
	Ended int64 `json:"ended" doc:"How many sessions ended."`
}

// signOutOtherSessions ends every session of the caller but the current one, and every push
// subscription, exactly as a password change does. It is the milder button next to "Sign out
// everywhere", which also takes back tokens and links.
func (s *Server) signOutOtherSessions(w http.ResponseWriter, r *http.Request, me *user) error {
	secret, ok := sessionSecretOf(r)
	if !ok {
		return errUnauthorized
	}
	var ended endedOthers
	err := s.inTxPlanned(r.Context(), txPlan{Users: rowLocks{me.ID: lockNoKeyUpdate}}, func(tx pgx.Tx) error {
		if err := requireSudoTx(r, tx, me); err != nil {
			return err
		}
		var err error
		if ended, err = endOtherSessions(r.Context(), tx, me.ID, secret); err != nil {
			return err
		}
		return recordAudit(r.Context(), tx, auditEntry{
			Kind: auditOtherSessionsEnded, TargetType: auditTargetUser, TargetID: me.ID,
			Details: map[string]any{"sessions_ended": ended.sessions, "push_subscriptions_dropped": ended.pushSubscriptions},
		})
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, signOutOthersResponse{Ended: ended.sessions})
	return nil
}
