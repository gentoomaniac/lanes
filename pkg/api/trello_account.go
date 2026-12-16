package api

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rs/zerolog/log"

	"github.com/gentoomaniac/lanes/pkg/trello"
)

const (
	// trelloConnectionLifetime is how long a token is kept; it matches the expiration=1hour
	// that the authorize page asks Trello for.
	trelloConnectionLifetime = time.Hour
	// trelloConnectStateLifetime is how long the person has to get through Trello's authorize page.
	trelloConnectStateLifetime = 10 * time.Minute
	trelloConnectStateBytes    = 32
	// trelloCleanupInterval is how often expired connections are deleted. Reading ignores them
	// anyway, so this only bounds how long their ciphertext stays in the database.
	trelloCleanupInterval = 10 * time.Minute

	// settingTrelloTokenKey holds the key that encrypts the stored tokens. It is generated on
	// first use: Lanes has no other server secret to derive one from.
	settingTrelloTokenKey = "trello_token_key"
	trelloTokenKeyBytes   = 32
)

// Shapes of what Trello hands out, checked because both go into a request header.
var (
	trelloKeyPattern   = regexp.MustCompile(`^[A-Za-z0-9]{1,128}$`)
	trelloTokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,512}$`)
)

var errTrelloNotConnected = newError(http.StatusConflict, "connect your Trello account first")

// trelloCredentials are what the stored ciphertext holds.
type trelloCredentials struct {
	APIKey string `json:"api_key"`
	Token  string `json:"token"`
}

// trelloAccountStatus is what the browser learns about the connection: never the token.
type trelloAccountStatus struct {
	// APIKey is the instance's key, empty when an admin has not set one; the page needs it
	// to open Trello's authorize page. People who must bring their own key send it with the token.
	APIKey         string     `json:"api_key"`
	Connected      bool       `json:"connected"`
	TrelloUsername string     `json:"trello_username,omitempty"`
	ExpiresAt      *time.Time `json:"expires_at,omitempty"`
}

type connectStateResponse struct {
	State string `json:"state"`
}

func (s *Server) registerTrelloAccountRoutes() {
	s.routeAuthed("GET /api/import/trello/account", peopleOnly(s.getTrelloAccount))
	s.routeAuthed("POST /api/import/trello/connect-state", peopleOnly(s.createTrelloConnectState))
	s.routeAuthed("PUT /api/import/trello/connection", peopleOnly(s.connectTrello))
	s.routeAuthed("DELETE /api/import/trello/connection", peopleOnly(s.disconnectTrello))
}

func (s *Server) getTrelloAccount(w http.ResponseWriter, r *http.Request, me *user) error {
	apiKey, err := s.trelloAPIKey(r.Context(), s.db)
	if err != nil {
		return err
	}
	status := trelloAccountStatus{APIKey: apiKey}
	var expiresAt time.Time
	err = s.db.QueryRow(r.Context(),
		`SELECT trello_username, expires_at FROM trello_connections WHERE user_id = $1 AND expires_at > now()`, me.ID).
		Scan(&status.TrelloUsername, &expiresAt)
	if err == nil {
		status.Connected, status.ExpiresAt = true, &expiresAt
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	writeJSON(w, http.StatusOK, status)
	return nil
}

// createTrelloConnectState makes the single-use value that the person's browser carries through
// Trello's authorize page and back. Without it anybody could send a victim to
// /import/trello/connect#token=... and replace the victim's connection with their own account.
func (s *Server) createTrelloConnectState(w http.ResponseWriter, r *http.Request, me *user) error {
	raw := make([]byte, trelloConnectStateBytes)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	state := base64.RawURLEncoding.EncodeToString(raw)
	// Every write of a request runs in a transaction that checks the credential again (runTx).
	err := s.inTx(r.Context(), func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(),
			`INSERT INTO trello_connect_states (user_id, state, expires_at) VALUES ($1, $2, now() + make_interval(secs => $3))
			 ON CONFLICT (user_id) DO UPDATE SET state = $2, expires_at = excluded.expires_at`,
			me.ID, state, trelloConnectStateLifetime.Seconds())
		return err
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, connectStateResponse{State: state})
	return nil
}

type connectTrelloRequest struct {
	APIKey string `json:"api_key"`
	Token  string `json:"token"`
	State  string `json:"state"`
}

// connectTrello checks the token with Trello and keeps it, encrypted, for an hour. The key is the
// instance's; when none is set the person brings their own and pastes it with the token, which is
// an explicit action on the page. Every other connection must come back from Trello's authorize
// page with the state that createTrelloConnectState handed out.
func (s *Server) connectTrello(w http.ResponseWriter, r *http.Request, me *user) error {
	var body connectTrelloRequest
	if err := readJSON(r, &body); err != nil {
		return err
	}
	apiKey, err := s.trelloAPIKey(r.Context(), s.db)
	if err != nil {
		return err
	}
	if apiKey == "" {
		apiKey = body.APIKey
	} else {
		err := s.inTx(r.Context(), func(tx pgx.Tx) error {
			var consumed string
			return tx.QueryRow(r.Context(),
				`DELETE FROM trello_connect_states WHERE user_id = $1 AND state = $2 AND expires_at > now() RETURNING state`,
				me.ID, body.State).Scan(&consumed)
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return badRequest("this connection request is not valid or has expired: start again from the import page")
		}
		if err != nil {
			return err
		}
	}
	if !trelloKeyPattern.MatchString(apiKey) {
		return badRequest("the Trello API key is missing or not valid")
	}
	if !trelloTokenPattern.MatchString(body.Token) {
		return badRequest("the Trello token is missing or not valid")
	}

	client, err := trello.New(s.trelloBaseURL(), apiKey, body.Token)
	if err != nil {
		return err
	}
	trelloMe, err := client.Me(r.Context())
	if errors.Is(err, trello.ErrUnauthorized) {
		return badRequest(trelloRefusal(err))
	}
	if err != nil {
		log.Warn().Err(err).Msg("check the Trello token")
		return newError(http.StatusBadGateway, "Trello could not be reached")
	}

	sealed, err := s.sealCredentials(r.Context(), me.ID, trelloCredentials{APIKey: apiKey, Token: body.Token})
	if err != nil {
		return err
	}
	var expiresAt time.Time
	err = s.inTx(r.Context(), func(tx pgx.Tx) error {
		return tx.QueryRow(r.Context(),
			`INSERT INTO trello_connections (user_id, credentials, trello_username, expires_at)
			 VALUES ($1, $2, $3, now() + make_interval(secs => $4))
			 ON CONFLICT (user_id) DO UPDATE SET credentials = $2, trello_username = $3, created_at = now(), expires_at = excluded.expires_at
			 RETURNING expires_at`,
			me.ID, sealed, trelloMe.Username, trelloConnectionLifetime.Seconds()).Scan(&expiresAt)
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, trelloAccountStatus{APIKey: apiKey, Connected: true, TrelloUsername: trelloMe.Username, ExpiresAt: &expiresAt})
	return nil
}

func (s *Server) disconnectTrello(w http.ResponseWriter, r *http.Request, me *user) error {
	err := s.inTx(r.Context(), func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `DELETE FROM trello_connections WHERE user_id = $1`, me.ID)
		return err
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) trelloBaseURL() string {
	if s.cfg.TrelloBaseURL != "" {
		return s.cfg.TrelloBaseURL
	}
	return trello.APIBase
}

// trelloClientFor returns a client with the person's stored credentials, or
// errTrelloNotConnected once they are gone or have expired.
func (s *Server) trelloClientFor(ctx context.Context, q rowQuerier, userID string) (*trello.Client, error) {
	var sealed []byte
	err := q.QueryRow(ctx, `SELECT credentials FROM trello_connections WHERE user_id = $1 AND expires_at > now()`, userID).Scan(&sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errTrelloNotConnected
	}
	if err != nil {
		return nil, err
	}
	credentials, err := s.openCredentials(ctx, userID, sealed)
	if err != nil {
		return nil, err
	}
	return trello.New(s.trelloBaseURL(), credentials.APIKey, credentials.Token)
}

// sealCredentials encrypts the credentials with AES-GCM. The user id is authenticated with them,
// so a ciphertext copied to another user's row does not open.
func (s *Server) sealCredentials(ctx context.Context, userID string, credentials trelloCredentials) ([]byte, error) {
	aead, err := s.tokenCipher(ctx)
	if err != nil {
		return nil, err
	}
	plain, err := json.Marshal(credentials)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return aead.Seal(nonce, nonce, plain, []byte(userID)), nil
}

func (s *Server) openCredentials(ctx context.Context, userID string, sealed []byte) (trelloCredentials, error) {
	var credentials trelloCredentials
	aead, err := s.tokenCipher(ctx)
	if err != nil {
		return credentials, err
	}
	if len(sealed) < aead.NonceSize() {
		return credentials, errors.New("stored Trello credentials are too short")
	}
	nonce, ciphertext := sealed[:aead.NonceSize()], sealed[aead.NonceSize():]
	plain, err := aead.Open(nil, nonce, ciphertext, []byte(userID))
	if err != nil {
		return credentials, errors.New("stored Trello credentials cannot be decrypted")
	}
	return credentials, json.Unmarshal(plain, &credentials)
}

// tokenCipher returns the cipher of the token key, creating the key on first use. Two servers
// racing to create it end up with the same stored key: the first insert wins.
func (s *Server) tokenCipher(ctx context.Context) (cipher.AEAD, error) {
	encoded, err := getSetting(ctx, s.db, settingTrelloTokenKey, "")
	if err != nil {
		return nil, err
	}
	if encoded == "" {
		fresh := make([]byte, trelloTokenKeyBytes)
		if _, err := rand.Read(fresh); err != nil {
			return nil, err
		}
		raw, err := json.Marshal(base64.StdEncoding.EncodeToString(fresh))
		if err != nil {
			return nil, err
		}
		if _, err := s.db.Exec(ctx, `INSERT INTO server_settings (key, value) VALUES ($1, $2) ON CONFLICT (key) DO NOTHING`,
			settingTrelloTokenKey, raw); err != nil {
			return nil, err
		}
		if encoded, err = getSetting(ctx, s.db, settingTrelloTokenKey, ""); err != nil {
			return nil, err
		}
	}
	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// cleanUpTrello deletes expired connections now and then, until the server stops.
func (s *Server) cleanUpTrello(ctx context.Context) {
	ticker := time.NewTicker(trelloCleanupInterval)
	defer ticker.Stop()
	for {
		if _, err := s.db.Exec(ctx, `WITH old AS (DELETE FROM trello_connect_states WHERE expires_at <= now()), budget AS (DELETE FROM trello_download_budget WHERE day < (now() AT TIME ZONE 'utc')::date - 1) DELETE FROM trello_connections WHERE expires_at <= now()`); err != nil && ctx.Err() == nil {
			log.Error().Err(err).Msg("delete expired Trello connections")
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}

// trelloRefusal explains why Trello refused a key and token, with Trello's own reason and a hint
// for the usual causes.
func trelloRefusal(err error) string {
	var refused *trello.RefusedError
	reason := ""
	if errors.As(err, &refused) {
		reason = refused.Reason
	}
	switch reason {
	case "invalid key":
		return "Trello says: invalid key. Copy the API key again from the Power-Up's API key tab."
	case "invalid token", "expired token":
		return "Trello says: " + reason + ". Click \"Get a token\" again with this key; a token only works with the key it was made for."
	case "":
		return "Trello did not accept the key and token."
	}
	return "Trello did not accept the key and token (Trello says: " + reason + ")."
}
